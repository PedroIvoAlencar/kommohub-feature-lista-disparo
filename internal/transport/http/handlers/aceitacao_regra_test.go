package handlers

import (
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/agenciabs7/kommohub/api/gen"
)

// TestAcaoQueFalhaNaoImpedeAsSeguintes_Aceitacao trava o contrato de
// executarRegra na borda real: o CRM recusa a escrita e a regra segue.
//
// O caminho todo é de produção — clienteKommo monta o cliente kommo.New, que
// resolve o card mais antigo pelo contato e leva o PATCH até o servidor de
// teste, onde ele é recusado. Se uma ação que falha abortasse a regra, a ação
// de segurança que vem depois (pausar a IA, notificar) nunca rodaria — e o
// histórico mostraria só metade do que aconteceu, que é como incidente vira
// mistério.
func TestAcaoQueFalhaNaoImpedeAsSeguintes_Aceitacao(t *testing.T) {
	s := novaSuite(t, comKommo(cenarioKommo{
		ContatoID: 501,
		Telefone:  "5583911113333",
		Leads:     []leadDeTeste{{ID: 9001, CriadoUnix: 1_700_000_000, EtapaExterna: 42, FunilExterno: 7}},
		// O CRM recusa TODA escrita: é o provedor dizendo não.
		FalharEscritas: true,
	}))
	ctx := context.Background()

	conv := uuid.New()
	mustExec(t, s.DB, `INSERT INTO conversations (id, account_id, name, phone) VALUES ($1,$2,'Marina','5583911113333')`,
		conv, s.ContaID)
	mustExec(t, s.DB, `INSERT INTO automation_rules (account_id, name, trigger_type, trigger_desc, conditions, actions)
		VALUES ($1,'direciona e pausa','mensagem_recebida','{"trigger_type":"mensagem_recebida"}','[]',
		'[{"type":"atribuir_responsavel","responsible_user_id":99},{"type":"toggle_agente","enabled":false}]')`,
		s.ContaID)

	kc, err := s.Srv.clienteKommo(ctx, s.ContaID)
	if err != nil {
		t.Fatalf("montando o cliente do Kommo: %v", err)
	}

	regras, err := s.Srv.q().ListarAutomacoesV1(ctx, s.ContaID)
	if err != nil || len(regras) != 1 {
		t.Fatalf("lendo a regra: %v (%d regras)", err, len(regras))
	}
	s.Srv.dispararRegra(ctx, s.ContaID, buscarConv(t, s.DB, conv), kc, regras[0])

	// 1. O PATCH chegou ao CRM e foi recusado lá — a falha é real, não simulada
	// dentro do nosso código.
	if n := len(s.Kommo.Em("/api/v4/leads/9001")); n == 0 {
		t.Fatalf("nenhum PATCH chegou ao CRM; recebidas: %v", s.Kommo.Todas())
	}

	// 2. A ação seguinte executou apesar da falha: a IA está pausada.
	var pausada bool
	if err := s.DB.QueryRow(ctx, `SELECT paused FROM conversations WHERE id=$1`, conv).Scan(&pausada); err != nil {
		t.Fatalf("lendo a conversa: %v", err)
	}
	if !pausada {
		t.Error("a ação que falhou impediu a seguinte — a IA devia estar pausada")
	}

	// 3. O histórico conta as DUAS metades, e a regra fica marcada como falha.
	var resultado string
	var ok bool
	if err := s.DB.QueryRow(ctx,
		`SELECT result, ok FROM automation_runs WHERE account_id=$1 ORDER BY created_at DESC LIMIT 1`,
		s.ContaID).Scan(&resultado, &ok); err != nil {
		t.Fatalf("lendo o run: %v", err)
	}
	if ok {
		t.Error("run com ação falhada não pode sair ok=true")
	}
	if !strings.Contains(resultado, "direcionando o card") && !strings.Contains(resultado, "falha") {
		t.Errorf("o result não conta a falha do CRM: %q", resultado)
	}
	if !strings.Contains(resultado, "IA pausada") {
		t.Errorf("o result não conta a ação que deu certo: %q", resultado)
	}
}

// TestRegraDeIntencaoSemChaveNaoDispara_SimulacaoComBanco trava a regra "não
// saber não é saber que não" no nível da orquestração.
//
// Conta sem chave da OpenAI não classifica intenção nenhuma. Se a ausência de
// classificação valesse como "não expressa", a regra de operador `ne` — "avise
// quando NÃO for fechamento" — dispararia em TODA mensagem da conta, na conta
// inteira, justamente quando a IA está indisponível.
//
// (A asserção complementar — "duas regras pedindo a mesma intenção custam UMA
// chamada" — vive no nível HTTP em
// TestRegraDeIntencaoClassificaUmaVezPorRodada_Aceitacao, desde que
// chamarChatOpenAI passou a respeitar a base configurável.)
func TestRegraDeIntencaoSemChaveNaoDispara_SimulacaoComBanco(t *testing.T) {
	s := novaSuite(t) // sem comIA: a conta NÃO tem chave — é o cenário inteiro
	ctx := context.Background()

	conv := uuid.New()
	mustExec(t, s.DB, `INSERT INTO conversations (id, account_id, name, phone) VALUES ($1,$2,'Marina','5583911114444')`,
		conv, s.ContaID)
	inserirRegra := func(nome, operador string) {
		mustExec(t, s.DB, `INSERT INTO automation_rules (account_id, name, trigger_type, trigger_desc, conditions, actions)
			VALUES ($1,$2,'mensagem_recebida','{"trigger_type":"mensagem_recebida"}',
			$3,'[{"type":"toggle_agente","enabled":false}]')`,
			s.ContaID, nome,
			`[{"field":"intencao","operator":"`+operador+`","value":"fechamento de venda"}]`)
	}
	inserirRegra("avisa quando for fechamento", "eq")
	inserirRegra("avisa quando NAO for fechamento", "ne")

	disparos, err := s.Srv.AvaliarAutomacoes(ctx, s.ContaID, gen.TriggerTypeMensagemRecebida,
		buscarConv(t, s.DB, conv), contextoAutomacao{Mensagem: "pode faturar, vou levar"})
	if err != nil {
		t.Fatalf("avaliar: %v", err)
	}
	if disparos != 0 {
		t.Fatalf("disparos = %d, queria 0 — sem classificação, nem eq nem ne podem casar", disparos)
	}

	var runs int
	if err := s.DB.QueryRow(ctx, `SELECT count(*) FROM automation_runs WHERE account_id=$1`, s.ContaID).Scan(&runs); err != nil {
		t.Fatalf("contando runs: %v", err)
	}
	if runs != 0 {
		t.Errorf("runs = %d, queria 0", runs)
	}
}
