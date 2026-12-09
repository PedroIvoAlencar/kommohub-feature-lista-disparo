package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/agenciabs7/kommohub/api/gen"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
	"github.com/agenciabs7/kommohub/internal/domain/account"
	"github.com/agenciabs7/kommohub/internal/domain/agent"
	"github.com/agenciabs7/kommohub/internal/domain/conversation"
)

// A espinha de ingestão: webhook do provedor → conversa → mensagem → reações
// (automações em linha, turno de IA com debounce em segundo plano). Produção
// roda sem Redis, então o caminho é em processo — as operações de banco são
// rápidas e idempotentes, e o que é lento (o LLM) sai da requisição.

// ProcessarEventoWhatsApp normaliza o payload pelo adapter do provedor e ingere
// cada evento: acha ou cria a conversa, grava a mensagem (deduplicada pelo id
// externo) e, para mensagem do lead, dispara as reações. Devolve quantos
// eventos foram ingeridos.
func (s *Servidor) ProcessarEventoWhatsApp(ctx context.Context, contaID uuid.UUID, payload gen.WebhookPayload) (int, error) {
	if s.whatsapp == nil {
		return 0, errors.New("provedor de WhatsApp indisponível neste processo")
	}
	corpo, err := json.Marshal(payload)
	if err != nil {
		return 0, err
	}
	eventos, err := s.whatsapp.InterpretarWebhook(corpo, "", "")
	if err != nil {
		return 0, err
	}

	ingeridos := 0
	for _, ev := range eventos {
		if ev.IDExterno == "" || telefoneDoJID(ev.Telefone) == "" {
			continue // evento de conexão/estado: nada para virar mensagem
		}
		conv, err := s.conversaParaEntrada(ctx, contaID, ev)
		if err != nil {
			return ingeridos, err
		}
		// De qual número o lead escreveu. Vem antes de gravar a mensagem porque
		// as reações (turno da IA, automações) já precisam saber por onde
		// responder.
		s.vincularConversaAoNumero(ctx, contaID, conv.ID, ev.TokenInstancia)
		// Lead novo entra com dono, se a conta distribui na criação. Aqui e não
		// dentro de conversaParaEntrada: lá roda o singleflight, e o rodízio
		// grava em outra linha — carona esperando lock de conversa não pode
		// ficar preso numa consulta de fila.
		s.distribuirSeConfigurado(ctx, contaID, conv, "criacao")
		inserida, err := s.gravarMensagemEntrada(ctx, contaID, conv, ev)
		if err != nil {
			return ingeridos, err
		}
		if inserida && !ev.DeNos {
			// Só a fala do LEAD conta como primeiro contato: mensagem nossa
			// (celular, disparo) não diz que ele quer conversa.
			conv = s.primeiroContatoDoImportado(ctx, contaID, conv, ev)
		}
		if inserida {
			// Depois do commit: o painel aberto vê a bolha aparecer sem F5.
			s.publicarEvento(ctx, contaID, eventoMensagemCriada, conv.ID)
			s.publicarEvento(ctx, contaID, eventoConversaAlterada, conv.ID)
		} else {
			// Eco adotado ou reentrega: nenhuma linha nova, mas a conversa pode
			// ter mudado (id externo, ordenação) — revalidar é barato.
			s.publicarEvento(ctx, contaID, eventoConversaAlterada, conv.ID)
		}
		switch {
		case inserida && !ev.DeNos:
			// A equipe pode já estar atendendo este lead por fora, numa fala que
			// nunca chegou a nós (número reconectado, conta recém-ligada). Aí a
			// conversa fica com ela antes de a IA ser acordada.
			if fala, ok := s.equipeJaAtendiaNoAparelho(ctx, contaID, conv, ev); ok {
				if assumida, err := s.q().AssumirConversaV1(ctx, dbv1.AssumirConversaV1Params{ID: conv.ID, AccountID: contaID}); err != nil {
					s.log.WarnContext(ctx, "não consegui deixar com a equipe a conversa que ela já atendia", "conversa", conv.ID, "err", err)
				} else {
					s.log.InfoContext(ctx, "a equipe já atendia este lead pelo aparelho; a conversa fica com ela e a IA não entra",
						"conta", contaID, "conversa", conv.ID, "fala_da_equipe_em", fala.Em)
					conv = assumida
					s.publicarEvento(ctx, contaID, eventoConversaAlterada, conv.ID)
				}
			}
			s.reagirAEntrada(ctx, contaID, conv, ev)
		case inserida && ev.DeNos:
			// Mensagem nossa mandada por fora da plataforma (o eco da nossa API
			// é filtrado no webhook): um humano falou com o lead e assume a
			// conversa — a IA para até alguém devolver. Sem isto, IA e humano
			// respondiam o lead ao mesmo tempo. A exceção é o robô do canal do
			// Kommo, que sai pelo mesmo aparelho mas não é ninguém atendendo
			// (ver fala_automatica.go).
			if s.falaAutomaticaDoCanal(ctx, contaID, conv.ID, ev.Texto) {
				s.log.InfoContext(ctx, "fala automática do canal; a conversa segue com a IA",
					"conta", contaID, "conversa", conv.ID)
			} else if _, err := s.q().AssumirConversaV1(ctx, dbv1.AssumirConversaV1Params{ID: conv.ID, AccountID: contaID}); err != nil {
				s.log.WarnContext(ctx, "não consegui assumir a conversa após resposta humana pelo celular", "conversa", conv.ID, "err", err)
			}
			s.dispararMensagemEnviada(ctx, contaID, conv, ev.Texto)
		}
		ingeridos++
	}
	return ingeridos, nil
}

// conversaParaEntrada acha a conversa da mensagem — pelo chat_id (o JID cru),
// depois pelo telefone — ou a cria. A criação resolve o card mais antigo do
// telefone quando a conta tem Kommo (a regra que impede a conversa de nascer
// numa cópia); conta solo nasce sem vínculo, e um lock consultivo por
// conta+telefone garante que duas mensagens simultâneas não dupliquem a
// conversa.
func (s *Servidor) conversaParaEntrada(ctx context.Context, contaID uuid.UUID, ev conversation.EventoEntrada) (dbv1.Conversation, error) {
	fone := telefoneDoJID(ev.Telefone)
	// A chave é a IDENTIDADE do número (com o nono dígito), não a grafia
	// recebida: o mesmo celular chega com e sem o 9, e a importação de planilha
	// trava a mesma chave — as duas escritas precisam se enxergar.
	chave := contaID.String() + ":" + account.ChaveTelefone(fone)

	if conv, achou, err := s.buscarConversaExistente(ctx, contaID, ev.Telefone, fone); err != nil || achou {
		return conv, err
	}

	// Uma criação por conta+telefone POR VEZ neste processo (singleflight).
	// Uma rajada de mensagens de um número INÉDITO fazia cada goroutine
	// resolver o card ANTES de existir conversa — e cada uma abria o seu no
	// Kommo: são os pares de cards com ids vizinhos que a varredura encontra
	// (233 conversas em duplicata na conta do Marcio). O lock do banco logo
	// abaixo serializa só a criação da CONVERSA, tarde demais para o card.
	// Aqui o perdedor nem executa: recebe a conversa que o vencedor criou.
	// Corrida entre duas instâncias (deploy sobreposto) continua possível —
	// essa é a varredura incremental quem reancora.
	v, err, _ := s.criacoesDeConversa.Do(chave, func() (any, error) {
		// O voo roda com vida PRÓPRIA, desatado do ctx de quem chegou primeiro:
		// o fn é compartilhado, e um timeout/cancelamento do vencedor derrubava
		// os caronas junto — a rajada inteira perdida, e possivelmente um card
		// já criado no Kommo sem conversa que o lembre. Teto próprio de 30s.
		ctx, cancelar := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancelar()
		return s.criarConversaDeEntrada(ctx, contaID, fone, chave, ev)
	})
	if err != nil {
		return dbv1.Conversation{}, err
	}
	return v.(dbv1.Conversation), nil
}

func (s *Servidor) criarConversaDeEntrada(ctx context.Context, contaID uuid.UUID, fone, chave string, ev conversation.EventoEntrada) (dbv1.Conversation, error) {
	// Re-busca ANTES de tocar o Kommo: o singleflight só deduplica voos
	// SOBREPOSTOS — a chave é apagada quando o voo termina. A goroutine que fez
	// a pré-busca antes do commit do vencedor e chegou aqui DEPOIS dele viraria
	// novo voo e criaria o segundo card (a busca do Kommo ainda nem indexou o
	// primeiro). Conferir o banco agora fecha essa janela.
	if c, err := buscarConversaPorTelefone(ctx, s.q(), contaID, fone); err == nil {
		return c, nil
	}

	nome := strings.TrimSpace(ev.NomeContato)
	if nome == "" {
		nome = fone
	}

	// O card é resolvido FORA da transação: é conversa com o Kommo por HTTP e
	// não pode segurar conexão de banco. Conta sem Kommo (solo) segue com
	// vínculo nulo — o estado de primeira classe do modo solo.
	//
	// Quando o telefone ainda é um @lid (o parser não achou o número real —
	// contato que só expõe o LID), NÃO criamos card: buscar o número-LID no
	// Kommo não casaria com nada e criaria uma cópia. Sem card, a conversa nasce
	// sem vínculo e a varredura liga quando o número real aparecer.
	//
	// Mensagem NOSSA (fromMe pelo celular) nunca ABRE card: o atendente escreve
	// para fornecedor, contato pessoal ou retorno de ligação, e cada um desses
	// virava card no CRM (24% das conversas criadas num dia). Card existente
	// ainda é vinculado — só a criação é negada. Se o número for mesmo um lead,
	// ele responde e a resposta dele cria o card.
	var leadExterno *int64
	var funil, etapa string
	if !ehIdentificadorLID(ev.Telefone) {
		if kc, err := s.clienteKommo(ctx, contaID); err == nil {
			// Número da EQUIPE nunca vira lead: o digest sai por WhatsApp para
			// gente da casa, e a resposta deles ("ok, valeu") chegava aqui como
			// inbound de número desconhecido — e abria card no funil do cliente.
			// A defesa do fromMe não cobre este caso: a mensagem é DELES.
			podeCriar := !ev.DeNos && !s.ehNumeroDaEquipe(ctx, contaID, fone)
			leadExterno = s.resolverOuCriarCard(ctx, kc, nome, fone, podeCriar)
			// A conversa precisa nascer sabendo a etapa do card: é por esse nome
			// que as regras com condição de etapa a enxergam.
			if leadExterno != nil {
				funil, etapa, _ = s.EtapaDoCard(ctx, contaID, kc, *leadExterno)
			}
		}
	}

	// CRM nativo: sem card do Kommo, a conversa nasce na PRIMEIRA etapa do
	// primeiro funil da conta — é a entrada do lead no funil da plataforma.
	// Conta sem funil criado segue nascendo sem etapa, como sempre.
	if funil == "" {
		if primeira, err := s.q().PrimeiraEtapaDaContaV1(ctx, contaID); err == nil {
			funil, etapa = primeira.Funil, primeira.Etapa
		}
	}

	var conv dbv1.Conversation
	err := postgres.InTenantTx(ctx, s.pool, contaID, func(tx pgx.Tx) error {
		q := dbv1.New(tx)
		if err := q.TravarChaveConversaV1(ctx, chave); err != nil {
			return err
		}
		// Re-busca sob o lock: outra mensagem pode ter criado a conversa entre a
		// primeira busca e aqui.
		if c, err := buscarConversaPorTelefone(ctx, q, contaID, fone); err == nil {
			conv = c
			return nil
		}
		c, err := q.CriarConversaV1(ctx, dbv1.CriarConversaV1Params{
			AccountID: contaID, ExternalLeadID: leadExterno,
			ChatID: ev.Telefone, Name: nome, Phone: fone,
			Funnel: funil, Stage: etapa,
		})
		if err != nil {
			return fmt.Errorf("criando a conversa do telefone %s: %w", fone, err)
		}
		conv = c
		return nil
	})
	return conv, err
}

// ehNumeroDaEquipe diz se o telefone pertence a um destinatário de digest da
// conta — gente da casa, nunca lead. Consulta barata: só roda na CRIAÇÃO de
// conversa (evento raro), e a lista de destinatários tem meia dúzia de linhas.
func (s *Servidor) ehNumeroDaEquipe(ctx context.Context, contaID uuid.UUID, fone string) bool {
	destinatarios, err := s.q().ListarDigestRecipientsV1(ctx, contaID)
	if err != nil {
		return false
	}
	for _, d := range destinatarios {
		if account.CasaTelefone(d.Phone, fone) {
			return true
		}
	}
	return false
}

// resolverOuCriarCard acha o card mais antigo do telefone; quando o CRM não
// tem NENHUM card desse número, cria um — nessa ordem, nunca ao contrário:
// criar sem checar foi o que encheu o Kommo de cópias "Autolead". A criação é
// melhor-esforço (falha vira log, a conversa nasce sem vínculo e a varredura
// liga depois), e a rara corrida de duas mensagens simultâneas de um número
// inédito pode criar duas cópias — que a própria varredura reancora no mais
// antigo: o sistema se cura pelo mesmo mecanismo de sempre.
//
// podeCriar=false só RESOLVE (nunca abre card). É o caso da mensagem que sai do
// nosso próprio celular: quem escreve primeiro é o atendente, e o destinatário
// não pediu atendimento — abrir card ali enchia o CRM de fornecedor e contato
// pessoal.
func (s *Servidor) resolverOuCriarCard(ctx context.Context, kc account.KommoClient, nome, fone string, podeCriar bool) *int64 {
	antigo, err := account.CardMaisAntigoPorTelefone(ctx, kc, fone)
	if err != nil {
		s.log.WarnContext(ctx, "resolução de card por telefone falhou; conversa nasce sem vínculo", "tel", fone, "err", err)
		return nil
	}
	if antigo != 0 {
		return &antigo
	}
	if !podeCriar {
		s.log.InfoContext(ctx, "número sem card e mensagem nossa: conversa nasce sem vínculo (não abrimos card)", "tel", fone)
		return nil
	}
	novo, err := kc.CriarLead(ctx, nome, fone)
	if err != nil || novo == 0 {
		s.log.WarnContext(ctx, "não consegui criar o card do número novo no Kommo", "tel", fone, "err", err)
		return nil
	}
	// Abrir card é escrita no CRM do cliente: registra para dar rastro de quem
	// apareceu no funil e de onde veio (faltava esse sinal na investigação).
	s.log.InfoContext(ctx, "card aberto no Kommo para número novo", "tel", fone, "lead", novo)
	return &novo
}

// EtapaDoCard descobre em que funil/etapa o card está, pelos NOMES do espelho
// local. Uma chamada ao CRM (o lead traz pipeline_id/status_id) e uma tradução
// no banco — sem depender de o Kommo devolver nome.
//
// É o que faltava para a conversa nascer sabendo sua etapa: sem isso ela nasce
// com funnel/stage vazios e toda regra com condição de etapa a ignora, incluindo
// a Revalidar diária. Devolve ok=false quando não dá para saber (sem card, CRM
// fora, etapa ainda não sincronizada) — e aí é melhor não gravar nada do que
// gravar um palpite.
func (s *Servidor) EtapaDoCard(ctx context.Context, contaID uuid.UUID, kc account.KommoClient, leadExterno int64) (funil, etapa string, ok bool) {
	if kc == nil || leadExterno == 0 {
		return "", "", false
	}
	lead, err := kc.LeadPorID(ctx, leadExterno)
	if err != nil || lead.EtapaExternaID == 0 {
		return "", "", false
	}
	nomes, err := s.q().NomesDaEtapaExternaV1(ctx, dbv1.NomesDaEtapaExternaV1Params{
		AccountID: contaID, ExternalID: &lead.EtapaExternaID,
	})
	if err != nil {
		return "", "", false
	}
	return nomes.FunilNome, nomes.EtapaNome, true
}

// buscarConversaExistente tenta chat_id e telefone, completando na passada o
// vínculo que faltava (chat_id/nome) de conversas herdadas do v1.
func (s *Servidor) buscarConversaExistente(ctx context.Context, contaID uuid.UUID, chatID, fone string) (dbv1.Conversation, bool, error) {
	q := s.q()
	conv, err := q.BuscarConversaPorChatV1(ctx, dbv1.BuscarConversaPorChatV1Params{AccountID: contaID, ChatID: chatID})
	if errors.Is(err, pgx.ErrNoRows) {
		conv, err = buscarConversaPorTelefone(ctx, q, contaID, fone)
		if errors.Is(err, pgx.ErrNoRows) {
			return dbv1.Conversation{}, false, nil
		}
		if err == nil {
			_ = q.AtualizarChatConversaV1(ctx, dbv1.AtualizarChatConversaV1Params{
				ID: conv.ID, AccountID: contaID, ChatID: chatID, Name: conv.Name,
			})
		}
	}
	if err != nil {
		return dbv1.Conversation{}, false, err
	}
	return conv, true, nil
}

// buscarConversaPorTelefone acha a conversa do número: primeiro pela grafia
// exata (o caso de sempre, e o que o índice resolve direto), depois pelas
// variantes com/sem o nono dígito. Só as variantes: o miolo de 8 dígitos
// casaria o mesmo final em DDDs diferentes.
func buscarConversaPorTelefone(ctx context.Context, q *dbv1.Queries, contaID uuid.UUID, fone string) (dbv1.Conversation, error) {
	conv, err := q.BuscarConversaPorTelefoneV1(ctx, dbv1.BuscarConversaPorTelefoneV1Params{AccountID: contaID, Phone: fone})
	if !errors.Is(err, pgx.ErrNoRows) {
		return conv, err
	}
	variantes := account.VariantesDeConversa(fone)
	if len(variantes) < 2 {
		return dbv1.Conversation{}, pgx.ErrNoRows
	}
	return q.BuscarConversaPorTelefonesV1(ctx, dbv1.BuscarConversaPorTelefonesV1Params{AccountID: contaID, Fones: variantes})
}

// gravarMensagemEntrada insere a mensagem uma única vez (o id externo do
// provedor é a chave de idempotência — reentrega do webhook não duplica) e
// reflete o efeito na conversa: entrada acorda o inbox e soma o não-lido;
// mensagem nossa (enviada pelo celular) só toca o relógio.
func (s *Servidor) gravarMensagemEntrada(ctx context.Context, contaID uuid.UUID, conv dbv1.Conversation, ev conversation.EventoEntrada) (bool, error) {
	direcao, autor := "in", "lead"
	if ev.DeNos {
		direcao, autor = "out", "human"
	}
	externo := string(ev.IDExterno)

	// Áudio do lead não chega com texto — o WhatsApp não põe conteúdo de nota
	// de voz no campo de texto do webhook. Sem transcrever ANTES do insert, a
	// mensagem entraria com body vazio e nunca seria oferecida à IA: o turno que
	// reage a ESTE webhook lê o histórico logo em seguida, e historicoParaLLM
	// descarta linha com body E transcription vazios.
	var audio audioDeEntrada
	if ev.Tipo == conversation.Audio && !ev.DeNos {
		audio = s.processarAudioDeEntrada(ctx, contaID, conv, ev)
	}

	// Antes de inserir: esta mensagem nossa é o ECO de algo que a IA acabou de
	// enviar? O carimbo do id no envio resolve o caso normal, mas o eco pode
	// chegar antes dele, ou o provedor pode publicar no webhook um id diferente
	// do que devolveu na chamada. Aqui a linha da IA ADOTA o eco em vez de
	// nascer uma segunda mensagem: mesmo texto, mesma conversa, minutos atrás e
	// ainda sem id.
	//
	// Sem isto, o eco entra como `human`, e mensagem humana assume a conversa —
	// a IA cala e alguém precisa devolver na mão. É como uma conta inteira parou.
	if ev.DeNos && strings.TrimSpace(ev.Texto) != "" {
		if _, err := s.q().AdotarEcoDaIAV1(ctx, dbv1.AdotarEcoDaIAV1Params{
			ExternalID: &externo, ConversationID: conv.ID, AccountID: contaID, Body: ev.Texto,
		}); err == nil {
			s.log.InfoContext(ctx, "eco da própria IA adotado; a conversa não foi assumida",
				"conversa", conv.ID, "id_externo", externo)
			return false, nil
		}
	}

	inserida := false
	var gravada dbv1.Message
	err := postgres.InTenantTx(ctx, s.pool, contaID, func(tx pgx.Tx) error {
		q := dbv1.New(tx)
		m, err := q.InserirMensagemEntradaV1(ctx, dbv1.InserirMensagemEntradaV1Params{
			AccountID: contaID, ConversationID: conv.ID,
			Direction: direcao, Author: autor,
			Type: string(ev.Tipo), Body: ev.Texto, ExternalID: &externo,
			Transcription: audio.Transcricao,
			MediaKey:      audio.Chave, MediaMime: audio.Mime, DurationSeconds: i32(audio.Segundos),
			MediaName: ev.NomeArquivo,
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil // ON CONFLICT não devolveu linha: reentrega, já gravada
		}
		if err != nil {
			return fmt.Errorf("gravando mensagem %s: %w", externo, err)
		}
		inserida, gravada = true, m

		if direcao == "in" {
			// Lead voltou a escrever: se a conversa estava ENCERRADA pela IA, ela
			// reabre. Sem isto, um "obrigado, até mais" encerrado hoje deixaria a
			// conversa muda para sempre — e quem escreve de novo semana que vem não
			// recebe resposta. Pausa de humano e conversa assumida não são tocadas:
			// ali a decisão foi de uma pessoa.
			if err := q.ReabrirConversaPorMensagemV1(ctx, dbv1.ReabrirConversaPorMensagemV1Params{
				ID: conv.ID, AccountID: contaID,
			}); err != nil {
				return err
			}
			return q.RegistrarEntradaConversaV1(ctx, dbv1.RegistrarEntradaConversaV1Params{ID: conv.ID, AccountID: contaID})
		}
		return q.TocarConversaV1(ctx, dbv1.TocarConversaV1Params{ID: conv.ID, AccountID: contaID})
	})
	// A imagem, o vídeo e o documento chegam por id: o arquivo é buscado no
	// uazapi e guardado sem segurar o webhook.
	if err == nil && inserida && ev.MidiaID != "" && ehMidiaParaGuardar(string(ev.Tipo)) {
		s.guardarMidiaRecebida(ctx, contaID, gravada, func(ctx context.Context) ([]byte, string, error) {
			creds, err := s.credenciaisDaConversa(ctx, contaID, conv.ID)
			if err != nil {
				return nil, "", err
			}
			return s.whatsapp.BaixarMidia(ctx, creds, ev.MidiaID)
		})
	}
	return inserida, err
}

// reagirAEntrada é o que uma mensagem do lead dispara: opt-out pausa a IA na
// hora, as automações de "mensagem recebida" rodam em linha, e o turno do
// agente é agendado com o debounce configurado — fora da requisição, porque um
// turno de LLM leva segundos e o webhook precisa responder já.
func (s *Servidor) reagirAEntrada(ctx context.Context, contaID uuid.UUID, conv dbv1.Conversation, ev conversation.EventoEntrada) {
	agente, err := s.q().BuscarAgenteV1(ctx, contaID)
	temAgente := err == nil

	optOut := temAgente && contemPalavra(agente.OptOutWords, ev.Texto)
	if optOut {
		// O lead pediu para parar: a IA silencia agora. Pausar (e não encerrar) é
		// deliberado — a conversa segue visível e um humano decide o resto.
		if _, err := s.q().PausarConversaV1(ctx, dbv1.PausarConversaV1Params{ID: conv.ID, AccountID: contaID}); err != nil {
			s.log.WarnContext(ctx, "opt-out não conseguiu pausar a conversa", "conversa", conv.ID, "err", err)
		}
		// E nenhuma mensagem automática sai para ele até ele escrever de novo:
		// a marca vale para a fila, e o que já esperava a vez é cancelado.
		if err := s.q().MarcarOptoutV1(ctx, dbv1.MarcarOptoutV1Params{ID: conv.ID, AccountID: contaID}); err != nil {
			s.log.WarnContext(ctx, "opt-out não ficou registrado", "conversa", conv.ID, "err", err)
		}
		if _, err := s.q().CancelarFilaDaConversaV1(ctx, dbv1.CancelarFilaDaConversaV1Params{
			AccountID: contaID, ConversationID: conv.ID, Motivo: "O lead pediu para parar de receber mensagens.",
		}); err != nil {
			s.log.WarnContext(ctx, "opt-out não cancelou a fila da conversa", "conversa", conv.ID, "err", err)
		}
		s.conferirPedidosParaParar(ctx, contaID, conv.ID)
	}

	// Resolvida uma vez e usada nos dois lugares: as automações da mensagem
	// recebida e o gate de etapa do agente logo abaixo. EtapaID já passa pelo
	// mesmo caminho que corrige a etapa desatualizada (externo → nome → Kommo
	// ao vivo) — reusar aqui evita uma segunda resolução, que no pior caso é
	// mais uma chamada ao Kommo por mensagem.
	contexto := s.montarContextoAutomacao(ctx, contaID, conv, contextoEvento{Mensagem: ev.Texto})
	if _, err := s.AvaliarAutomacoes(ctx, contaID, gen.TriggerTypeMensagemRecebida, conv, contexto); err != nil {
		s.log.WarnContext(ctx, "automações da mensagem recebida falharam", "conversa", conv.ID, "err", err)
	}

	// Daqui para baixo, todo caminho que NÃO agenda turno diz o motivo. Eles
	// eram mudos, e "a IA não responde" virava um mistério que só o banco de
	// produção respondia — o cliente não tinha como ver, e nós também não.
	if motivo := motivoDeNaoAtender(temAgente, agente, optOut, conv); motivo != "" {
		s.turnoMudo(ctx, contaID, conv.ID, motivo)
		return
	}
	if !agenteAtendeNestaEtapa(agente.AllowedStages, contexto.EtapaID) {
		s.log.InfoContext(ctx, "agente não atende nesta etapa; turno não agendado",
			"conta", contaID, "conversa", conv.ID, "etapa", contexto.EtapaID)
		return
	}
	if !dentroDoHorario(agente.BusinessStart, agente.BusinessEnd, agente.Timezone, time.Now()) {
		s.turnoMudo(ctx, contaID, conv.ID,
			"fora do horário de atendimento do agente ("+agente.BusinessStart+"–"+agente.BusinessEnd+" "+agente.Timezone+")")
		return
	}
	espera := time.Duration(agente.DebounceSeconds) * time.Second
	s.agendarTurnoAgente(contaID, conv.ID, espera)
}

// motivoDeNaoAtender diz, em português, por que o agente não vai nem ser
// agendado nesta conversa. Vazio significa que ele atende.
//
// Cada um destes é uma decisão legítima do produto — mas de fora, todas se
// parecem com "a IA quebrou". O texto aqui é o que separa uma das outras no log.
func motivoDeNaoAtender(temAgente bool, agente dbv1.AiAgent, optOut bool, conv dbv1.Conversation) string {
	switch {
	case !temAgente:
		return "a conta não tem agente configurado"
	case !agente.Active:
		return "agente desligado nesta conta"
	case optOut:
		return "o lead pediu para parar de receber mensagens (opt-out)"
	case conv.Paused:
		return "a IA está pausada nesta conversa"
	case conv.Human:
		return "a conversa está assumida por um humano"
	default:
		return ""
	}
}

// agendarTurnoAgente roda o turno após o debounce, com um turno em voo por
// conversa: uma rajada de mensagens arma UM turno, que responde ao histórico
// inteiro — não um turno por mensagem (era o v1 respondendo picado). Se chegar
// mensagem enquanto o turno roda, uma segunda volta cobre o que ficou.
//
// A goroutine NÃO herda o contexto da requisição de propósito: o webhook já
// respondeu 202 e morreu; o turno vive por conta própria, com timeout próprio.
//
//nolint:contextcheck // vida própria além da requisição — ver comentário acima
func (s *Servidor) agendarTurnoAgente(contaID, convID uuid.UUID, debounce time.Duration) {
	s.muTurnos.Lock()
	if s.turnosEmVoo == nil {
		s.turnosEmVoo = map[uuid.UUID]bool{}
	}
	if s.turnosEmVoo[convID] {
		s.muTurnos.Unlock()
		return
	}
	s.turnosEmVoo[convID] = true
	s.muTurnos.Unlock()

	go func() {
		defer func() {
			s.muTurnos.Lock()
			delete(s.turnosEmVoo, convID)
			s.muTurnos.Unlock()
		}()
		defer func() {
			if r := recover(); r != nil {
				s.log.Error("turno do agente entrou em pânico", "conversa", convID, "panico", r)
			}
		}()

		time.Sleep(debounce)
		// O contexto da requisição já morreu; o turno vive por conta própria.
		ctx, cancelar := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancelar()

		for volta := 0; volta < 2; volta++ {
			conv, err := s.q().BuscarConversaV1(ctx, dbv1.BuscarConversaV1Params{ID: convID, AccountID: contaID})
			if err != nil || conv.Paused || conv.Human {
				// Pausada/assumida durante o debounce: a IA não fala. É o caso
				// comum de um atendente ter entrado na conversa nesses segundos.
				s.turnoMudo(ctx, contaID, convID, "conversa pausada ou assumida por humano durante o debounce")
				return
			}
			// A fala automática do canal que chegou no meio do debounce não conta
			// como resposta: a do lead continua esperando.
			ult, ok := s.falaDoLeadAResponder(ctx, contaID, convID)
			if !ok {
				s.turnoMudo(ctx, contaID, convID, "a última mensagem já não é do lead; alguém respondeu antes")
				return
			}

			// O mapa em memória guarda um processo de si mesmo; isto guarda de
			// OUTRO processo. Durante um deploy rolante o ECS mantém a task nova e
			// a antiga no ar por cerca de um minuto, e as duas chegavam até aqui,
			// viam "a última é do lead" e respondiam — o lead recebia duas vezes.
			//
			// Reivindicar ANTES de rodar o turno também economiza a chamada ao
			// modelo de quem perdeu a corrida.
			n, err := s.q().ReivindicarTurnoV1(ctx, dbv1.ReivindicarTurnoV1Params{
				ConversationID: convID, InboundMessageID: ult.ID,
			})
			if err != nil {
				// Falha ABERTA, de propósito. Se o cadeado no banco não responde
				// — tabela ainda não criada, banco com soluço — o que sobra é o
				// guarda em memória, que é o que já havia antes dele existir.
				// Responder duas vezes é ruim; ficar mudo é pior, e é o único
				// dos dois que o cliente não consegue contornar.
				s.log.Warn("sem o cadeado do turno; seguindo só com o guarda em memória",
					"conversa", convID, "err", err)
			} else if n == 0 {
				return // outro processo já está respondendo a esta mensagem
			}

			if _, err := s.RodarTurnoAgente(ctx, contaID, convID); err != nil {
				if !errors.Is(err, agent.ErrAgenteDesligado) && !errors.Is(err, agent.ErrSemChave) {
					s.log.Warn("turno do agente falhou", "conversa", convID, "err", err)
				}
				return
			}
			// Segunda volta só se o lead falou de novo DURANTE o turno — senão o
			// laço termina aqui na checagem de "última é nossa".
		}
	}()
}

// ---------------------------------------------------------------- auxiliares

// ehIdentificadorLID diz se o identificador é um LID do WhatsApp (não é
// telefone). O parser do provedor já prefere o número real; isto é a guarda de
// quem chega mesmo assim só com o LID.
func ehIdentificadorLID(jid string) bool {
	return strings.HasSuffix(jid, "@lid")
}

// telefoneDoJID extrai os dígitos do identificador que o provedor manda —
// "5511999998888@s.whatsapp.net", com sufixo de aparelho ou já limpo.
func telefoneDoJID(jid string) string {
	if i := strings.IndexByte(jid, '@'); i >= 0 {
		jid = jid[:i]
	}
	if i := strings.IndexByte(jid, ':'); i >= 0 {
		jid = jid[:i]
	}
	var b strings.Builder
	for _, r := range jid {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// contemPalavra procura uma palavra de opt-out como palavra inteira da
// mensagem — "parar" casa com "PARAR!" mas não com "preparar".
func contemPalavra(palavras []string, texto string) bool {
	campos := strings.FieldsFunc(strings.ToLower(texto), func(r rune) bool {
		letraOuDigito := ('a' <= r && r <= 'z') || ('0' <= r && r <= '9') || strings.ContainsRune("áàâãéêíóôõúüç", r)
		return !letraOuDigito
	})
	for _, p := range palavras {
		alvo := strings.ToLower(strings.TrimSpace(p))
		if alvo == "" {
			continue
		}
		for _, c := range campos {
			if c == alvo {
				return true
			}
		}
	}
	return false
}

// dentroDoHorario diz se o agente pode falar agora, no fuso da conta. Janela
// que cruza a meia-noite (22:00–06:00) é válida. Config ilegível não cala a
// IA: na dúvida, dentro.
func dentroDoHorario(inicio, fim, fuso string, agora time.Time) bool {
	loc, err := time.LoadLocation(fuso)
	if err != nil {
		return true
	}
	abre, err1 := time.Parse("15:04", strings.TrimSpace(inicio))
	fecha, err2 := time.Parse("15:04", strings.TrimSpace(fim))
	if err1 != nil || err2 != nil {
		return true
	}
	local := agora.In(loc)
	minutos := local.Hour()*60 + local.Minute()
	a := abre.Hour()*60 + abre.Minute()
	f := fecha.Hour()*60 + fecha.Minute()
	if a == f {
		return true
	}
	if a < f {
		return minutos >= a && minutos < f
	}
	return minutos >= a || minutos < f // janela atravessando a meia-noite
}

// agenteAtendeNestaEtapa diz se o agente pode responder nesta conversa, dado
// em qual etapa o card está agora.
//
// FAIL-OPEN nos dois casos de dúvida, e de propósito:
//
//   - permitidas vazia: nenhuma restrição foi configurada. É o estado de toda
//     conta hoje, e precisa continuar atendendo em qualquer etapa — a coluna
//     allowed_stages nasceu depois de contas em produção, e fail-closed aqui
//     emudeceria todo agente existente no instante em que a coluna passasse a
//     existir;
//   - etapaAtual é uuid.Nil: a conversa não tem etapa resolvida (conta solo,
//     sem Kommo, ou ainda não sincronizada). Não há o que filtrar, e barrar a
//     resposta pela ausência de um dado que a conta nem produz seria trocar
//     "sem restrição" por "restrição por acidente".
//
// Fora desses dois casos, é allow-list simples: só responde se a etapa atual
// estiver na lista.
func agenteAtendeNestaEtapa(permitidas []uuid.UUID, etapaAtual uuid.UUID) bool {
	if len(permitidas) == 0 || etapaAtual == uuid.Nil {
		return true
	}
	for _, id := range permitidas {
		if id == etapaAtual {
			return true
		}
	}
	return false
}

// audioDeEntrada é o que sobra de uma nota de voz do lead depois de baixada:
// o texto para a IA ler e o arquivo para o atendente ouvir.
type audioDeEntrada struct {
	Transcricao string
	Chave       string // no bucket; a URL é assinada só na leitura da thread
	Mime        string
	Segundos    int
}

// processarAudioDeEntrada baixa a nota de voz do provedor UMA vez e faz as duas
// coisas que ela precisa: guardar o arquivo (para a thread poder tocar) e
// transcrever via Whisper (para a IA poder responder).
//
// Um download só, de propósito: o mesmo áudio serve aos dois, e o link do
// provedor é de vida curta — pedir de novo mais tarde já falhou antes.
//
// Falha aqui NUNCA derruba a ingestão — a mensagem é gravada de qualquer jeito,
// porque um lead tentando falar com a empresa não pode ficar sem resposta
// nenhuma por causa de uma transcrição ou de um upload que não saiu. E as duas
// metades falham separado: sem chave da OpenAI o áudio ainda fica guardado e
// tocável; sem bucket, a transcrição ainda chega à IA.
func (s *Servidor) processarAudioDeEntrada(ctx context.Context, contaID uuid.UUID, conv dbv1.Conversation, ev conversation.EventoEntrada) audioDeEntrada {
	var out audioDeEntrada
	if ev.MidiaID == "" || s.whatsapp == nil || s.credenciais == nil {
		return out
	}

	creds, err := s.credenciaisDaConversa(ctx, contaID, conv.ID)
	if err != nil {
		s.log.WarnContext(ctx, "não consegui credenciais do WhatsApp para baixar áudio",
			"conversa", conv.ID, "err", err)
		return out
	}

	audio, mimeType, err := s.whatsapp.BaixarMidia(ctx, creds, ev.MidiaID)
	if err != nil {
		s.log.WarnContext(ctx, "não baixei o áudio do provedor",
			"conversa", conv.ID, "midia_id", ev.MidiaID, "err", err)
		return out
	}
	return s.processarAudioBaixado(ctx, contaID, conv, ev, audio, mimeType)
}

// processarAudioBaixado guarda e transcreve um áudio do lead já em mãos — o
// que o uazapi entrega por id, ou o que o Instagram entrega por URL.
func (s *Servidor) processarAudioBaixado(ctx context.Context, contaID uuid.UUID, conv dbv1.Conversation, ev conversation.EventoEntrada, audio []byte, mimeType string) audioDeEntrada {
	var out audioDeEntrada
	if len(audio) == 0 {
		s.log.WarnContext(ctx, "áudio baixado veio vazio", "conversa", conv.ID, "midia_id", ev.MidiaID)
		return out
	}
	out.Mime = mimeType
	out.Segundos = conversation.DuracaoDeAudio(audio)

	if s.midia != nil {
		if chave, err := s.midia.GuardarAudio(ctx, contaID, mimeType, audio); err != nil {
			s.log.WarnContext(ctx, "não guardei o áudio do lead no bucket; a thread fica só com a transcrição",
				"conversa", conv.ID, "midia_id", ev.MidiaID, "err", err)
		} else {
			out.Chave = chave
		}
	}

	out.Transcricao = s.transcrever(ctx, contaID, conv, ev, audio, mimeType)
	return out
}

// transcrever devolve o texto do áudio via Whisper, ou vazio quando a conta não
// tem como transcrever.
//
// O Whisper da ZielHub (no Hermes) vem primeiro, para toda conta que alcança o
// Hermes: com a chave dela ou com a da instalação. O áudio fica no servidor da
// ZielHub, e a conta não precisa de chave da OpenAI. Em 27/10 a Sonhar, no
// Hermes e sem essa chave, recebia todo áudio de lead sem texto.
//
// A OpenAI fica de reserva, para quem não alcança o Hermes e para quando ele
// falha. A DeepSeek não transcreve: uma conta nela sem chave da OpenAI nem
// Hermes recebe os áudios sem texto. O agente responde ao resto, e o
// diagnóstico do painel avisa.
func (s *Servidor) transcrever(ctx context.Context, contaID uuid.UUID, conv dbv1.Conversation, ev conversation.EventoEntrada, audio []byte, mimeType string) string {
	if texto, ok := s.transcreverNoHermes(ctx, contaID, conv, ev, audio, mimeType); ok {
		return texto
	}
	if s.novoLLM == nil {
		return ""
	}
	chave, _, err := s.chaveOpenAI(ctx, contaID)
	if err != nil {
		// Comum e esperado: conta sem chave da OpenAI configurada. Numa conta
		// na OpenAI nem o turno roda sem ela; numa conta na DeepSeek o turno
		// roda e só o áudio fica sem texto. Nos dois casos, não vale um WARN a
		// cada áudio.
		return ""
	}
	texto, err := s.novoLLM(chave).Transcrever(ctx, audio, mimeType)
	if err != nil {
		s.log.WarnContext(ctx, "transcrição do áudio falhou",
			"conversa", conv.ID, "midia_id", ev.MidiaID, "bytes", len(audio), "err", err)
		return ""
	}
	return strings.TrimSpace(texto)
}

// prazoDaTranscricaoNoHermes: a transcrição roda dentro do webhook, antes de a
// mensagem ser gravada. O cliente do Hermes espera até dois minutos por
// tentativa, que é o tempo de um turno na fila da GPU. Um áudio não pode segurar
// o webhook tanto, e depois do prazo a OpenAI ainda tenta.
const prazoDaTranscricaoNoHermes = 45 * time.Second

// transcreverNoHermes é a primeira tentativa de transcrever. ok=false manda
// para a OpenAI: a conta não alcança o Hermes, ou ele falhou.
func (s *Servidor) transcreverNoHermes(ctx context.Context, contaID uuid.UUID, conv dbv1.Conversation, ev conversation.EventoEntrada, audio []byte, mimeType string) (string, bool) {
	if s.novoLLMHermes == nil {
		return "", false
	}
	chave, _, err := s.chaveHermes(ctx, contaID)
	if err != nil {
		// Sem chave é o caso comum (conta fora do Hermes) e não vale linha.
		if !errors.Is(err, agent.ErrSemChave) {
			s.log.WarnContext(ctx, "chave do Hermes ilegível; a transcrição vai para a OpenAI", "conta", contaID, "err", err)
		}
		return "", false
	}
	ctxHermes, cancelar := context.WithTimeout(ctx, prazoDaTranscricaoNoHermes)
	defer cancelar()
	texto, err := s.novoLLMHermes(chave).Transcrever(ctxHermes, audio, mimeType)
	if err != nil {
		s.log.WarnContext(ctx, "transcrição no Hermes falhou; tento a OpenAI",
			"conversa", conv.ID, "midia_id", ev.MidiaID, "bytes", len(audio), "err", err)
		return "", false
	}
	return strings.TrimSpace(texto), true
}
