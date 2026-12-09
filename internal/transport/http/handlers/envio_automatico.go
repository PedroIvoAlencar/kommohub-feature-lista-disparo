package handlers

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
	"github.com/agenciabs7/kommohub/internal/domain/conversation"
	"github.com/agenciabs7/kommohub/internal/domain/janela"
	"github.com/agenciabs7/kommohub/internal/domain/ritmo"
)

// A fila dos envios automáticos.
//
// Cadência e automação não mandam mais na hora: enfileiram, e um despachante
// por processo da API tira um envio de cada vez por número, no ritmo do número
// (internal/domain/ritmo) — intervalo sorteado, tetos por hora e por dia, e
// janela de horário para quem não está conversando. Antes, uma rotina que
// achava 40 passos vencidos mandava 40 mensagens pelo mesmo número em
// segundos, que é o padrão que o WhatsApp restringe primeiro.
//
// Ficam FORA da fila, de propósito: a IA respondendo quem acabou de escrever
// (atrasar a resposta prejudica o lead), o envio manual da equipe e o aviso
// interno para a equipe.

const (
	// numeroPrincipal é a chave do número das credenciais da conta quando ele
	// não está também na lista de números (ver filaDoNumeroDaConta).
	numeroPrincipal = "principal"
	// prefixoFilaInstagram é a fila de uma conta do Instagram ("ig:<id>").
	prefixoFilaInstagram = "ig:"
	// prefixoFilaIntegracao é a fila de uma conta conectada de integração
	// ("int:<id>"): o ritmo é o da conta na plataforma, não o de um número.
	prefixoFilaIntegracao = "int:"
	// janelaDeConversa: quem escreveu há menos que isto está conversando — a
	// mensagem automática para ele é resposta, não puxada de conversa.
	janelaDeConversa = 24 * time.Hour
	// leaseDoEnvio segura o item em 'enviando'. Passou disto sem conclusão, o
	// processo caiu no meio: o item vira 'incerto' e não é reenviado.
	leaseDoEnvio = 2 * time.Minute
	// falhasParaPausar e pausaPorFalhas: um número que falha em sequência
	// está desconectado ou recusado — insistir só piora.
	falhasParaPausar = 3
	pausaPorFalhas   = 30 * time.Minute
	// Número desconectado ou limite do provedor não esperam três falhas: a
	// próxima tentativa daria no mesmo.
	pausaPorDesconexao = 15 * time.Minute
	pausaPorLimite     = 30 * time.Minute
	// cicloDoDespachante é de quanto em quanto o despachante olha a fila.
	// Menor que o menor intervalo permitido: quem decide o ritmo é o número,
	// não o relógio do laço.
	cicloDoDespachante = 5 * time.Second
)

// Recusas do consentimento. Quem chama decide o que fazer: a cadência encerra
// a inscrição com o motivo, a automação registra o motivo na execução.
var (
	// ErrSemAutorizacao: mensagem proativa para quem nunca escreveu e não foi
	// marcado como autorizado (planilha ou cadastro).
	ErrSemAutorizacao = errors.New("o lead não autorizou receber mensagens: ele nunca escreveu para a conta e o cadastro não marca autorização")
	// ErrPediuParaParar: o lead mandou a palavra de parar e não escreveu depois.
	ErrPediuParaParar = errors.New("o lead pediu para parar de receber mensagens")
)

// consentimentoPermite aplica a regra do consentimento a um envio. Quem pediu
// para parar não recebe nada automático; mensagem proativa (prioridade 1) só
// vai para quem autorizou. Responder quem escreveu nas últimas 24h é conversa
// — ele autorizou ao escrever.
func consentimentoPermite(consentimento string, prioridade int16) error {
	switch {
	case consentimento == "opted_out":
		return ErrPediuParaParar
	case prioridade == 1 && consentimento != "authorized":
		return ErrSemAutorizacao
	}
	return nil
}

// EnvioAutomatico é o que cadência e automação pedem para enviar.
type EnvioAutomatico struct {
	Conversa   dbv1.Conversation
	Origem     string // "cadencia" | "automacao"
	Referencia string // cadência ou regra de onde veio
	// Chave torna o pedido idempotente: a rotina que roda de novo com a mesma
	// chave não duplica o envio.
	Chave string
	Texto string
}

// enfileirarEnvio põe o envio na fila do número da conversa. Devolve a
// previsão de saída (zero quando já estava na fila por esta chave).
func (s *Servidor) enfileirarEnvio(ctx context.Context, contaID uuid.UUID, e EnvioAutomatico, agora time.Time) (time.Time, error) {
	q := s.q()
	prioridade := int16(1)
	var ultimaFala time.Time
	if ultima, err := q.UltimaFalaDoLeadV1(ctx, dbv1.UltimaFalaDoLeadV1Params{
		ConversationID: e.Conversa.ID, AccountID: contaID,
	}); err == nil && ultima.Valid {
		ultimaFala = ultima.Time
		if agora.Sub(ultima.Time) < janelaDeConversa {
			prioridade = 0
		}
	}
	// No Instagram, mensagem automática só dentro das 24 horas da última fala
	// do lead — a regra da Meta. Recusar aqui, e não só no envio, é o que deixa
	// a cadência encerrar a inscrição com o motivo em vez de enfileirar o que
	// nunca vai sair.
	if canalDaConversa(e.Conversa) == janela.Instagram {
		if r := janela.Pode(janela.Instagram, ultimaFala, false, agora); !r.Pode {
			return time.Time{}, erroForaDaJanela{motivo: r.Motivo}
		}
	}
	// Numa integração, só o fio que aceita automação recebe — a pergunta do
	// anúncio não aceita. Pelo mesmo motivo de cima: recusar aqui, não na vez.
	if ehIntegracao(e.Conversa) {
		if _, err := s.fioDaResposta(ctx, contaID, e.Conversa, enviaAutomatico, nil); err != nil {
			return time.Time{}, err
		}
	}
	consentimento, err := q.ConsentimentoDaConversaV1(ctx, dbv1.ConsentimentoDaConversaV1Params{ID: e.Conversa.ID, AccountID: contaID})
	if err != nil {
		return time.Time{}, fmt.Errorf("lendo o consentimento: %w", err)
	}
	if err := consentimentoPermite(consentimento, prioridade); err != nil {
		return time.Time{}, err
	}
	numero := s.numeroDaConversa(ctx, contaID, e.Conversa)
	item, err := q.EnfileirarEnvioV1(ctx, dbv1.EnfileirarEnvioV1Params{
		AccountID: contaID, Numero: numero, ConversationID: e.Conversa.ID,
		Origem: e.Origem, Referencia: e.Referencia, Chave: e.Chave, Texto: e.Texto,
		Prioridade: prioridade, Agora: pgTimestamptz(agora),
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return time.Time{}, nil // já estava na fila
	}
	if err != nil {
		return time.Time{}, fmt.Errorf("enfileirando o envio: %w", err)
	}
	return s.previsaoDoEnvio(ctx, item, agora), nil
}

// numeroDaConversa é por onde a conversa fala: o número vinculado a ela ou o
// da conta — a mesma regra de credenciaisDaConversa. A chave é a do aparelho:
// a conversa sem vínculo que sai pelo número da conta cai na mesma fila da
// conversa vinculada a ele.
func (s *Servidor) numeroDaConversa(ctx context.Context, contaID uuid.UUID, conv dbv1.Conversation) string {
	// A conversa do Instagram anda na fila da conta do Instagram dela.
	if canalDaConversa(conv) == janela.Instagram && conv.InstagramContaID.Valid {
		return prefixoFilaInstagram + uuid.UUID(conv.InstagramContaID.Bytes).String()
	}
	if ehIntegracao(conv) && conv.IntegracaoContaID.Valid {
		return prefixoFilaIntegracao + uuid.UUID(conv.IntegracaoContaID.Bytes).String()
	}
	conversaID := conv.ID
	inst, err := s.q().InstanciaDaConversaV1(ctx, dbv1.InstanciaDaConversaV1Params{ConversationID: conversaID, AccountID: contaID})
	if err == nil && inst.TokenRef != "" {
		return inst.ID.String()
	}
	chave, _ := s.filaDoNumeroDaConta(ctx, contaID)
	return chave
}

// previsaoDoEnvio estima quando o item sai: quando o número fica livre, mais
// um intervalo médio por item que está na frente. É estimativa — a tela diz
// "por volta de".
func (s *Servidor) previsaoDoEnvio(ctx context.Context, item dbv1.EnviosAutomatico, agora time.Time) time.Time {
	q := s.q()
	linha, err := q.GarantirRitmoDoNumeroV1(ctx, dbv1.GarantirRitmoDoNumeroV1Params{AccountID: item.AccountID, Numero: item.Numero})
	if err != nil {
		return agora
	}
	cfg := configDoRitmo(linha, s.fusoDoPainel(ctx, item.AccountID))
	estado := s.estadoDoNumero(ctx, linha, agora)
	quando, _ := ritmo.Liberado(agora, estado, cfg, item.Prioridade == 1)
	antes, _ := q.PosicaoNaFilaV1(ctx, dbv1.PosicaoNaFilaV1Params{
		AccountID: item.AccountID, Numero: item.Numero, Prioridade: item.Prioridade,
		CriadoEm: item.CriadoEm.Time, ID: item.ID,
	})
	medio := (cfg.IntervaloMin + cfg.IntervaloMax) / 2
	return quando.Add(time.Duration(antes) * medio)
}

// configDoRitmo traduz a linha do banco no ritmo do domínio.
func configDoRitmo(l dbv1.RitmoDosNumero, fuso *time.Location) ritmo.Config {
	c := ritmo.Config{
		IntervaloMin: time.Duration(l.IntervaloMinS) * time.Second,
		IntervaloMax: time.Duration(l.IntervaloMaxS) * time.Second,
		TetoPorHora:  int(l.TetoHora),
		TetoPorDia:   int(l.TetoDia),
		JanelaInicio: int(l.JanelaInicioMin),
		JanelaFim:    int(l.JanelaFimMin),
		Fuso:         fuso,
	}
	for _, d := range l.Dias {
		if d >= 0 && d < 7 {
			c.Dias[d] = true
		}
	}
	return c
}

func (s *Servidor) estadoDoNumero(ctx context.Context, l dbv1.RitmoDosNumero, agora time.Time) ritmo.Estado {
	e := ritmo.Estado{}
	if l.ProximoEnvioEm.Valid {
		e.ProximoEnvio = l.ProximoEnvioEm.Time
	}
	if l.PausadoAte.Valid {
		e.PausadoAte = l.PausadoAte.Time
	}
	e.Envios, _ = s.q().EnviosDasUltimas24hV1(ctx, dbv1.EnviosDasUltimas24hV1Params{
		AccountID: l.AccountID, Numero: l.Numero,
		Desde: pgTimestamptz(agora.Add(-24 * time.Hour)), Agora: pgTimestamptz(agora),
	})
	return e
}

// ---------------------------------------------------------------- despachante

// RodarDespachante roda até o contexto acabar. Um por processo da API; mais de
// um processo ao mesmo tempo (deploy sobreposto) é seguro — a vez de cada
// número é reivindicada no banco.
func (s *Servidor) RodarDespachante(ctx context.Context) {
	t := time.NewTicker(cicloDoDespachante)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.despacharUmaVez(ctx, time.Now())
		}
	}
}

// despacharUmaVez dá uma volta na fila: marca como incerto o que ficou preso
// e envia no máximo um item por número cuja vez chegou.
func (s *Servidor) despacharUmaVez(ctx context.Context, agora time.Time) {
	q := s.q()
	if presos, err := q.EnviosIncertosV1(ctx, pgTimestamptz(agora)); err == nil {
		for _, p := range presos {
			s.log.WarnContext(ctx, "envio automático interrompido; marcado incerto e não reenviado",
				"conta", p.AccountID, "conversa", p.ConversationID)
		}
	}
	numeros, err := q.NumerosComFilaV1(ctx)
	if err != nil {
		s.log.WarnContext(ctx, "despachante não conseguiu ler a fila", "err", err)
		return
	}
	for _, n := range numeros {
		s.despacharDoNumero(ctx, n.AccountID, n.Numero, agora)
	}
}

// despacharDoNumero envia o próximo item do número, se a vez dele chegou.
func (s *Servidor) despacharDoNumero(ctx context.Context, contaID uuid.UUID, numero string, agora time.Time) bool {
	q := s.q()
	linha, err := q.GarantirRitmoDoNumeroV1(ctx, dbv1.GarantirRitmoDoNumeroV1Params{AccountID: contaID, Numero: numero})
	if err != nil {
		return false
	}
	if numero != numeroPrincipal {
		// Número vinculado que o painel já sabe desconectado não tenta: a fila
		// espera a reconexão em vez de acumular falhas.
		if id, err := uuid.Parse(numero); err == nil {
			if st, err := q.StatusDoNumeroV1(ctx, dbv1.StatusDoNumeroV1Params{ID: id, AccountID: contaID}); err == nil && st == "disconnected" {
				return false
			}
		}
	}
	proximo, err := q.ProximoDaFilaV1(ctx, dbv1.ProximoDaFilaV1Params{AccountID: contaID, Numero: numero})
	if err != nil {
		return false
	}
	cfg := configDoRitmo(linha, s.fusoDoPainel(ctx, contaID))
	if quando, _ := ritmo.Liberado(agora, s.estadoDoNumero(ctx, linha, agora), cfg, proximo.Prioridade == 1); quando.After(agora) {
		return false
	}

	// A vez do número: um UPDATE atômico. Quem não conseguiu, outro processo
	// pegou — segue para o próximo número.
	intervalo := ritmo.Intervalo(cfg, s.sorteioDoRitmo())
	if _, err := q.ReivindicarVezDoNumeroV1(ctx, dbv1.ReivindicarVezDoNumeroV1Params{
		Proximo: pgTimestamptz(agora.Add(intervalo)), Agora: pgTimestamptz(agora),
		AccountID: contaID, Numero: numero,
	}); err != nil {
		return false
	}
	item, err := q.ReivindicarEnvioV1(ctx, dbv1.ReivindicarEnvioV1Params{
		LeaseAte: pgTimestamptz(agora.Add(leaseDoEnvio)), AccountID: contaID, Numero: numero,
	})
	if err != nil {
		s.devolverVez(ctx, contaID, numero, agora)
		return false
	}
	return s.enviarItem(ctx, item, agora)
}

func (s *Servidor) devolverVez(ctx context.Context, contaID uuid.UUID, numero string, agora time.Time) {
	_ = s.q().DevolverVezDoNumeroV1(ctx, dbv1.DevolverVezDoNumeroV1Params{Agora: pgTimestamptz(agora), AccountID: contaID, Numero: numero})
}

// enviarItem confere de novo o que pode ter mudado desde o enfileiramento e
// envia. A conferência é no instante do envio porque a fila pode ter horas:
// o atendente assumiu, o lead pediu para parar, a conversa sumiu.
func (s *Servidor) enviarItem(ctx context.Context, item dbv1.EnviosAutomatico, agora time.Time) bool {
	q := s.q()
	cancelar := func(motivo string) bool {
		_ = q.ConcluirEnvioV1(ctx, dbv1.ConcluirEnvioV1Params{
			Status: "cancelado", Motivo: motivo, ID: item.ID, AccountID: item.AccountID,
		})
		s.devolverVez(ctx, item.AccountID, item.Numero, agora)
		return false
	}
	conv, err := q.BuscarConversaV1(ctx, dbv1.BuscarConversaV1Params{ID: item.ConversationID, AccountID: item.AccountID})
	if err != nil || semDestino(conv) != nil {
		return cancelar("A conversa não existe mais ou ficou sem telefone.")
	}
	if item.Prioridade == 1 && (conv.Human || conv.Paused) {
		return cancelar("Um atendente assumiu a conversa (ou ela foi pausada) antes da vez desta mensagem.")
	}
	// O consentimento pode ter mudado enquanto a mensagem esperava a vez.
	if c, err := q.ConsentimentoDaConversaV1(ctx, dbv1.ConsentimentoDaConversaV1Params{ID: conv.ID, AccountID: item.AccountID}); err == nil {
		if err := consentimentoPermite(c, item.Prioridade); err != nil {
			return cancelar(primeiraMaiuscula(err.Error()) + ".")
		}
	}
	saida, err := s.saidaDaConversa(ctx, item.AccountID, conv, enviaAutomatico)
	switch {
	case errors.Is(err, errSemWhatsApp):
		return cancelar("WhatsApp indisponível neste processo.")
	case recusaDoCanal(err):
		// Não é falha do número: não conta para a pausa.
		return cancelar(primeiraMaiuscula(strings.TrimSuffix(err.Error(), ".")) + ".")
	case err != nil:
		return s.falhaDoEnvio(ctx, item, agora, "O WhatsApp desta conta não está configurado.", nil)
	}
	externo, err := saida.EnviarTexto(ctx, item.Texto, item.Chave)
	if err != nil {
		return s.falhaDoEnvio(ctx, item, agora, "O envio falhou: "+err.Error(), err)
	}

	// Na thread como fala do nosso lado (autor "ai"), com o id do provedor:
	// é ele que casa com o eco do webhook — sem ele o eco entraria como fala
	// humana e assumiria a conversa.
	id := "auto:" + item.ID.String()
	if externo != "" {
		id = string(externo)
	}
	if _, err := q.InserirMensagemEntradaV1(ctx, dbv1.InserirMensagemEntradaV1Params{
		AccountID: item.AccountID, ConversationID: conv.ID,
		Direction: "out", Author: "ai", Type: "text", Body: item.Texto, ExternalID: &id,
	}); err != nil {
		s.log.WarnContext(ctx, "envio automático saiu mas não foi gravado na thread", "conversa", conv.ID, "err", err)
	}
	_ = q.TocarConversaV1(ctx, dbv1.TocarConversaV1Params{ID: conv.ID, AccountID: item.AccountID})
	if err := q.ConcluirEnvioV1(ctx, dbv1.ConcluirEnvioV1Params{
		Status: "enviado", MensagemExterna: string(externo), EnviadoEm: pgTimestamptz(agora),
		ID: item.ID, AccountID: item.AccountID,
	}); err != nil {
		s.log.WarnContext(ctx, "envio automático saiu mas a fila não registrou", "item", item.ID, "err", err)
	}
	_, _ = q.RegistrarResultadoDoNumeroV1(ctx, dbv1.RegistrarResultadoDoNumeroV1Params{
		Sucesso: true, FalhasParaPausar: falhasParaPausar, Agora: pgTimestamptz(agora),
		AccountID: item.AccountID, Numero: item.Numero,
	})
	if item.Origem == "cadencia" {
		if cad, err := uuid.Parse(item.Referencia); err == nil {
			_ = q.IncrementarEnviadosCadenciaV1(ctx, dbv1.IncrementarEnviadosCadenciaV1Params{ID: cad, AccountID: item.AccountID})
		}
	}
	s.publicarEvento(ctx, item.AccountID, eventoMensagemCriada, conv.ID)
	return true
}

// falhaDoEnvio registra a falha sem reenviar em laço; na terceira seguida o
// número pausa, e a equipe fica sabendo.
func (s *Servidor) falhaDoEnvio(ctx context.Context, item dbv1.EnviosAutomatico, agora time.Time, motivo string, causa error) bool {
	q := s.q()
	_ = q.ConcluirEnvioV1(ctx, dbv1.ConcluirEnvioV1Params{
		Status: "falhou", Motivo: motivo, ID: item.ID, AccountID: item.AccountID,
	})
	// Quantas falhas pausam, por quanto tempo e o que dizer à equipe.
	limite, pausa := int32(falhasParaPausar), pausaPorFalhas
	titulo := "Envios automáticos pausados por 30 minutos"
	texto := "O WhatsApp recusou 3 envios seguidos. Confira se o número está conectado em Configurações › WhatsApp. Último erro: " + motivo
	motivoDaPausa := fmt.Sprintf("%d falhas seguidas no envio", falhasParaPausar)
	switch {
	case errors.Is(causa, conversation.ErrCanalDesconectado):
		limite, pausa = 1, pausaPorDesconexao
		titulo = "Envios automáticos pausados: WhatsApp desconectado"
		texto = "O número recusou o envio por estar desconectado. Reconecte em Configurações › WhatsApp; a fila tenta de novo em 15 minutos."
		motivoDaPausa = "o WhatsApp do número está desconectado"
	case errors.Is(causa, conversation.ErrLimiteDeEnvio):
		limite, pausa = 1, pausaPorLimite
		titulo = "Envios automáticos pausados: limite do WhatsApp"
		texto = "O servidor de WhatsApp avisou que o número atingiu o limite de envio. A fila espera 30 minutos antes de tentar de novo."
		motivoDaPausa = "o servidor de WhatsApp avisou limite de envio"
	}
	r, err := q.RegistrarResultadoDoNumeroV1(ctx, dbv1.RegistrarResultadoDoNumeroV1Params{
		Sucesso: false, FalhasParaPausar: limite, PausarAte: agora.Add(pausa),
		MotivoDaPausa: motivoDaPausa,
		Agora:         pgTimestamptz(agora), AccountID: item.AccountID, Numero: item.Numero,
	})
	// Avisa quando a pausa ACABOU de ser aplicada — não por contagem: um
	// número que já tinha uma falha e cai por desconexão também pausa agora.
	if err == nil && r.PausadoAte.Valid && absDuracao(r.PausadoAte.Time.Sub(agora.Add(pausa))) < time.Second {
		s.log.WarnContext(ctx, "número pausado nos envios automáticos",
			"conta", item.AccountID, "numero", item.Numero, "motivo", motivoDaPausa)
		if _, err := q.CriarNotificacaoV1(ctx, dbv1.CriarNotificacaoV1Params{
			AccountID: pgUUID(item.AccountID), Event: "whatsapp", Category: "envios",
			Level: "warning", Title: titulo, Body: texto,
		}); err != nil {
			s.log.WarnContext(ctx, "não consegui avisar a equipe da pausa", "err", err)
		}
	}
	return false
}

// sorteioDoRitmo é o sorteio do espaço entre envios. Os testes trocam por um fixo.
func (s *Servidor) sorteioDoRitmo() ritmo.Sorteio {
	if s.sortearRitmo != nil {
		return s.sortearRitmo
	}
	return rand.Int64N
}

func absDuracao(d time.Duration) time.Duration {
	if d < 0 {
		return -d
	}
	return d
}

// LimparEnviosAntigos é o passo de faxina do tick: tira da fila o que terminou
// há mais de 30 dias. Cross-tenant de propósito.
func (s *Servidor) LimparEnviosAntigos(ctx context.Context) (int64, error) {
	return s.q().LimparEnviosAntigosV1(ctx, pgTimestamptz(time.Now().Add(-30*24*time.Hour)))
}
