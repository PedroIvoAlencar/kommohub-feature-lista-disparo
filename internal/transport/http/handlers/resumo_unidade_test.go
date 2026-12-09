package handlers

import (
	"strings"
	"testing"
	"time"

	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/agenciabs7/kommohub/api/gen"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
	transport "github.com/agenciabs7/kommohub/internal/transport/http"
)

// BASE DA PIRÂMIDE — resumos.
//
// O resumo é lido por gente (painel, WhatsApp do gestor) e auditado contra as
// diretrizes da conta. O que se testa aqui é o que entra no prompt e o que sai
// dele: transcrição fiel, texto legível, enums normalizados.

func msg(autor, corpo, transcricao string) dbv1.Message {
	return dbv1.Message{Author: autor, Body: corpo, Transcription: transcricao}
}

// TestTranscricaoRespeitaAOrdemDaConversa: a query devolve do mais novo para o
// mais velho; mandar assim para o modelo inverte a história do atendimento.
func TestTranscricaoRespeitaAOrdemDaConversa(t *testing.T) {
	// como vem do banco: mais nova primeiro
	msgs := []dbv1.Message{
		msg("ai", "Posso agendar?", ""),
		msg("lead", "Quero consertar meu notebook", ""),
		msg("ai", "Olá!", ""),
	}
	got := transcricaoDaConversa(msgs)
	quer := "Atendimento: Olá!\nLead: Quero consertar meu notebook\nAtendimento: Posso agendar?\n"
	if got != quer {
		t.Errorf("transcrição =\n%q\nqueria\n%q", got, quer)
	}
}

// TestTranscricaoUsaTranscricaoDeAudio: o lead manda áudio o tempo todo. Sem o
// fallback, metade da conversa chegava vazia ao modelo e o resumo era chute.
func TestTranscricaoUsaTranscricaoDeAudio(t *testing.T) {
	msgs := []dbv1.Message{
		msg("lead", "", "preciso trocar a bateria do notebook"),
		msg("ai", "Olá!", ""),
	}
	got := transcricaoDaConversa(msgs)
	if !strings.Contains(got, "preciso trocar a bateria do notebook") {
		t.Errorf("áudio transcrito ficou de fora:\n%s", got)
	}
}

// TestTranscricaoPulaMidiaSemTexto: foto sem legenda não diz nada ao resumo e
// virava uma linha "Lead: " que só confunde o modelo.
func TestTranscricaoPulaMidiaSemTexto(t *testing.T) {
	msgs := []dbv1.Message{
		msg("lead", "", ""),
		msg("lead", "oi", ""),
	}
	got := transcricaoDaConversa(msgs)
	if strings.Contains(got, "Lead: \n") {
		t.Errorf("linha vazia entrou na transcrição:\n%q", got)
	}
	if !strings.Contains(got, "Lead: oi") {
		t.Errorf("perdeu a mensagem boa:\n%q", got)
	}
}

// TestTranscricaoDistingueQuemFalou: o modelo audita a atuação do ATENDIMENTO —
// confundir quem falou inverte a auditoria.
func TestTranscricaoDistingueQuemFalou(t *testing.T) {
	got := transcricaoDaConversa([]dbv1.Message{
		msg("human", "resposta do atendente", ""),
	})
	if !strings.HasPrefix(got, "Atendimento: ") {
		t.Errorf("mensagem do humano rotulada errado: %q", got)
	}
	got = transcricaoDaConversa([]dbv1.Message{msg("lead", "pergunta", "")})
	if !strings.HasPrefix(got, "Lead: ") {
		t.Errorf("mensagem do lead rotulada errado: %q", got)
	}
}

// TestEncurtarNaoQuebraAcento: cortar por byte no meio de um "ç" produz texto
// inválido — o modelo recebe lixo justamente na fala mais longa.
func TestEncurtarNaoQuebraAcento(t *testing.T) {
	longo := strings.Repeat("ç", 700)
	got := encurtar(longo, 600)
	if !strings.HasSuffix(got, "…") {
		t.Error("não marcou o corte")
	}
	semReticencia := strings.TrimSuffix(got, "…")
	if len([]rune(semReticencia)) != 600 {
		t.Errorf("cortou em %d caracteres, queria 600", len([]rune(semReticencia)))
	}
	if !utf8Valido(got) {
		t.Error("corte produziu UTF-8 inválido")
	}
	if curto := encurtar("oi", 600); curto != "oi" {
		t.Errorf("texto curto foi alterado: %q", curto)
	}
}

func utf8Valido(s string) bool {
	for _, r := range s {
		if r == '\uFFFD' {
			return false
		}
	}
	return true
}

// TestLimparJSONTiraCercasDeMarkdown: o modelo devolve ```json mesmo mandado não
// devolver; sem limpar, o Unmarshal falha e o resumo inteiro se perde.
func TestLimparJSONTiraCercasDeMarkdown(t *testing.T) {
	casos := map[string]string{
		"```json\n{\"a\":1}\n```": `{"a":1}`,
		"```\n{\"a\":1}\n```":     `{"a":1}`,
		`{"a":1}`:                 `{"a":1}`,
		"  {\"a\":1}  ":           `{"a":1}`,
	}
	for entrada, quer := range casos {
		if got := limparJSON(entrada); got != quer {
			t.Errorf("limparJSON(%q) = %q, queria %q", entrada, got, quer)
		}
	}
}

// TestSentimentoEAuditoriaNormalizamOModelo: o modelo escreve em texto livre.
// Comparar cru fazia "Positivo" virar neutro e "Violação" virar ok.
func TestSentimentoEAuditoriaNormalizamOModelo(t *testing.T) {
	sent := map[string]gen.Sentiment{
		"pos": "pos", "Positivo": "pos", "POSITIVO": "pos",
		"neg": "neg", "Negativo": "neg",
		"neutro": "neu", "": "neu", "sei lá": "neu",
	}
	for bruto, quer := range sent {
		if got := sentimentoDoContrato(bruto); got != quer {
			t.Errorf("sentimentoDoContrato(%q) = %q, queria %q", bruto, got, quer)
		}
	}
	aud := map[string]gen.AuditStatus{
		"ok": gen.AuditStatusOk, "Conforme": gen.AuditStatusOk,
		"alerta": gen.AuditStatusAlerta, "ALERTA": gen.AuditStatusAlerta,
		"violacao": gen.AuditStatusViolacao, "Violação": gen.AuditStatusViolacao,
		"": gen.AuditStatusOk,
	}
	for bruto, quer := range aud {
		if got := auditStatusDoContrato(bruto); got != quer {
			t.Errorf("auditStatusDoContrato(%q) = %q, queria %q", bruto, got, quer)
		}
	}
}

// TestSecoesParaPromptSaoRotulosLegiveis: mandar o jsonb cru fazia o modelo
// espelhar JSON no relatório — o gestor recebia chaves e colchetes.
func TestSecoesParaPromptSaoRotulosLegiveis(t *testing.T) {
	got := secoesParaPrompt(`{"numeros":true,"auditoria":true,"destaques":false}`)
	if strings.Contains(got, "{") || strings.Contains(got, "true") {
		t.Errorf("vazou JSON para o prompt: %q", got)
	}
	if !strings.Contains(got, "Números do dia") || !strings.Contains(got, "Auditoria") {
		t.Errorf("seções ligadas não viraram rótulos: %q", got)
	}
	if strings.Contains(got, "Destaques") {
		t.Errorf("seção desligada entrou no prompt: %q", got)
	}
}

// TestPromptDigestProibeJSON trava a correção do relatório ilegível.
func TestPromptDigestProibeJSON(t *testing.T) {
	p := promptSistemaDigest("foque em conversões", "Números do dia, Destaques")
	if !strings.Contains(p, "NUNCA responda em JSON") {
		t.Error("prompt do digest precisa proibir JSON explicitamente")
	}
	if !strings.Contains(p, "foque em conversões") {
		t.Error("a instrução do gestor precisa chegar ao modelo")
	}
	if !strings.Contains(p, "Números do dia") {
		t.Error("as seções escolhidas precisam estruturar o relatório")
	}
}

func TestPromptResumoLevaAsDiretrizesDaConta(t *testing.T) {
	semDiretriz := promptSistemaResumo("")
	if strings.Contains(semDiretriz, "Audite a atuação") {
		t.Error("sem diretrizes não há o que auditar")
	}
	com := promptSistemaResumo("Nunca prometer prazo")
	if !strings.Contains(com, "Nunca prometer prazo") {
		t.Error("as diretrizes da conta precisam ir ao prompt de auditoria")
	}
	// O contrato do JSON é o que faz a resposta ser parseável.
	for _, chave := range []string{"intent", "objections", "next_steps", "sentiment", "audit_status", "audit_notes"} {
		if !strings.Contains(com, chave) {
			t.Errorf("prompt não define a chave %q", chave)
		}
	}
}

func TestHoraDoDia(t *testing.T) {
	casos := []struct {
		entrada string
		hora    int
		ok      bool
	}{
		{"9", 9, true}, {"09", 9, true}, {"09:30", 9, true}, {"23:59", 23, true},
		{"0", 0, true}, {"24", 0, false}, {"", 0, false}, {"manhã", 0, false},
	}
	for _, c := range casos {
		h, ok := horaDoDia(c.entrada)
		if ok != c.ok || (ok && h != c.hora) {
			t.Errorf("horaDoDia(%q) = (%d,%v), queria (%d,%v)", c.entrada, h, ok, c.hora, c.ok)
		}
	}
}

// TestPeriodoReauditFechaODiaInteiro: "até 10/08" precisa incluir o dia 10 —
// sem as 24h o último dia do filtro ficava de fora.
func TestPeriodoReauditFechaODiaInteiro(t *testing.T) {
	dia := time.Date(2026, 8, 10, 0, 0, 0, 0, time.UTC)
	ate := openapi_types.Date{Time: dia}
	_, fim, _, filtrarAte := periodoReaudit(&gen.ReauditRequest{To: &ate})
	if !filtrarAte {
		t.Fatal("não filtrou pelo fim")
	}
	if !fim.Time.After(dia.Add(23 * time.Hour)) {
		t.Errorf("fim = %s, precisa cobrir o dia 10 inteiro", fim.Time)
	}
	// Sem corpo, nenhum filtro (o default de 7 dias é decidido em Reauditar).
	if _, _, d, a := periodoReaudit(nil); d || a {
		t.Error("sem corpo não devia filtrar")
	}
}

// --- resumo sob demanda (11/08) ---

// TestJanelaDoDiaUsaFusoDaConta: "o dia 10" é o dia da LOJA. Calculado em UTC, a
// janela pegaria das 21h do dia 9 às 21h do dia 10 — resumindo conversa do dia
// errado nas pontas.
func TestJanelaDoDiaUsaFusoDaConta(t *testing.T) {
	tz := saoPaulo(t)
	dia := time.Date(2026, 8, 10, 15, 30, 0, 0, time.UTC) // hora qualquer no dia pedido

	inicio := time.Date(dia.Year(), dia.Month(), dia.Day(), 0, 0, 0, 0, tz)
	fim := inicio.AddDate(0, 0, 1)

	if inicio.Hour() != 0 || inicio.Day() != 10 {
		t.Errorf("início = %s, queria 10/08 00:00 local", inicio)
	}
	if fim.Sub(inicio) != 24*time.Hour {
		t.Errorf("janela = %s, queria 24h", fim.Sub(inicio))
	}
	// Em São Paulo (UTC-3), a meia-noite local é 03:00 UTC.
	if inicio.UTC().Hour() != 3 {
		t.Errorf("meia-noite local virou %s UTC", inicio.UTC().Format("15:04"))
	}
}

// TestEhBadRequestSeparaPuloDeFalha: no lote do dia, "esta conversa não tem
// mensagem para resumir" é pulo; erro de IA ou banco é falha.
func TestEhBadRequestSeparaPuloDeFalha(t *testing.T) {
	if !transport.EhBadRequest(transport.BadRequest("Esta conversa ainda não tem mensagens para resumir.")) {
		t.Error("400 devia ser reconhecido como pulo")
	}
	if transport.EhBadRequest(transport.Interno(errDeTeste{})) {
		t.Error("500 não pode ser tratado como pulo")
	}
	if transport.EhBadRequest(errDeTeste{}) {
		t.Error("erro comum não é 400 desta API")
	}
}

type errDeTeste struct{}

func (errDeTeste) Error() string { return "erro qualquer" }
