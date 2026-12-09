package handlers

import (
	"context"
	"encoding/json"
	"io"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/agenciabs7/kommohub/api/gen"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
	"github.com/agenciabs7/kommohub/internal/domain/account"
)

// TOPO DA PIRÂMIDE — resumos.
//
// A conversa entra, o modelo responde, e o que se confere é a LINHA que vai para
// summaries — que é o que o painel mostra e a reauditoria relê.

// resumoDaResposta refaz o que pedirJSON faz: limpa as cercas de markdown e
// decodifica. É o contrato entre o modelo e a linha do banco.
func resumoDaResposta(t *testing.T, texto string) resumoIA {
	t.Helper()
	var r resumoIA
	if err := json.Unmarshal([]byte(limparJSON(texto)), &r); err != nil {
		t.Fatalf("resposta do modelo ilegível: %v\n%s", err, texto)
	}
	return r
}

func TestResumoDaConversaAteALinhaDoBanco(t *testing.T) {
	conv := dbv1.Conversation{ID: uuid.New(), Name: "Gabriel Pinheiro"}
	conta := uuid.New()

	// A conversa que o modelo leu (inclusive um áudio transcrito).
	transcricao := transcricaoDaConversa([]dbv1.Message{
		msg("ai", "Posso agendar para quinta?", ""),
		msg("lead", "", "quero trocar a bateria do notebook"),
		msg("ai", "Olá! Sou a assistente.", ""),
	})
	for _, trecho := range []string{"quero trocar a bateria", "Posso agendar"} {
		if !strings.Contains(transcricao, trecho) {
			t.Fatalf("a transcrição perdeu %q:\n%s", trecho, transcricao)
		}
	}

	// Como o modelo responde de verdade: cercado, com listas e caixa livre.
	resposta := "```json\n" + `{
	  "intent": "Trocar a bateria do notebook",
	  "objections": ["Preço", ""],
	  "next_steps": ["Confirmar agendamento de quinta", "Enviar endereço"],
	  "sentiment": "Positivo",
	  "audit_status": "Alerta",
	  "audit_notes": ["Prometeu prazo sem confirmar", ""]
	}` + "\n```"

	linha := linhaDoResumo(conta, conv, resumoDaResposta(t, resposta))

	if linha.AccountID != conta || linha.LeadLabel != "Gabriel Pinheiro" {
		t.Errorf("linha não amarrou conta/lead: %+v", linha)
	}
	if linha.Intent != "Trocar a bateria do notebook" {
		t.Errorf("intent = %q", linha.Intent)
	}
	// Listas viram uma por linha (o campo do v1 é texto), sem linhas em branco.
	if linha.NextSteps != "Confirmar agendamento de quinta\nEnviar endereço" {
		t.Errorf("next_steps = %q", linha.NextSteps)
	}
	if linha.Objections != "Preço" {
		t.Errorf("objections = %q (o item vazio devia sair)", linha.Objections)
	}
	if linha.AuditNotes != "Prometeu prazo sem confirmar" {
		t.Errorf("audit_notes = %q", linha.AuditNotes)
	}
	// Enums normalizados, mesmo o modelo escrevendo com maiúscula.
	if linha.Sentiment != string(gen.Sentiment("pos")) {
		t.Errorf("sentiment = %q, queria pos", linha.Sentiment)
	}
	if linha.AuditStatus != string(gen.AuditStatusAlerta) {
		t.Errorf("audit_status = %q, queria alerta", linha.AuditStatus)
	}
	if linha.Via != string(gen.SummaryViaManual) {
		t.Errorf("via = %q", linha.Via)
	}
}

// TestResumoSobreviveARespostaMagra: modelo que devolve pouco não pode gerar
// linha inválida — o painel só mostra menos.
func TestResumoSobreviveARespostaMagra(t *testing.T) {
	conv := dbv1.Conversation{ID: uuid.New(), Name: "Sem Nome"}
	linha := linhaDoResumo(uuid.New(), conv, resumoDaResposta(t, `{"intent":"  dúvida  "}`))

	if linha.Intent != "dúvida" {
		t.Errorf("intent = %q (devia vir aparado)", linha.Intent)
	}
	if linha.Objections != "" || linha.NextSteps != "" || linha.AuditNotes != "" {
		t.Errorf("listas ausentes deviam virar vazio: %+v", linha)
	}
	// Sem sentimento declarado, neutro; sem status, ok (não inventa violação).
	if linha.Sentiment != "neu" || linha.AuditStatus != string(gen.AuditStatusOk) {
		t.Errorf("padrões errados: sentiment=%q audit=%q", linha.Sentiment, linha.AuditStatus)
	}
}

// TestResumoParaTextoAlimentaAReauditoria: a reauditoria relê o resumo já
// gravado; se o texto não levar o conteúdo, ela audita o vazio.
func TestResumoParaTextoAlimentaAReauditoria(t *testing.T) {
	texto := resumoParaTexto(dbv1.Summary{
		LeadLabel: "Gabriel", Intent: "Trocar bateria",
		Objections: "Preço", NextSteps: "Agendar quinta", Sentiment: "pos",
	})
	for _, trecho := range []string{"Gabriel", "Trocar bateria", "Preço", "Agendar quinta"} {
		if !strings.Contains(texto, trecho) {
			t.Errorf("texto da reauditoria perdeu %q:\n%s", trecho, texto)
		}
	}
}

// --- as regras do agente e a trava de duplicata (11/08) ---

// kommoNotasFake responde as notas que já estão no card e registra as escritas.
type kommoNotasFake struct {
	account.KommoClient
	existentes []string
	escritas   []string
	falharLer  bool
}

func (f *kommoNotasFake) NotasDoLead(context.Context, int64, int) ([]string, error) {
	if f.falharLer {
		return nil, io.ErrUnexpectedEOF
	}
	return f.existentes, nil
}
func (f *kommoNotasFake) CriarNota(_ context.Context, _ int64, texto string) error {
	f.escritas = append(f.escritas, texto)
	return nil
}

// TestNotaNaoDuplicaNoCard: pedir o resumo de novo não pode empilhar a mesma
// nota no histórico de quem trabalha o lead.
func TestNotaNaoDuplicaNoCard(t *testing.T) {
	s := servidorDeTeste()
	r := resumoIA{Intent: "Trocar a tela", NextSteps: []string{"Enviar orçamento"}}
	texto := notaDoResumo(r)

	// A nota idêntica já está lá — inclusive com pontuação/quebra diferentes.
	jaTem := &kommoNotasFake{existentes: []string{"  " + texto + "  "}}
	if !s.notaJaEstaNoCard(context.Background(), jaTem, 555, texto) {
		t.Error("nota igual já no card devia ser reconhecida")
	}

	// Card com outras notas, nenhuma igual: escreve.
	outras := &kommoNotasFake{existentes: []string{"Cliente ligou", "Resumo do atendimento (IA)\n\nIntenção: outra coisa"}}
	if s.notaJaEstaNoCard(context.Background(), outras, 555, texto) {
		t.Error("nota diferente não é duplicata — a conversa andou")
	}

	// Card sem nota nenhuma: escreve.
	vazio := &kommoNotasFake{}
	if s.notaJaEstaNoCard(context.Background(), vazio, 555, texto) {
		t.Error("card sem notas não pode bloquear a escrita")
	}
}

// TestNotaNaoEscreveQuandoNaoConsegueLer: entre repetir e faltar, repetir é o que
// o operador vê e reclama — então na dúvida não escreve.
func TestNotaNaoEscreveQuandoNaoConsegueLer(t *testing.T) {
	s := servidorDeTeste()
	kc := &kommoNotasFake{falharLer: true}
	if !s.notaJaEstaNoCard(context.Background(), kc, 555, "qualquer") {
		t.Error("sem conseguir ler as notas, não se escreve")
	}
	if len(kc.escritas) != 0 {
		t.Errorf("escreveu mesmo assim: %v", kc.escritas)
	}
}

// TestChaveRegistrarNotaEhRespeitada: a tela de Ferramentas é onde o operador
// decide o que a IA escreve no CRM dele, e a chave vale também para a nota do
// resumo. Ferramenta ausente não é "não" — aí a nota sai.
func TestChaveRegistrarNotaEhRespeitada(t *testing.T) {
	casos := []struct {
		nome  string
		tools string
		quer  bool
	}{
		{"ligada", `[{"name":"registrar_nota","enabled":true}]`, true},
		{"desligada", `[{"name":"registrar_nota","enabled":false}]`, false},
		{"ausente", `[{"name":"mover_card","enabled":true}]`, true},
	}
	for _, c := range casos {
		t.Run(c.nome, func(t *testing.T) {
			var achou, habilitada bool
			for _, f := range ferramentasDoAgente(json.RawMessage(c.tools)) {
				if f.Name == "registrar_nota" {
					achou, habilitada = true, f.Enabled
				}
			}
			got := !achou || habilitada
			if got != c.quer {
				t.Errorf("tools %s → nota liberada = %v, queria %v", c.tools, got, c.quer)
			}
		})
	}
}
