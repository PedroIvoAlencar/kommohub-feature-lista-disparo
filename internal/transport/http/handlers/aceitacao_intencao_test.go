package handlers

import (
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/agenciabs7/kommohub/api/gen"
)

// TestRegraDeIntencaoClassificaUmaVezPorRodada_Aceitacao: duas regras pedindo a
// MESMA intenção custam UMA chamada de IA — e a caixa do texto não conta como
// diferença ("Fechamento de Venda" e "fechamento de venda" são uma pergunta).
//
// A asserção é sobre a requisição que SAIU: o servidor de teste da OpenAI
// recebeu exatamente um POST, com a intenção da regra e o modelo barato de
// classificação no corpo. Este teste era impossível enquanto chamarChatOpenAI
// hardcodava api.openai.com — a mesma limitação que impedia apontar o
// classificador para um gateway de LLM em produção.
func TestRegraDeIntencaoClassificaUmaVezPorRodada_Aceitacao(t *testing.T) {
	s := novaSuite(t, comIA("SIM"))
	ctx := context.Background()

	conv := uuid.New()
	mustExec(t, s.DB, `INSERT INTO conversations (id, account_id, name, phone) VALUES ($1,$2,'Marina','5583911115555')`,
		conv, s.ContaID)
	inserirRegra := func(nome, valor string) {
		mustExec(t, s.DB, `INSERT INTO automation_rules (account_id, name, trigger_type, trigger_desc, conditions, actions)
			VALUES ($1,$2,'mensagem_recebida','{"trigger_type":"mensagem_recebida"}',
			$3,'[{"type":"toggle_agente","enabled":false}]')`,
			s.ContaID, nome,
			`[{"field":"intencao","operator":"eq","value":"`+valor+`"}]`)
	}
	inserirRegra("avisa a equipe", "Fechamento de Venda")
	inserirRegra("pausa o agente", "fechamento de venda")

	n, err := s.Srv.AvaliarAutomacoes(ctx, s.ContaID, gen.TriggerTypeMensagemRecebida,
		buscarConv(t, s.DB, conv), contextoAutomacao{Mensagem: "quero fechar a compra do box baú hoje"})
	if err != nil {
		t.Fatalf("avaliação: %v", err)
	}
	if n != 2 {
		t.Fatalf("disparos = %d, queria 2 — o veredito \"SIM\" vale para as duas regras", n)
	}

	pedido := s.OpenAI.UmaEm(t, "/chat/completions") // UmaEm já falha se houver 2
	corpo := string(pedido.Corpo)
	if !strings.Contains(corpo, "fechamento de venda") {
		t.Errorf("a intenção da regra não chegou ao modelo: %s", corpo)
	}
	if !strings.Contains(corpo, modeloDeIntencao) {
		t.Errorf("a classificação não usou o modelo barato (%s): %s", modeloDeIntencao, corpo)
	}
	if !strings.Contains(corpo, "quero fechar a compra") {
		t.Errorf("a mensagem do lead não chegou ao modelo: %s", corpo)
	}
	// A suíte semeia exatamente esta chave e não define a da plataforma — o
	// match exato prova que foi a chave DA CONTA que saiu, não só "algum token".
	if pedido.Token != "Bearer sk-de-teste" {
		t.Errorf("Authorization = %q, queria a chave da conta", pedido.Token)
	}
}

// TestTestadorDeChaveDaOpenAIRespeitaABase: o botão "testar conexão" era o
// último egresso à OpenAI com URL fixa. Com um gateway configurado
// (OPENAI_BASE_URL) e a chave válida SÓ nele, o teste de credencial acusava
// "chave recusada" enquanto playground, jobs e classificador funcionavam — o
// diagnóstico mentia para o operador, no exato lugar onde ele investiga.
func TestTestadorDeChaveDaOpenAIRespeitaABase(t *testing.T) {
	base, grav := servidorOpenAI(t)

	n, msg := contarModelosOpenAI(context.Background(), base, "sk-de-teste")
	if msg != "" {
		t.Fatalf("o testador falhou contra a base configurada: %s", msg)
	}
	if n != 2 {
		t.Fatalf("modelos = %d, queria os 2 que o servidor lista", n)
	}
	pedido := grav.UmaEm(t, "/models")
	if pedido.Token != "Bearer sk-de-teste" {
		t.Errorf("Authorization = %q, queria a chave testada", pedido.Token)
	}
}
