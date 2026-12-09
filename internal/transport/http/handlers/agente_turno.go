package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
	"github.com/agenciabs7/kommohub/internal/domain/account"
	"github.com/agenciabs7/kommohub/internal/domain/agent"
	"github.com/agenciabs7/kommohub/internal/domain/janela"
)

// RodarTurnoAgente roda um turno do agente de IA numa conversa: monta o contexto,
// deixa o modelo decidir (responder ou usar ferramentas), executa as ferramentas
// — as de card mirando SEMPRE o card mais antigo, igual às automações — e envia a
// resposta ao lead. Devolve o texto respondido (vazio se só usou ferramentas).
func (s *Servidor) RodarTurnoAgente(ctx context.Context, contaID, conversaID uuid.UUID) (string, error) {
	agente, err := s.q().BuscarAgenteV1(ctx, contaID)
	if err != nil {
		return "", fmt.Errorf("agente da conta %s não configurado: %w", contaID, err)
	}
	if !agente.Active {
		s.turnoMudo(ctx, contaID, conversaID, "agente desligado nesta conta")
		return "", agent.ErrAgenteDesligado
	}

	conv, err := s.q().BuscarConversaV1(ctx, dbv1.BuscarConversaV1Params{ID: conversaID, AccountID: contaID})
	if err != nil {
		return "", fmt.Errorf("conversa %s não encontrada: %w", conversaID, err)
	}

	// O espelho de áudio decide AQUI, antes de qualquer escrita: durante o
	// turno, enviar_produto insere mensagens `out` e a "última mensagem" já
	// não seria a do lead. Neste instante ela é exatamente a mensagem da
	// rajada que armou o turno. A leitura só acontece para quem ligou a flag
	// — o tick passa por centena e meia de conversas e não paga esta query à
	// toa. Rajada de áudio+texto: vale a última; falha na leitura vira texto.
	espelharAudio := false
	if agente.ResponderComAudio {
		if ult, err := s.q().UltimaMensagemDaConversaV1(ctx, dbv1.UltimaMensagemDaConversaV1Params{
			ConversationID: conversaID, AccountID: contaID,
		}); err == nil {
			espelharAudio = ult.Direction == "in" && ult.Type == "audio"
		}
	}

	// A IA pode estar ligada na conta e desligada NESTE número: é o cliente que
	// quer a IA no comercial e humano no suporte. O número segue no ar — o
	// atendente recebe e responde pelo painel normalmente.
	if !s.iaAtendeNesteNumero(ctx, contaID, conversaID) {
		s.turnoMudo(ctx, contaID, conversaID, "IA desligada no número por onde a conversa entrou")
		return "", agent.ErrAgenteDesligado
	}
	// Numa integração a IA responde um FIO, e o interruptor depende dele: a
	// pergunta do anúncio é pública e tem o seu. Sem fio esperando, não há o
	// que responder.
	if ehIntegracao(conv) {
		if motivo := s.motivoDeNaoResponderNaIntegracao(ctx, contaID, conv); motivo != "" {
			s.turnoMudo(ctx, contaID, conversaID, motivo)
			return "", agent.ErrAgenteDesligado
		}
	}

	// O modelo do agente decide o provedor (OpenAI, DeepSeek ou Hermes) e a chave.
	rota, err := s.rotaDoModelo(ctx, contaID, agente.Model)
	if errors.Is(err, agent.ErrSemChave) {
		s.turnoMudo(ctx, contaID, conversaID, rota.motivoSemChave())
		return "", err
	}
	if err != nil {
		return "", err
	}
	if rota.DaPlataforma {
		// O consumo desta conta vai na chave da agência. É ela quem cobra de
		// volta, então o rastro precisa existir desde a primeira conversa.
		s.log.InfoContext(ctx, "turno na chave da plataforma", "conta", contaID, "conversa", conversaID,
			"provedor", rota.Provedor)
	}
	if rota.LLM == nil {
		// A mensagem da OpenAI é a de sempre; a dos outros diz qual faltou —
		// processo sem a fábrica é deploy esquecido (ou, no Hermes, instalação
		// sem HERMES_BASE_URL), e o log precisa apontar.
		if rota.Provedor != agent.ProvedorOpenAI {
			return "", errors.New(rota.nomeDoProvedor() + " indisponível neste processo")
		}
		return "", errors.New("LLM indisponível neste processo")
	}
	modelo := rota.LLM

	kc, _ := s.clienteKommo(ctx, contaID) // pode ser nil; as ferramentas de card avisam

	req, maxVoltas := s.montarRequisicaoDoTurno(ctx, contaID, agente, conv, kc != nil,
		momentoDoTurno{Agora: time.Now()}, s.historicoParaLLM(ctx, contaID, conv.ID))

	resposta, err := s.rodarVoltas(ctx, modelo, req, maxVoltas,
		func(ch agent.Chamada) string { return s.executarFerramentaAgente(ctx, contaID, conv, kc, ch) },
		func(uso agent.Uso, _ time.Duration) {
			// O cache de prompt é automático e silencioso: a única evidência
			// de que está pegando é este número. Sem ele, "ligamos o cache"
			// seria fé. Enquanto a tabela ai_usage não existe (lacuna 8), o
			// log é a contabilidade — e agora dá para somar quanto foi cobrado
			// pela metade.
			s.log.InfoContext(ctx, "uso de IA",
				"tarefa", "turno", "modelo", uso.Modelo, "provedor", rota.Provedor, "conta", contaID,
				"tokens_in", uso.TokensEntrada, "tokens_out", uso.TokensSaida,
				"tokens_cache", uso.TokensCache,
				"cache_pct", percentualDeCache(uso))
		})
	if err != nil {
		if errors.Is(err, agent.ErrSemChave) {
			// A chave que FALTA já virou linha lá em cima. Esta é a que existe e
			// o provedor recusou (401/403) — e quem chama não loga ErrSemChave,
			// porque para a falta já há linha. Sem esta, o turno morria sem
			// rastro: foram dez turnos da Sonhar em 27/10 sem uma linha sequer.
			s.turnoMudo(ctx, contaID, conversaID, "chave recusada por "+rota.nomeDoProvedor()+": "+err.Error())
		}
		return "", fmt.Errorf("turno do agente falhou: %w", err)
	}

	if limpa := semMarcasDoHistorico(resposta); limpa != strings.TrimSpace(resposta) {
		if limpa == "" {
			s.turnoMudo(ctx, contaID, conversaID, "a resposta do modelo era só marcação do histórico ([atendente], [enviamos …]); nada foi enviado")
			return "", nil
		}
		resposta = limpa
	}
	if strings.TrimSpace(resposta) == "" {
		// O modelo rodou e não produziu texto. Acontece de forma legítima — o
		// turno pode ter só usado ferramentas —, mas playbook vazio e teto de
		// voltas estourado terminam AQUI do mesmo jeito, e sem esta linha os
		// três casos são indistinguíveis de fora.
		s.turnoMudo(ctx, contaID, conversaID, "o modelo terminou o turno sem texto para enviar")
		return resposta, nil
	}
	s.avisarLinkRepetido(ctx, contaID, conversaID, "turno", rota, resposta)
	s.enviarRespostaAgente(ctx, contaID, conv, resposta, espelharAudio, agente.VozElevenlabs, ritmoValido(agente.RitmoResposta))
	return resposta, nil
}

// momentoDoTurno diz de QUANDO é o turno que se monta.
//
// No turno de verdade é agora, e nada fica de fora. A banca de modelos remonta
// turnos que já aconteceram: ali o relógio que o modelo lê ("HOJE é…") precisa
// ser o daquele momento, e a ficha e o resumo não podem trazer o que o lead só
// disse depois — senão o candidato responde sabendo o futuro.
type momentoDoTurno struct {
	Agora time.Time
	// Ate corta o contexto do lead no instante dado. Zero não corta: o turno
	// de produção vê tudo que existe, sem depender de relógio de aplicação e
	// de banco concordarem ao segundo.
	Ate time.Time
}

// montarRequisicaoDoTurno é tudo que o modelo recebe num turno — e nada do que
// ele vai fazer. Mora separada do laço de voltas porque a banca de modelos
// precisa do MESMO pedido que produção monta: um pedido reconstruído à parte
// divergiria na primeira ferramenta nova, e a banca passaria a comparar
// modelos num sistema que não é o nosso.
//
// temKommo, e não o cliente do Kommo: montar o pedido não fala com o CRM, só
// decide quais ferramentas de card existem.
func (s *Servidor) montarRequisicaoDoTurno(ctx context.Context, contaID uuid.UUID, agente dbv1.AiAgent,
	conv dbv1.Conversation, temKommo bool, momento momentoDoTurno, historico []agent.Fala,
) (agent.Requisicao, int) {
	maxVoltas := int(agente.MaxToolCalls)
	if maxVoltas <= 0 {
		maxVoltas = 4
	}

	// Os campos com preenchimento por IA servem a DOIS consumidores: a
	// descrição da ferramenta preencher_campo e a variável {{campos_pendentes}}
	// do prompt. Uma consulta só.
	camposComIA, _ := s.q().ListarCamposAiFillV1(ctx, contaID)

	// O playbook da conta pode usar as variáveis que o contrato promete desde
	// sempre. Até aqui elas chegavam ao modelo como chave crua ("{{nome_lead}}"),
	// porque a interpolação só existia nas cadências e nas automações.
	// Uma coleta só alimenta os dois consumidores: as variáveis do playbook e
	// o bloco de contexto que vai no fim do prompt.
	ctxLead := s.coletarContextoDoLead(ctx, contaID, conv, camposComIA, momento.Ate)

	sistema, desconhecidas := interpolarPromptDoAgente(agente.SystemPrompt, dadosDoPrompt{
		NomeLead:        conv.Name,
		Telefone:        conv.Phone,
		Empresa:         ctxLead.Empresa,
		Funil:           conv.Funnel,
		EtapaAtual:      conv.Stage,
		CamposPendentes: strings.Join(ctxLead.Pendentes, ", "),
	})
	if len(desconhecidas) > 0 {
		// O operador escreveu {{nome_do_lead}} e não tem como descobrir sozinho
		// por que a frase saiu truncada.
		s.log.WarnContext(ctx, "variável desconhecida no prompt do agente; removida da frase",
			"conta", contaID, "variaveis", desconhecidas)
	}

	req := agent.Requisicao{
		Modelo:      agente.Model,
		Temperatura: float64(agente.Temperature),
		// Só o playbook da conta. A data e a origem do lead saíram daqui e foram
		// para ContextoFinal: elas mudam a cada chamada, e no prompt do sistema
		// quebravam o cache de prompt da OpenAI logo no começo — o prefixo
		// mudava a cada MINUTO, então nada dos ~9 mil tokens seguintes era
		// reaproveitado. A informação continua chegando ao modelo, só que no fim.
		Sistema:     sistema,
		Historico:   historico,
		Ferramentas: ferramentasHabilitadas(agente.Tools, temKommo),
		// Sem a data, "amanhã às 16h" virava data inventada quando a IA
		// preenchia a ficha.
		// O que um vendedor saberia antes de responder: com quem fala, onde o
		// lead está no funil, o que ele já informou e o que falta. Vai no FIM
		// pela mesma razão da data — é dado por conversa, e no prompt do
		// sistema quebraria o cache compartilhado pela conta inteira.
		ContextoFinal: linhaDeHoje(momento.Agora, s.localDaConta(ctx, contaID)) +
			avisoDasMarcas +
			linhaDaFonte(s.fonteDoLead(ctx, contaID, conv.ID)) +
			linhaDoCanal(conv) +
			s.linhaDaIntegracao(ctx, contaID, conv) +
			blocoDeContexto(ctxLead),
		// O prefixo é o mesmo para toda conversa desta conta: mesmo playbook,
		// mesmas ferramentas, mesmo catálogo.
		ChaveDeCache: "conta-" + contaID.String(),
		// Rede de segurança contra resposta quilométrica. Trunca, não resume —
		// a brevidade de verdade vem do playbook, não daqui.
		MaxTokens: int(agente.MaxTokensResposta),
	}

	// O modelo só consegue agendar follow-up dizendo o NOME da cadência — então
	// os nomes disponíveis vão na descrição da ferramenta, não na sorte.
	for i := range req.Ferramentas {
		if req.Ferramentas[i].Nome != "agendar_followup" {
			continue
		}
		if cads, err := s.q().ListarCadenciasV1(ctx, contaID); err == nil {
			nomes := make([]string, 0, len(cads))
			for _, c := range cads {
				if c.Active {
					nomes = append(nomes, c.Name)
				}
			}
			if len(nomes) > 0 {
				req.Ferramentas[i].Descricao += " Cadências disponíveis: " + strings.Join(nomes, ", ") + "."
			}
		}
	}

	// mover_card: a IA só pode mover para as etapas que o operador liberou, cada
	// uma com o critério (a observação). Injeta isso na descrição da ferramenta;
	// sem etapa liberada, a ferramenta nem é oferecida — o freio do "bagunçando o
	// CRM". aplicarEtapaExtraida/ferramentaMoverCard ainda barram um id fora da
	// lista (o modelo alucinar não move o card).
	req.Ferramentas = ajustarMoverCard(req.Ferramentas, s.etapasLiberadasDaConta(ctx, contaID))

	// preencher_campo: o modelo PRECISA da lista de campos e do id de cada um —
	// sem ela, o schema só pedia um "id local do campo" que ele não conhecia, e
	// os campos personalizados nunca eram preenchidos na conversa. Injeta os
	// campos com preenchimento por IA ligado (id, tipo, opções, instrução); sem
	// nenhum, a ferramenta nem é oferecida.
	if len(camposComIA) > 0 {
		req.Ferramentas = ajustarPreencherCampo(req.Ferramentas, camposComIA)
	}

	// enviar_produto: o modelo precisa da lista para escolher — id, nome e a
	// descrição que o operador escreveu. Sem produto ativo, a ferramenta sai:
	// pior do que não ter é o modelo prometer uma foto que não vai chegar.
	if produtos, err := s.q().ListarProdutosAtivosV1(ctx, contaID); err == nil {
		req.Ferramentas = ajustarEnviarProduto(req.Ferramentas, produtos)
	}

	// buscar_produtos e detalhes_do_produto: só com o servidor MCP conectado
	// nesta conta — oferecer sem ter onde buscar seria o modelo prometendo
	// consulta que falha —, e com os parâmetros que o próprio servidor declara
	// (ver ajustarCatalogo). A descrição só é pedida quando alguma das duas
	// está ligada: conta que desligou o catálogo não paga a ida ao servidor.
	temCatalogo := s.catalogoRemotoDaConta(ctx, contaID) != nil
	var descricao *agent.DescricaoDoCatalogo
	if temCatalogo && (temFerramenta(req.Ferramentas, "buscar_produtos") || temFerramenta(req.Ferramentas, "detalhes_do_produto")) {
		descricao = s.descricaoDoCatalogo(ctx, contaID)
	}
	req.Ferramentas = ajustarCatalogo(req.Ferramentas, temCatalogo, descricao)

	// Consulta obrigatória: a primeira chamada do turno é FORÇADA a ser
	// buscar_produtos, e a IA só responde depois de olhar o catálogo. O laço
	// limpa o campo após a primeira volta; e forçar consome uma volta inteira,
	// então o teto local sobe para caber a resposta.
	if req.FerramentaObrigatoria = forcarBuscaDeProdutos(req.Ferramentas, agente.McpConsultaObrigatoria); req.FerramentaObrigatoria != "" && maxVoltas < 2 {
		maxVoltas = 2
	}

	// O que o operador ligou versus o que o modelo vai receber. As exigências de
	// cada ferramenta descartavam em silêncio, e de fora isso era idêntico a "a
	// IA decidiu não usar" — semanas de ferramenta ligada sem efeito nenhum.
	if ligadas := ferramentasHabilitadas(agente.Tools, temKommo); len(ligadas) != len(req.Ferramentas) {
		oferecidas := map[string]bool{}
		for _, f := range req.Ferramentas {
			oferecidas[f.Nome] = true
		}
		temKommoAgora, temMCP, camposComIA, etapasLib, produtos := s.exigenciasDaConta(ctx, contaID)
		for _, f := range ligadas {
			if oferecidas[f.Nome] {
				continue
			}
			s.log.WarnContext(ctx, "ferramenta ligada mas NÃO oferecida ao modelo",
				"conta", contaID, "conversa", conv.ID, "ferramenta", f.Nome,
				"motivo", motivoIndisponivel(f.Nome, temKommoAgora, temMCP, camposComIA, etapasLib, produtos, descricao != nil && descricao.Detalhe != nil))
		}
	}
	// Depois do aviso acima de propósito: o fio tirar uma ferramenta não é
	// configuração faltando, é a regra da plataforma.
	req.Ferramentas = s.ferramentasDoFio(ctx, contaID, conv, req.Ferramentas)
	return req, maxVoltas
}

// rodarVoltas é o laço de ida e volta com o modelo: vai e volta enquanto ele
// pedir ferramentas, até o teto de max_tool_calls — a trava que impede um
// agente de rodar em círculo gastando tokens (lacuna do v1, que não tinha
// teto). Devolve o texto final; vazio quando o modelo só usou ferramentas ou
// o teto estourou.
//
// Quem EXECUTA as ferramentas é quem chama. No turno é executarFerramentaAgente,
// com os efeitos de verdade; na banca de modelos é o executor que só deixa o
// catálogo rodar e simula o resto. É parâmetro de produção, não gancho de
// teste: o laço é o mesmo, o que muda é o mundo em que ele toca.
func (s *Servidor) rodarVoltas(ctx context.Context, modelo agent.LLM, req agent.Requisicao, maxVoltas int,
	executar func(agent.Chamada) string, aoUsar func(agent.Uso, time.Duration),
) (string, error) {
	for volta := 0; volta < maxVoltas; volta++ {
		inicio := time.Now()
		r, err := modelo.Completar(ctx, req)
		// A obrigação vale só para a primeira chamada — mantida, o modelo seria
		// forçado a buscar de novo a cada volta e nunca produziria texto.
		req.FerramentaObrigatoria = ""
		if err != nil {
			return "", err
		}
		if aoUsar != nil {
			aoUsar(r.Uso, time.Since(inicio))
		}
		if len(r.Chamadas) == 0 {
			return r.Texto, nil
		}
		// Guarda o que o modelo pediu e o resultado de cada ferramenta, para a
		// volta seguinte enxergar o que aconteceu.
		req.Historico = append(req.Historico, agent.Fala{Papel: agent.PapelAgente, Texto: r.Texto, Chamadas: r.Chamadas})
		for _, ch := range r.Chamadas {
			req.Historico = append(req.Historico, agent.Fala{Papel: agent.PapelFerramenta, ChamadaID: ch.ID, Texto: executar(ch)})
		}
	}
	return "", nil
}

// turnoMudo registra POR QUE o lead não recebeu resposta.
//
// Existe porque todo motivo de silêncio do agente era silencioso também no log:
// sem chave, agente desligado, IA desligada no número, modelo sem texto. Um
// cliente ficou dias sem uma única resposta e não havia uma linha em lugar
// nenhum que dissesse o motivo — o diagnóstico exigiu consulta ao banco de
// produção. Uma linha por turno é barato; a alternativa é adivinhar.
func (s *Servidor) turnoMudo(ctx context.Context, contaID, conversaID uuid.UUID, motivo string) {
	s.log.InfoContext(ctx, "agente não respondeu", "conta", contaID, "conversa", conversaID, "motivo", motivo)
}

// historicoParaLLM lê as últimas mensagens da conversa em ordem cronológica.
func (s *Servidor) historicoParaLLM(ctx context.Context, contaID, convID uuid.UUID) []agent.Fala {
	return s.historicoAte(ctx, contaID, convID, nil)
}

// historicoAte é o histórico visto de um instante: só o que foi dito ANTES
// dele. nil é agora. A banca de modelos usa o corte para reconstituir o que o
// agente tinha diante de si no momento em que respondeu — o cursor já existia
// na query, para a paginação do painel.
func (s *Servidor) historicoAte(ctx context.Context, contaID, convID uuid.UUID, antes *time.Time) []agent.Fala {
	params := dbv1.ListarMensagensV1Params{ConversationID: convID, AccountID: contaID, Lim: 40}
	if antes != nil {
		params.FiltrarAntes = true
		params.Antes = pgtype.Timestamptz{Time: *antes, Valid: true}
	}
	msgs, _ := s.q().ListarMensagensV1(ctx, params)

	falas := make([]agent.Fala, 0, len(msgs))
	// A query devolve da mais nova para a mais velha; inverte para o modelo ler
	// na ordem em que a conversa aconteceu.
	var anterior time.Time
	for i := len(msgs) - 1; i >= 0; i-- {
		m := msgs[i]
		texto, papel, ok := textoDaMensagemParaLLM(m)
		if !ok {
			continue
		}
		// Quanto tempo passou desde a fala anterior. Sem isto o modelo lê
		// "vou pensar" de três dias atrás como a frase imediatamente
		// anterior, e retoma como se a conversa não tivesse parado.
		if quando, ok := stampDaMensagem(m); ok {
			if !anterior.IsZero() {
				if marca := marcadorDeIntervalo(int(quando.Sub(anterior).Minutes())); marca != "" {
					texto = marca + " " + texto
				}
			}
			anterior = quando
		}
		falas = append(falas, agent.Fala{Papel: papel, Texto: texto})
	}
	return falas
}

// stampDaMensagem lê o instante da mensagem; inválido devolve false, e aí o
// histórico simplesmente não ganha marcador de intervalo.
func stampDaMensagem(m dbv1.Message) (time.Time, bool) {
	if !m.CreatedAt.Valid {
		return time.Time{}, false
	}
	return m.CreatedAt.Time, true
}

// tetoDaFalaNoHistorico corta cada mensagem antes de entrar no prompt. A
// transcrição do resumo já cortava em 600 caracteres (ver encurtar); o
// histórico do turno não cortava nada, e quarenta notas de voz longas viravam
// um prompt caro sem melhorar resposta nenhuma.
const tetoDaFalaNoHistorico = 600

// textoDaMensagemParaLLM decide o que o modelo lê de uma mensagem da thread —
// e de quem ele acha que ela é. Devolve false quando não há o que dizer.
//
// É função pura de propósito: as três decisões daqui já produziram defeito em
// produção, e cada uma é um caso de tabela num teste sem banco.
func textoDaMensagemParaLLM(m dbv1.Message) (string, agent.Papel, bool) {
	// Evento do sistema (handoff, pausa, troca de etapa) não é fala de ninguém.
	// Caía no papel padrão — o do LEAD —, e o modelo lia "Conversa assumida
	// pela equipe" como se o cliente tivesse dito isso.
	if m.Author == "system" || m.Type == "event" {
		return "", agent.PapelLead, false
	}

	// Quem fala pelo lado da empresa entra como assistant nos dois casos. Pôr
	// a fala do atendente como `user` seria pior: o modelo acharia que foi o
	// LEAD quem prometeu o orçamento.
	papel := agent.PapelLead
	if m.Author == "ai" || m.Author == "human" {
		papel = agent.PapelAgente
	}

	texto := m.Body
	if strings.TrimSpace(texto) == "" && m.Transcription != "" {
		if m.Direction == "in" {
			// O rótulo avisa que a fala veio de uma nota de voz transcrita —
			// pode ter erro. Só vale para o que ENTROU: a nota de voz que a
			// IA mandou é texto que ela mesma escreveu, e rotulá-la assim
			// fazia o modelo raciocinar sobre erros de transcrição das
			// próprias palavras.
			texto = "[áudio transcrito] " + m.Transcription
		} else {
			texto = m.Transcription
		}
	}
	// Mídia não pode sumir: o lead manda "é esse aqui ó" com a foto em outra
	// mensagem, e sem esta marca a IA responde como se nada tivesse chegado —
	// o que é tão robótico quanto parece. Com legenda, a marca vem antes dela
	// ("[enviamos um documento: proposta.pdf] segue a proposta"): a legenda
	// sozinha esconde que um arquivo foi junto. O áudio já chega transcrito,
	// com marca própria.
	if rotulo := rotuloDeMidia(m.Type); rotulo != "" {
		if m.MediaName != "" {
			rotulo += ": " + m.MediaName
		}
		marca := "[enviamos " + rotulo + "]"
		if papel == agent.PapelLead {
			marca = "[o lead enviou " + rotulo + "]"
		}
		switch {
		case strings.TrimSpace(texto) == "":
			texto = marca
		case m.Type != "audio":
			texto = marca + " " + texto
		}
	}
	if strings.TrimSpace(texto) == "" {
		return "", papel, false
	}

	// O comentário é público e foi feito num post: o modelo precisa saber que
	// não foi uma mensagem no Direct.
	if m.Type == "comment" {
		texto = "[comentou num post do Instagram] " + texto
	}
	// A pergunta do anúncio também é pública, e o anúncio muda a resposta.
	if m.Type == "question" {
		texto = "[pergunta pública" + noAnuncio(m.Contexto) + "] " + texto
	}
	// A marca do atendente é o que impede o modelo de repetir ou contradizer
	// o que uma PESSOA prometeu em nome da empresa.
	if m.Author == "human" {
		texto = "[atendente] " + texto
	}
	return encurtar(texto, tetoDaFalaNoHistorico), papel, true
}

// marcaDoHistorico casa as marcas que textoDaMensagemParaLLM e
// marcadorDeIntervalo põem nas falas. Elas são anotação para o modelo, não
// conversa. Em 27/10 o Qwen da Sonhar mandou "[atendente] [enviamos um áudio]"
// a um lead: copiou o formato da fala da equipe que estava logo acima no
// histórico.
var marcaDoHistorico = regexp.MustCompile(`\[(atendente|áudio transcrito|enviamos [^\]\n]*|o lead enviou [^\]\n]*|` +
	`comentou num post do Instagram|pergunta pública[^\]\n]*|\d+ (hora|horas|dia|dias|semana|semanas) depois)\]\s*`)

// avisoDasMarcas vai no contexto final de toda mensagem gerada para o lead. O
// GPT entende as marcas sozinho; o Qwen precisa ouvir. semMarcasDoHistorico é
// a rede para quando nem assim.
const avisoDasMarcas = "\n\nAs marcas entre colchetes no histórico, como [atendente], [enviamos um áudio], " +
	"[o lead enviou uma imagem] e [2 horas depois], são anotações do sistema para você e não fazem parte da conversa. " +
	"Nunca escreva uma delas na resposta."

// semMarcasDoHistorico tira da resposta as marcas que o modelo copiou do
// histórico. Resposta que era só marca fica vazia, e quem chama não envia.
func semMarcasDoHistorico(texto string) string {
	return strings.TrimSpace(marcaDoHistorico.ReplaceAllString(texto, ""))
}

// rotuloDeMidia traduz o tipo da mensagem para o que uma pessoa diria que
// recebeu. Tipo desconhecido (ou texto) devolve vazio — inventar "[o lead
// enviou algo]" não ajuda ninguém.
func rotuloDeMidia(tipo string) string {
	switch tipo {
	case "image":
		return "uma imagem"
	case "video":
		return "um vídeo"
	case "audio":
		return "um áudio"
	case "document":
		return "um documento"
	case "sticker":
		return "uma figurinha"
	case "location":
		return "uma localização"
	case "contact":
		return "um contato"
	default:
		return ""
	}
}

// ferramentasHabilitadas traduz as ferramentas ligadas do agente para a porta do
// LLM, anexando o JSON Schema dos parâmetros. Ferramenta sem schema conhecido não
// é oferecida ao modelo.
//
// temKommo filtra as ferramentas de card (mover, preencher, tag) quando a conta
// não tem Kommo: oferecê-las só faria o modelo gastar voltas (e tokens) chamando
// algo que sempre responde "Kommo não configurado".
func ferramentasHabilitadas(raw json.RawMessage, temKommo bool) []agent.Ferramenta {
	out := []agent.Ferramenta{}
	for _, t := range ferramentasDoAgente(raw) {
		esquema := esquemaDaFerramenta(t.Name)
		if !t.Enabled || esquema == nil {
			continue
		}
		if !temKommo && ferramentaExigeKommo(t.Name) {
			continue
		}
		out = append(out, agent.Ferramenta{Nome: t.Name, Descricao: t.Description, Schema: esquema, Escreve: t.Writes})
	}
	return out
}

// ferramentaDeCard diz se a ferramenta escreve no card do Kommo.
func ferramentaDeCard(nome string) bool {
	switch nomeCanonicoDaFerramenta(nome) {
	case "mover_card", "preencher_campo", "adicionar_tag", "remover_tag", "criar_nota", "criar_tarefa":
		return true
	}
	return false
}

// ferramentaExigeKommo é o subconjunto de ferramentaDeCard que SÓ existe com o
// CRM externo. mover_card e preencher_campo saíram da lista: no CRM nativo a
// etapa vive na conversa e o valor de campo em custom_field_values — a IA
// move e preenche sem Kommo nenhum.
func ferramentaExigeKommo(nome string) bool {
	switch nomeCanonicoDaFerramenta(nome) {
	case "adicionar_tag", "remover_tag", "criar_nota", "criar_tarefa":
		return true
	}
	return false
}

// ajustarPreencherCampo injeta na descrição de preencher_campo a lista dos
// campos com preenchimento por IA — id, tipo, opções e instrução de cada um.
// Sem isso o modelo não sabia QUE campo preencher nem o id; sem nenhum campo, a
// ferramenta é retirada.
func ajustarPreencherCampo(fs []agent.Ferramenta, campos []dbv1.CustomField) []agent.Ferramenta {
	out := make([]agent.Ferramenta, 0, len(fs))
	for _, f := range fs {
		if f.Nome != "preencher_campo" {
			out = append(out, f)
			continue
		}
		if len(campos) == 0 {
			continue // nenhum campo com IA ligada: não oferece a ferramenta
		}
		var b strings.Builder
		b.WriteString(f.Descricao)
		b.WriteString(" Use o field_id EXATO de um destes campos, só quando a conversa deixar o valor claro. Datas em AAAA-MM-DD; campos de opção, exatamente uma das opções listadas:")
		for _, c := range campos {
			b.WriteString("\n- " + c.ID.String() + ": " + c.Name + " (" + rotuloTipo(c.FieldType) + ")")
			if c.AiFillInstruction != "" {
				b.WriteString(" — " + c.AiFillInstruction)
			}
			if c.FieldType == "select" || c.FieldType == "multiselect" {
				if ops := opcoesDeCampo(c.Enums); len(ops) > 0 {
					nomes := make([]string, 0, len(ops))
					for _, o := range ops {
						nomes = append(nomes, o.Value)
					}
					b.WriteString(" [opções: " + strings.Join(nomes, "; ") + "]")
				}
			}
		}
		f.Descricao = b.String()
		out = append(out, f)
	}
	return out
}

// ajustarMoverCard injeta na descrição de mover_card as etapas liberadas e o
// critério de cada uma; sem etapa liberada, REMOVE a ferramenta (a IA não move).
func ajustarMoverCard(fs []agent.Ferramenta, etapasLib []etapaLiberada) []agent.Ferramenta {
	out := make([]agent.Ferramenta, 0, len(fs))
	for _, f := range fs {
		if f.Nome != "mover_card" {
			out = append(out, f)
			continue
		}
		if len(etapasLib) == 0 {
			continue // nenhuma etapa liberada: não oferece a ferramenta ao modelo
		}
		var b strings.Builder
		b.WriteString(f.Descricao)
		b.WriteString(" Só mova para uma destas etapas (stage_id), e apenas quando o critério for claramente atendido — na dúvida, não mova:")
		for _, e := range etapasLib {
			b.WriteString("\n- " + e.ID.String() + " (" + e.Nome + ")")
			if strings.TrimSpace(e.Nota) != "" {
				b.WriteString(" — mova quando: " + e.Nota)
			}
		}
		f.Descricao = b.String()
		out = append(out, f)
	}
	return out
}

func esquemaDaFerramenta(nome string) json.RawMessage {
	switch nomeCanonicoDaFerramenta(nome) {
	case "mover_card":
		return json.RawMessage(`{"type":"object","properties":{"stage_id":{"type":"string","description":"id local da etapa de destino"}},"required":["stage_id"]}`)
	case "preencher_campo":
		return json.RawMessage(`{"type":"object","properties":{"field_id":{"type":"string","description":"id local do campo"},"value":{"type":"string"}},"required":["field_id","value"]}`)
	case "adicionar_tag":
		return json.RawMessage(`{"type":"object","properties":{"tag_id":{"type":"string","description":"id local da tag"}},"required":["tag_id"]}`)
	case "passar_para_humano":
		return json.RawMessage(`{"type":"object","properties":{"motivo":{"type":"string"}}}`)
	case "agendar_followup":
		return json.RawMessage(`{"type":"object","properties":{"cadencia":{"type":"string","description":"nome da cadência de follow-up (opcional quando só existe uma)"}}}`)
	case "notificar_equipe":
		return json.RawMessage(`{"type":"object","properties":{"mensagem":{"type":"string","description":"o que a equipe precisa saber"}},"required":["mensagem"]}`)
	case "criar_nota":
		return json.RawMessage(`{"type":"object","properties":{"texto":{"type":"string","description":"o que registrar no histórico do card, em uma ou duas frases"}},"required":["texto"]}`)
	case "criar_tarefa":
		return json.RawMessage(`{"type":"object","properties":{"texto":{"type":"string","description":"o que a pessoa precisa fazer"},"em_minutos":{"type":"integer","description":"prazo a partir de agora, em minutos; 1440 é amanhã"}},"required":["texto"]}`)
	case "remover_tag":
		return json.RawMessage(`{"type":"object","properties":{"tag_id":{"type":"string","description":"id local da tag a remover"}},"required":["tag_id"]}`)
	case "encerrar_conversa":
		return json.RawMessage(`{"type":"object","properties":{"motivo":{"type":"string","description":"por que o atendimento pode ser encerrado"}}}`)
	case "enviar_produto":
		return json.RawMessage(`{"type":"object","properties":{"produto_id":{"type":"string","description":"id do produto na lista desta ferramenta"}},"required":["produto_id"]}`)
	case "buscar_produtos":
		// O padrão, quando o servidor não declara parâmetros aproveitáveis ou
		// não respondeu. Com o esquema do servidor em mãos, ajustarCatalogo
		// troca este pelos filtros tipados dele.
		return json.RawMessage(`{"type":"object","properties":{"consulta":{"type":"string","description":"o que o lead procura, nas palavras dele: tipo de produto, características, cidade, faixa de preço"}},"required":["consulta"]}`)
	case "detalhes_do_produto":
		// Só vai ao modelo com o esquema do servidor (ajustarCatalogo): o nome
		// do identificador — codeOrSlug, sku, id — é dele.
		return json.RawMessage(`{"type":"object","properties":{"produto":{"type":"string","description":"o código ou identificador do item, como veio na busca"}},"required":["produto"]}`)
	default:
		return nil
	}
}

// executarFerramentaAgente roda a ferramenta que o modelo pediu e devolve o
// resultado em texto — que volta ao modelo como contexto da próxima volta.
func (s *Servidor) executarFerramentaAgente(ctx context.Context, contaID uuid.UUID, conv dbv1.Conversation, kc account.KommoClient, ch agent.Chamada) string {
	switch nomeCanonicoDaFerramenta(ch.Ferramenta) {
	case "mover_card":
		return s.ferramentaMoverCard(ctx, contaID, conv, kc, ch.Argumentos)
	case "preencher_campo":
		return s.ferramentaPreencherCampo(ctx, contaID, conv, kc, ch.Argumentos)
	case "adicionar_tag":
		return s.ferramentaAdicionarTag(ctx, contaID, conv, kc, ch.Argumentos)
	case "passar_para_humano":
		if _, err := s.q().AssumirConversaV1(ctx, dbv1.AssumirConversaV1Params{ID: conv.ID, AccountID: contaID}); err != nil {
			return "não consegui escalar para um atendente: " + err.Error()
		}
		// Escalar sem dono deixa o lead na terra de ninguém: o rodízio dá um
		// nome a ele agora, se a conta pediu isso.
		s.distribuirSeConfigurado(ctx, contaID, conv, "handoff")
		return "conversa escalada para um atendente humano"
	case "agendar_followup":
		return s.ferramentaAgendarFollowup(ctx, contaID, conv, ch.Argumentos)
	case "notificar_equipe":
		return s.ferramentaNotificarEquipe(ctx, contaID, conv, ch.Argumentos)
	case "criar_nota":
		if aviso := semKommoParaEvento(kc, contaID); aviso != "" {
			return aviso
		}
		return s.ferramentaCriarNota(ctx, conv, kc, ch.Argumentos)
	case "criar_tarefa":
		if aviso := semKommoParaEvento(kc, contaID); aviso != "" {
			return aviso
		}
		return s.ferramentaCriarTarefa(ctx, conv, kc, ch.Argumentos)
	case "remover_tag":
		if aviso := semKommoParaEvento(kc, contaID); aviso != "" {
			return aviso
		}
		return s.ferramentaRemoverTag(ctx, contaID, conv, kc, ch.Argumentos)
	case "encerrar_conversa":
		return s.ferramentaEncerrarConversa(ctx, contaID, conv, ch.Argumentos)
	case "enviar_produto":
		return s.ferramentaEnviarProduto(ctx, contaID, conv, ch.Argumentos)
	case "buscar_produtos":
		return s.ferramentaBuscarProdutos(ctx, contaID, ch.Argumentos)
	case "detalhes_do_produto":
		return s.ferramentaDetalharProduto(ctx, contaID, ch.Argumentos)
	default:
		return fmt.Sprintf("ferramenta %q ainda não disponível", ch.Ferramenta)
	}
}

// ferramentaAgendarFollowup inscreve a conversa numa cadência pelo NOME — é o
// que o modelo consegue dizer. Sem nome, serve quando há uma única cadência
// ativa; na dúvida, a resposta lista as opções para a próxima volta escolher.
func (s *Servidor) ferramentaAgendarFollowup(ctx context.Context, contaID uuid.UUID, conv dbv1.Conversation, args json.RawMessage) string {
	var a struct {
		Cadencia string `json:"cadencia"`
	}
	_ = json.Unmarshal(args, &a)

	cads, err := s.q().ListarCadenciasV1(ctx, contaID)
	if err != nil || len(cads) == 0 {
		return "nenhuma cadência de follow-up configurada nesta conta"
	}

	quer := strings.ToLower(strings.TrimSpace(a.Cadencia))
	var alvo *dbv1.FollowupCadence
	var ativas []string
	for i := range cads {
		if !cads[i].Active {
			continue
		}
		ativas = append(ativas, cads[i].Name)
		if quer != "" && strings.ToLower(cads[i].Name) == quer {
			alvo = &cads[i]
		}
	}
	if alvo == nil && quer == "" && len(ativas) == 1 {
		for i := range cads {
			if cads[i].Active {
				alvo = &cads[i]
			}
		}
	}
	if alvo == nil {
		if len(ativas) == 0 {
			return "nenhuma cadência ativa nesta conta"
		}
		return "cadência não encontrada; disponíveis: " + strings.Join(ativas, ", ")
	}

	resultado, _ := s.inscreverEmCadencia(ctx, contaID, conv, *alvo)
	return resultado
}

// ferramentaNotificarEquipe registra a notificação na central do painel — o
// mesmo destino da ação de automação, agora por decisão do modelo.
func (s *Servidor) ferramentaNotificarEquipe(ctx context.Context, contaID uuid.UUID, conv dbv1.Conversation, args json.RawMessage) string {
	var a struct {
		Mensagem string `json:"mensagem"`
	}
	_ = json.Unmarshal(args, &a)
	if strings.TrimSpace(a.Mensagem) == "" {
		return "diga na chamada o que a equipe precisa saber (campo mensagem)"
	}
	if _, err := s.q().CriarNotificacaoV1(ctx, dbv1.CriarNotificacaoV1Params{
		AccountID: pgUUID(contaID), Event: "agent", Category: "agente",
		Level: "info", Title: a.Mensagem, Body: "Conversa: " + conv.Name,
	}); err != nil {
		return "não consegui registrar a notificação: " + err.Error()
	}
	return "equipe notificada no painel"
}

func (s *Servidor) ferramentaMoverCard(ctx context.Context, contaID uuid.UUID, conv dbv1.Conversation, kc account.KommoClient, args json.RawMessage) string {
	var a struct {
		StageID string `json:"stage_id"`
	}
	etapaID, err := idDeArg(args, &a, &a.StageID)
	if err != nil {
		return "argumentos de mover_card inválidos"
	}
	// Enforcement: a etapa precisa estar LIBERADA pelo operador (checa a chave, não
	// a nota — etapa liberada sem observação tem nota vazia). Barra o caso do
	// modelo alucinar um id que não foi oferecido.
	agente, err := s.q().BuscarAgenteV1(ctx, contaID)
	if err != nil {
		return "agente não configurado nesta conta"
	}
	if _, liberada := etapasPermitidasMover(agente)[etapaID]; !liberada {
		return "esta etapa não está liberada para a IA mover — o operador libera em Agente › Ferramentas › Mover card"
	}
	etapa, err := s.q().BuscarEtapaComFunilV1(ctx, dbv1.BuscarEtapaComFunilV1Params{ID: etapaID, AccountID: contaID})
	if err != nil {
		return "etapa não encontrada"
	}
	// CRM nativo: sem Kommo, ou com etapa criada só na plataforma, o movimento é
	// da CONVERSA — mesmas travas (não retrocede, não troca de funil), destino
	// local. É o mover_card do modo solo.
	if kc == nil || etapa.EtapaExt == nil {
		msg, _ := s.moverConversaLocal(ctx, contaID, conv, etapaID, false, movidoPelaIA)
		return msg
	}
	alvo, ok := s.cardAlvo(ctx, conv, kc)
	if !ok {
		return "conversa sem lead vinculado no Kommo"
	}
	// A IA avança o card DENTRO do funil em que ele está — nunca o troca de funil.
	// Arrastar um card de pós-venda para a qualificação (ou vice-versa) desfaz a
	// organização que o time montou, e foi o que se viu ao mandar pipeline_id
	// junto. Quando o funil da conversa é conhecido e difere do funil da etapa
	// liberada, o movimento é recusado aqui; quando não é conhecido, o próprio
	// Kommo recusa status de outro pipeline (NotSupportedChoice), que é a rede.
	// A trava olha a etapa REAL do card no Kommo (etapaAtualDoCard), não a
	// gravada na conversa: a local pode estar defasada, ou referir-se a OUTRO
	// card do mesmo telefone — e a ferramenta mira o card mais antigo. A IA
	// nunca troca o card de funil nem RETROCEDE: mover para trás desfaz avanço
	// que alguém (humano ou a própria IA) já conquistou; retroceder é decisão
	// de gente, pelo painel ou pelo CRM.
	if atual, ok := s.etapaAtualDoCard(ctx, contaID, kc, alvo); ok {
		if atual.ID == etapaID {
			return fmt.Sprintf("o card já está na etapa %q", etapa.EtapaNome)
		}
		if destino, err := s.q().BuscarEtapaV1(ctx, dbv1.BuscarEtapaV1Params{ID: etapaID, AccountID: contaID}); err == nil {
			if motivo := recusaMovimentoDoCard(atual, destino, false); motivo != "" {
				s.log.InfoContext(ctx, "movimento recusado pela etapa real do card",
					"conta", contaID, "conversa", conv.ID, "lead", alvo,
					"etapa_atual", atual.Name, "etapa_destino", destino.Name, "motivo", motivo)
				return motivo
			}
		}
	} else {
		// Sem conseguir ler o card no CRM, sobram as comparações pelos nomes
		// locais — melhor que nenhuma trava.
		if conv.Funnel != "" && !strings.EqualFold(strings.TrimSpace(conv.Funnel), strings.TrimSpace(etapa.FunilNome)) {
			s.log.InfoContext(ctx, "movimento recusado: etapa liberada é de outro funil",
				"conta", contaID, "conversa", conv.ID, "funil_do_card", conv.Funnel, "funil_da_etapa", etapa.FunilNome)
			return fmt.Sprintf("a etapa %q é do funil %q e este card está no funil %q — a IA só move dentro do mesmo funil",
				etapa.EtapaNome, etapa.FunilNome, conv.Funnel)
		}
		if atual, errAtual := s.q().BuscarEtapaPorNomeV1(ctx, dbv1.BuscarEtapaPorNomeV1Params{
			AccountID: contaID, Funil: conv.Funnel, Etapa: conv.Stage,
		}); errAtual == nil && etapa.EtapaSort < atual.Sort {
			s.log.InfoContext(ctx, "movimento recusado: etapa liberada é anterior à atual",
				"conta", contaID, "conversa", conv.ID, "de", conv.Stage, "para", etapa.EtapaNome)
			return fmt.Sprintf("a etapa %q é anterior à atual (%q) — a IA não retrocede card; quem decide voltar é um humano",
				etapa.EtapaNome, conv.Stage)
		}
	}
	if err := kc.MoverCard(ctx, alvo, *etapa.EtapaExt); err != nil {
		s.log.WarnContext(ctx, "IA tentou mover card na conversa e falhou",
			"conta", contaID, "conversa", conv.ID, "lead", alvo, "etapa", etapa.EtapaNome, "err", err)
		return "falha ao mover o card: " + err.Error()
	}
	// Log de nível info: é o sinal que permite acompanhar, em tempo real, se a IA
	// está de fato movendo cards (o turno não registra chamada de ferramenta).
	s.log.InfoContext(ctx, "IA moveu card na conversa",
		"conta", contaID, "conversa", conv.ID, "lead", alvo, "de", conv.Stage, "para", etapa.EtapaNome)
	s.espelharCardMovido(ctx, contaID, conv, alvo, etapa.FunilNome, etapa.EtapaNome, movidoPelaIA)
	return fmt.Sprintf("card %d movido para a etapa %q", alvo, etapa.EtapaNome)
}

func (s *Servidor) ferramentaPreencherCampo(ctx context.Context, contaID uuid.UUID, conv dbv1.Conversation, kc account.KommoClient, args json.RawMessage) string {
	var a struct {
		FieldID string `json:"field_id"`
		Value   string `json:"value"`
	}
	campoID, err := idDeArg(args, &a, &a.FieldID)
	if err != nil {
		return "argumentos de preencher_campo inválidos"
	}
	campo, err := s.q().BuscarCampoV1(ctx, dbv1.BuscarCampoV1Params{ID: campoID, AccountID: contaID})
	if err != nil {
		return "campo não encontrado"
	}
	// O destino (card do Kommo ou ficha local do CRM nativo) é decidido pelo
	// próprio campo — a IA não precisa saber onde a ficha mora. kc fica sem uso
	// aqui de propósito: gravarCampoNaFicha resolve o cliente quando precisa.
	_ = kc
	msg, _ := s.gravarCampoNaFicha(ctx, contaID, conv, campo, a.Value, "ai")
	return msg
}

func (s *Servidor) ferramentaAdicionarTag(ctx context.Context, contaID uuid.UUID, conv dbv1.Conversation, kc account.KommoClient, args json.RawMessage) string {
	if kc == nil {
		return "Kommo não configurado nesta conta"
	}
	var a struct {
		TagID string `json:"tag_id"`
	}
	tagID, err := idDeArg(args, &a, &a.TagID)
	if err != nil {
		return "argumentos de adicionar_tag inválidos"
	}
	alvo, ok := s.cardAlvo(ctx, conv, kc)
	if !ok {
		return "conversa sem lead vinculado no Kommo"
	}
	nome := s.nomeDaTag(ctx, contaID, tagID)
	if nome == "" {
		return "tag não encontrada"
	}
	if err := kc.AdicionarTag(ctx, alvo, nome); err != nil {
		return "falha ao aplicar a tag: " + err.Error()
	}
	return fmt.Sprintf("tag %q aplicada no card %d", nome, alvo)
}

// idDeArg decodifica os argumentos da ferramenta em destino e converte o campo
// de id (apontado por campo, já preenchido pelo Unmarshal) para uuid.
func idDeArg(args json.RawMessage, destino any, campo *string) (uuid.UUID, error) {
	if err := json.Unmarshal(args, destino); err != nil {
		return uuid.Nil, err
	}
	return uuid.Parse(*campo)
}

// enviarRespostaAgente grava a fala do agente na thread e a manda ao lead pelo
// canal da conversa. Falhas de envio não derrubam o turno — a mensagem fica
// registrada.
func (s *Servidor) enviarRespostaAgente(ctx context.Context, contaID uuid.UUID, conv dbv1.Conversation, texto string, espelharAudio bool, voz string, ritmo ritmoDaConta) {
	// Lead que falou por áudio ouve a resposta, quando a conta ligou o
	// espelho. Só o sucesso REAL do envio suprime o texto — toda recusa da
	// síntese cai aqui embaixo e o lead recebe a resposta de sempre.
	//
	// Nota de voz não se divide: duas notas seguidas é pior que uma.
	if espelharAudio && s.enviarRespostaEmAudio(ctx, contaID, conv, texto, voz) {
		return
	}

	partes := dividirResposta(texto, ritmo)

	// Destino e credencial são checados ANTES de gravar qualquer coisa: sem
	// eles a resposta apareceria na thread do painel e nunca chegaria ao lead,
	// que é o pior silêncio de todos — de dentro, tudo parece funcionar.
	saida, err := s.saidaDaConversa(ctx, contaID, conv, enviaIA)
	if err != nil {
		s.gravarRespostaSemEnvio(ctx, contaID, conv, texto)
		s.log.WarnContext(ctx, "resposta do agente gravada, mas a conversa não tem por onde enviá-la",
			"conta", contaID, "conversa", conv.ID, "err", err)
		return
	}
	if canalDaConversa(conv) == janela.Instagram {
		partes = partesParaOInstagram(partes)
		// A política da Meta: o robô se identifica. A frase vai como a
		// primeira bolha — e é gravada como fala da IA, como as outras.
		if aviso := s.avisoDoRobo(ctx, contaID, conv); aviso != "" {
			partes = append([]string{aviso}, partes...)
		}
	}
	// Numa integração quem diz como o texto sai são as regras do fio — a
	// pergunta do anúncio aceita UMA resposta: as bolhas viram uma mensagem.
	fioDaIntegracao, daIntegracao := saida.(*saidaIntegracao)
	if daIntegracao {
		partes = partesParaOCanal(texto, partes, fioDaIntegracao.Regras())
	}

	enviadas := 0
	for i, parte := range partes {
		// O ritmo abre uma janela que não existia: entre uma mensagem e outra,
		// um atendente pode assumir a conversa. O guarda antigo rodava só
		// ANTES do turno; continuar falando por cima de quem assumiu é o dano
		// mais visível que este recurso poderia causar.
		if i > 0 && s.conversaFoiAssumida(ctx, contaID, conv.ID) {
			s.log.InfoContext(ctx, "resposta interrompida no meio: a conversa foi assumida",
				"conta", contaID, "conversa", conv.ID, "partes_enviadas", enviadas, "de", len(partes))
			break
		}

		// "Digitando" antes da espera, e não depois: o indicador precisa
		// aparecer DURANTE o tempo em que a mensagem estaria sendo escrita.
		// Falha aqui é enfeite que não apareceu — nunca impede o envio.
		if d := delayDaParte(parte, ritmo); d > 0 {
			if err := saida.Digitando(ctx); err != nil {
				s.log.DebugContext(ctx, "não mostrei o digitando", "conversa", conv.ID, "err", err)
			}
			select {
			case <-time.After(d):
			case <-ctx.Done():
				// Turno estourou o prazo: para de escrever em vez de mandar
				// uma resposta que já não faz sentido.
				return
			}
		}

		// Cada parte é uma LINHA na thread, gravada antes do envio e carimbada
		// depois com o id do provedor.
		//
		// Gravar uma linha só para duas mensagens seria o bug caro: o eco do
		// webhook casa pelo body exato, então o eco da segunda não acharia
		// linha nenhuma, entraria como fala HUMANA e ASSUMIRIA a conversa —
		// calando a IA. É o incidente que o carimbo existe para evitar.
		msg, errGravar := s.q().InserirMensagemV1(ctx, dbv1.InserirMensagemV1Params{
			AccountID: contaID, ConversationID: conv.ID,
			Direction: "out", Author: "ai", Type: "text", Body: parte,
		})
		_ = s.q().TocarConversaV1(ctx, dbv1.TocarConversaV1Params{ID: conv.ID, AccountID: contaID})
		s.publicarEvento(ctx, contaID, eventoMensagemCriada, conv.ID)

		externo, err := saida.EnviarTexto(ctx, parte, uuid.NewString())
		if err != nil {
			s.log.WarnContext(ctx, "resposta do agente gravada, mas o envio falhou",
				"conversa", conv.ID, "parte", i+1, "de", len(partes), "err", err)
			return
		}
		enviadas++
		if errGravar == nil && externo != "" {
			id := string(externo)
			if err := s.q().DefinirIDExternoDaMensagemV1(ctx, dbv1.DefinirIDExternoDaMensagemV1Params{
				ID: msg.ID, AccountID: contaID, ExternalID: &id,
			}); err != nil {
				s.log.WarnContext(ctx, "não carimbei o id da mensagem da IA; o eco pode duplicar",
					"conversa", conv.ID, "err", err)
			}
		}
		if errGravar == nil {
			s.carimbarFio(ctx, contaID, msg.ID, saida)
		}
	}

	// O gatilho dispara UMA vez, com o texto inteiro: a automação avalia o que
	// foi dito, não em quantas bolhas coube. Disparar por parte faria uma regra
	// de mensagem_enviada rodar duas ou três vezes pelo mesmo turno.
	if enviadas > 0 {
		s.dispararMensagemEnviada(ctx, contaID, conv, texto)
	}
	// Respondida a pergunta, a próxima que espera ganha o seu turno — um turno
	// responde um fio, e o comprador que perguntou duas vezes espera as duas.
	if daIntegracao && fioDaIntegracao.respondeu {
		s.proximoFioDaIntegracao(ctx, contaID, conv)
	}
}

// gravarRespostaSemEnvio guarda na thread o que a IA decidiu dizer quando não
// há como enviar. Falha de envio não pode apagar do histórico a decisão do
// modelo — o operador precisa ver o que teria sido dito.
func (s *Servidor) gravarRespostaSemEnvio(ctx context.Context, contaID uuid.UUID, conv dbv1.Conversation, texto string) {
	if _, err := s.q().InserirMensagemV1(ctx, dbv1.InserirMensagemV1Params{
		AccountID: contaID, ConversationID: conv.ID,
		Direction: "out", Author: "ai", Type: "text", Body: texto,
	}); err != nil {
		s.log.WarnContext(ctx, "não gravei a resposta que não pôde ser enviada", "conversa", conv.ID, "err", err)
	}
	_ = s.q().TocarConversaV1(ctx, dbv1.TocarConversaV1Params{ID: conv.ID, AccountID: contaID})
	s.publicarEvento(ctx, contaID, eventoMensagemCriada, conv.ID)
}

// conversaFoiAssumida relê o estado no meio do envio. Falha de leitura devolve
// false: interromper a resposta por causa de um soluço do banco deixaria o
// lead com meia frase.
func (s *Servidor) conversaFoiAssumida(ctx context.Context, contaID, convID uuid.UUID) bool {
	c, err := s.q().BuscarConversaV1(ctx, dbv1.BuscarConversaV1Params{ID: convID, AccountID: contaID})
	if err != nil {
		return false
	}
	return c.Human || c.Paused
}

// percentualDeCache é quanto da entrada veio do cache. É o número que diz se a
// mudança de ordem do prompt valeu: abaixo de ~50% em conversa movimentada,
// alguma coisa variável voltou para o prefixo.
func percentualDeCache(u agent.Uso) int {
	if u.TokensEntrada == 0 {
		return 0
	}
	return u.TokensCache * 100 / u.TokensEntrada
}
