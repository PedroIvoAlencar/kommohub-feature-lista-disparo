package handlers

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/agenciabs7/kommohub/api/gen"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
)

// TestLimpezaCobreTodaTabelaDeConta é o guarda de tabelasPorConta.
//
// O catálogo do Postgres é a fonte da verdade, não a lista escrita à mão: toda
// tabela com account_id precisa ser limpa entre testes, e a que ficar de fora
// deixa lixo que faz o teste SEGUINTE passar — ou falhar — por engano.
func TestLimpezaCobreTodaTabelaDeConta(t *testing.T) {
	db := bancoDeTeste(t)
	linhas, err := db.Query(context.Background(), `
		SELECT table_name FROM information_schema.columns
		WHERE table_schema='public' AND column_name='account_id'
		ORDER BY table_name`)
	if err != nil {
		t.Fatalf("lendo o catálogo: %v", err)
	}
	defer linhas.Close()

	cobertas := map[string]bool{}
	for _, t := range tabelasPorConta {
		cobertas[t] = true
	}

	var faltando []string
	for linhas.Next() {
		var tabela string
		if err := linhas.Scan(&tabela); err != nil {
			t.Fatalf("lendo tabela: %v", err)
		}
		if !cobertas[tabela] {
			faltando = append(faltando, tabela)
		}
	}
	if len(faltando) > 0 {
		t.Errorf("tabelas com account_id fora de tabelasPorConta: %v\n"+
			"  acrescente à lista (filhas antes das mães) — senão elas acumulam lixo entre testes",
			faltando)
	}
}

// TestNotificarEquipePorWhatsAppEntregaDeVerdade_Aceitacao é o incidente da
// semana virado teste.
//
// Catorze regras de notificação apareceram VERDES no histórico e nada chegou à
// equipe: a ação gravava a linha em notifications e devolvia sucesso, sem enviar
// nada — o telefone configurado nem era lido.
//
// A asserção que pega isso não é "a ação devolveu ok". É o servidor do provedor
// ter recebido um POST em /send/text, com o número da equipe e o nome do lead
// dentro. Por isso este teste existe nesta camada: nenhum dublê de interface
// veria a diferença, porque a função tinha sucesso segundo ela mesma.
func TestNotificarEquipePorWhatsAppEntregaDeVerdade_Aceitacao(t *testing.T) {
	s := novaSuite(t, comWhatsApp())
	ctx := context.Background()

	conv := uuid.New()
	mustExec(t, s.DB, `INSERT INTO conversations (id, account_id, name, phone) VALUES ($1,$2,'Marina Alves','5583911110000')`,
		conv, s.ContaID)

	acao := acaoDoContrato(t, map[string]any{
		"type": "notificar_equipe", "channel": "whatsapp",
		"phone": "5583999423020", "message": "Venda identificada", "level": "alerta",
	})

	res, ok := s.Srv.executarAcao(ctx, s.ContaID, buscarConv(t, s.DB, conv), nil, acao)
	if !ok {
		t.Fatalf("a notificação devia sair; veio %q", res)
	}

	// O que importa: a requisição que SAIU do processo.
	req := s.WhatsApp.UmaEm(t, "/send/text")
	corpo := req.JSON(t)

	if corpo["number"] != "5583999423020" {
		t.Errorf("number = %v, queria o telefone da equipe", corpo["number"])
	}
	texto, _ := corpo["text"].(string)
	if !strings.Contains(texto, "Venda identificada") {
		t.Errorf("o texto não leva a mensagem da regra: %q", texto)
	}
	// O alerta precisa dizer de QUEM: quem recebe "Venda identificada" às 15h e
	// não sabe o lead é obrigado a abrir o painel e procurar — e alerta que dá
	// trabalho vira alerta ignorado.
	if !strings.Contains(texto, "Marina Alves") {
		t.Errorf("o texto não identifica o lead: %q", texto)
	}
	if req.Token == "" {
		t.Error("a chamada saiu sem o token da instância")
	}

	// E a linha no painel continua existindo — ela é o histórico, não a entrega.
	var notificacoes int
	if err := s.DB.QueryRow(ctx, `SELECT count(*) FROM notifications WHERE account_id=$1`, s.ContaID).Scan(&notificacoes); err != nil {
		t.Fatalf("contando notificações: %v", err)
	}
	if notificacoes != 1 {
		t.Errorf("notificações gravadas = %d, queria 1", notificacoes)
	}
}

// TestNotificacaoNoPainelNaoContaComoEntrega_Aceitacao é a recíproca, e é ela
// que trava a regressão: gravar em notifications NÃO pode valer como entregue.
func TestNotificacaoNoPainelNaoContaComoEntrega_Aceitacao(t *testing.T) {
	s := novaSuite(t, comWhatsApp())
	ctx := context.Background()

	conv := uuid.New()
	mustExec(t, s.DB, `INSERT INTO conversations (id, account_id, name, phone) VALUES ($1,$2,'Marina','5583911110001')`,
		conv, s.ContaID)

	// Canal in_app: grava no painel e NÃO fala com o provedor.
	acao := acaoDoContrato(t, map[string]any{
		"type": "notificar_equipe", "channel": "in_app", "message": "Venda identificada",
	})
	if res, ok := s.Srv.executarAcao(ctx, s.ContaID, buscarConv(t, s.DB, conv), nil, acao); !ok {
		t.Fatalf("in_app devia gravar no painel; veio %q", res)
	}
	s.WhatsApp.NenhumaEm(t, "/send/text")

	// E o canal que ainda não envia FALHA, em vez de devolver sucesso. Foi o
	// `return true` com "envio entra com o worker" que escondeu o bug por meses.
	acaoEmail := acaoDoContrato(t, map[string]any{
		"type": "notificar_equipe", "channel": "email", "message": "Venda", "email": "x@y.com",
	})
	res, ok := s.Srv.executarAcao(ctx, s.ContaID, buscarConv(t, s.DB, conv), nil, acaoEmail)
	if ok {
		t.Errorf("canal sem entrega não pode devolver sucesso; veio %q", res)
	}
	s.WhatsApp.NenhumaEm(t, "/send/text")
}

// acaoDoContrato monta a ação como ela chega do painel — passando pelo mesmo
// unmarshal do handler, para o teste não inventar um formato que a API não
// aceitaria.
func acaoDoContrato(t *testing.T, corpo map[string]any) gen.AutomationAction {
	t.Helper()
	bruto, err := json.Marshal(corpo)
	if err != nil {
		t.Fatalf("montando a ação: %v", err)
	}
	var ac gen.AutomationAction
	if err := json.Unmarshal(bruto, &ac); err != nil {
		t.Fatalf("lendo a ação: %v", err)
	}
	return ac
}

var _ = dbv1.Conversation{}
