package handlers

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/google/uuid"

	"github.com/agenciabs7/kommohub/api/gen"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
)

// O histórico de etapa (migration 029) é gravado por trigger, venha a mudança
// de onde vier. Estes testes travam as duas coisas que o trigger sozinho não
// garante: que cada caminho diga QUEM moveu, e que o registro nunca derrube a
// gravação da etapa.

type movimentoGravado struct {
	origem               string
	funilDe, etapaDe     string
	funilPara, etapaPara string
	etapaParaID          *uuid.UUID
	usuario              *uuid.UUID
}

// movimentos é o caminho da conversa no banco, do mais antigo ao mais novo.
func (s *suite) movimentos(conv uuid.UUID) []movimentoGravado {
	s.T.Helper()
	linhas, err := s.DB.Query(context.Background(), `SELECT origem, funil_de, etapa_de, funil_para, etapa_para, etapa_para_id, user_id
		FROM movimentos_de_etapa WHERE conversation_id=$1 ORDER BY em, id`, conv)
	if err != nil {
		s.T.Fatal(err)
	}
	defer linhas.Close()
	var out []movimentoGravado
	for linhas.Next() {
		var m movimentoGravado
		if err := linhas.Scan(&m.origem, &m.funilDe, &m.etapaDe, &m.funilPara, &m.etapaPara, &m.etapaParaID, &m.usuario); err != nil {
			s.T.Fatal(err)
		}
		out = append(out, m)
	}
	return out
}

// funilLocal é Vendas → Entrada, Negociação, Fechado, só no painel.
func (s *suite) funilLocal() map[string]uuid.UUID {
	s.T.Helper()
	funil := uuid.New()
	mustExec(s.T, s.DB, `INSERT INTO pipelines (id, account_id, name, sort) VALUES ($1,$2,'Vendas',0)`, funil, s.ContaID)
	etapas := map[string]uuid.UUID{}
	for i, nome := range []string{"Entrada", "Negociação", "Fechado"} {
		etapas[nome] = uuid.New()
		mustExec(s.T, s.DB, `INSERT INTO pipeline_stages (id, account_id, pipeline_id, name, sort) VALUES ($1,$2,$3,$4,$5)`,
			etapas[nome], s.ContaID, funil, nome, int32(i*10))
	}
	return etapas
}

func TestHistoricoDeEtapaRegistraQuemMoveu_Aceitacao(t *testing.T) {
	s := novaSuite(t, comHTTP())
	ctx := context.Background()
	etapas := s.funilLocal()

	conv := uuid.New()
	mustExec(t, s.DB, `INSERT INTO conversations (id, account_id, name, phone, funnel, stage)
		VALUES ($1,$2,'Ana','5583900001111','Vendas','Entrada')`, conv, s.ContaID)

	// A IA avança o lead pelo CRM nativo.
	if msg, ok := s.Srv.moverConversaLocal(ctx, s.ContaID, buscarConv(t, s.DB, conv), etapas["Negociação"], false, movidoPelaIA); !ok {
		t.Fatalf("a IA devia poder avançar: %s", msg)
	}
	// A equipe fecha pelo painel, pelo mesmo caminho do quadro.
	if st, corpo := s.fazerJSON(http.MethodPatch, s.contaPath("/conversations/"+conv.String()+"/stage"),
		gen.StageMoveRequest{StageID: etapas["Fechado"]}); st >= 300 {
		t.Fatalf("PATCH da etapa = %d %s", st, corpo)
	}
	// O webhook do Kommo traz o lead de volta.
	if err := s.Srv.gravarEtapa(ctx, movidoPeloKommo, dbv1.AtualizarEtapaConversaV1Params{
		ID: conv, AccountID: s.ContaID, Funnel: "Vendas", Stage: "Negociação",
	}); err != nil {
		t.Fatal(err)
	}
	// O eco do mesmo movimento, e uma gravação que não toca na etapa, não
	// são movimento.
	if err := s.Srv.gravarEtapa(ctx, movidoPeloKommo, dbv1.AtualizarEtapaConversaV1Params{
		ID: conv, AccountID: s.ContaID, Funnel: "Vendas", Stage: "Negociação",
	}); err != nil {
		t.Fatal(err)
	}
	mustExec(t, s.DB, `UPDATE conversations SET name='Ana Paula' WHERE id=$1`, conv)
	// Um caminho que não se identificou ainda deixa rastro.
	mustExec(t, s.DB, `UPDATE conversations SET stage='Entrada' WHERE id=$1`, conv)

	movs := s.movimentos(conv)
	quer := []struct{ origem, de, para string }{
		{"entrada", "", "Entrada"},
		{"ia", "Entrada", "Negociação"},
		{"painel", "Negociação", "Fechado"},
		{"kommo", "Fechado", "Negociação"},
		{"desconhecida", "Negociação", "Entrada"},
	}
	if len(movs) != len(quer) {
		t.Fatalf("caminho = %+v; queria %d movimentos", movs, len(quer))
	}
	for i, q := range quer {
		m := movs[i]
		if m.origem != q.origem || m.etapaDe != q.de || m.etapaPara != q.para {
			t.Errorf("movimento %d = %s %q→%q; queria %s %q→%q", i, m.origem, m.etapaDe, m.etapaPara, q.origem, q.de, q.para)
		}
		if m.etapaParaID == nil || *m.etapaParaID != etapas[q.para] {
			t.Errorf("movimento %d sem o id da etapa %q: %v", i, q.para, m.etapaParaID)
		}
	}
	if movs[2].usuario == nil || *movs[2].usuario != s.UsuarioID {
		t.Errorf("o movimento do painel devia guardar quem moveu: %v", movs[2].usuario)
	}
	if movs[1].usuario != nil || movs[3].usuario != nil {
		t.Error("movimento da IA ou do Kommo não tem usuário")
	}

	// A API devolve o caminho do mais novo ao mais antigo, com o nome de
	// quem moveu pelo painel.
	st, corpo := s.fazerJSON(http.MethodGet, s.contaPath("/conversations/"+conv.String()+"/stage-history"), nil)
	if st != http.StatusOK {
		t.Fatalf("GET do histórico = %d %s", st, corpo)
	}
	var lista gen.StageMovementList
	if err := json.Unmarshal(corpo, &lista); err != nil {
		t.Fatal(err)
	}
	if len(lista.Items) != 5 || lista.Items[0].Origin != gen.StageMovementOriginDesconhecida || lista.Items[4].Origin != gen.StageMovementOriginEntrada {
		t.Fatalf("histórico = %+v; queria 5 itens, do mais novo ao mais antigo", lista.Items)
	}
	painel := lista.Items[2]
	if painel.Origin != gen.StageMovementOriginPainel || painel.UserName == nil || *painel.UserName != "Admin da Suite" {
		t.Errorf("movimento do painel = %+v; queria o nome de quem moveu", painel)
	}
	if painel.FromPipeline != "Vendas" || painel.FromStage != "Negociação" || painel.ToStage != "Fechado" {
		t.Errorf("movimento do painel = %+v", painel)
	}
	if lista.Items[1].UserName != nil {
		t.Errorf("movimento do Kommo não tem nome de usuário: %+v", lista.Items[1])
	}
}

// O registro vem de carona na gravação: se ele falhar, a etapa muda mesmo assim.
func TestHistoricoDeEtapaNuncaRecusaOMovimento_Aceitacao(t *testing.T) {
	s := novaSuite(t)
	ctx := context.Background()
	s.funilLocal()

	conv := uuid.New()
	mustExec(t, s.DB, `INSERT INTO conversations (id, account_id, name, phone, funnel, stage)
		VALUES ($1,$2,'Bia','5583900002222','Vendas','Entrada')`, conv, s.ContaID)

	gravarCom := func(origem, usuario, etapa string) {
		t.Helper()
		tx, err := s.DB.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tx.Rollback(ctx) }()
		if _, err := tx.Exec(ctx, `SELECT set_config('kommohub.origem_etapa',$1,true), set_config('kommohub.usuario_etapa',$2,true)`, origem, usuario); err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(ctx, `UPDATE conversations SET stage=$2 WHERE id=$1`, conv, etapa); err != nil {
			t.Fatalf("o registro do histórico derrubou a gravação da etapa: %v", err)
		}
		if err := tx.Commit(ctx); err != nil {
			t.Fatal(err)
		}
	}

	// Usuário que não é uuid e usuário que não existe: o INSERT do histórico
	// falha, a etapa não.
	gravarCom("painel", "não-é-uuid", "Negociação")
	gravarCom("painel", uuid.NewString(), "Fechado")
	var etapa string
	if err := s.DB.QueryRow(ctx, `SELECT stage FROM conversations WHERE id=$1`, conv).Scan(&etapa); err != nil || etapa != "Fechado" {
		t.Fatalf("etapa = %q (%v); queria Fechado", etapa, err)
	}
	if movs := s.movimentos(conv); len(movs) != 1 {
		t.Errorf("caminho = %+v; só a entrada devia estar lá", movs)
	}

	// Origem que o CHECK não conhece não vira erro: vira desconhecida.
	gravarCom("marciano", "", "Entrada")
	if movs := s.movimentos(conv); len(movs) != 2 || movs[1].origem != "desconhecida" {
		t.Errorf("caminho = %+v; queria a volta como desconhecida", movs)
	}

	// O histórico vai junto com a conversa.
	mustExec(t, s.DB, `DELETE FROM conversations WHERE id=$1`, conv)
	var sobra int
	if err := s.DB.QueryRow(ctx, `SELECT count(*) FROM movimentos_de_etapa WHERE conversation_id=$1`, conv).Scan(&sobra); err != nil || sobra != 0 {
		t.Errorf("apagar a conversa deixou %d movimentos (%v)", sobra, err)
	}
}

// Com Kommo, a automação move o card lá e o espelho daqui grava na hora, com a
// autoria certa. Antes, o espelho esperava o webhook, e todo movimento da IA e
// das automações aparecia como "kommo".
func TestHistoricoDeEtapaComKommoGuardaAAutomacao_Aceitacao(t *testing.T) {
	s := novaSuite(t, comKommo(cenarioKommo{
		ContatoID: 601,
		Telefone:  "5583900003333",
		Leads:     []leadDeTeste{{ID: 9001, CriadoUnix: 1_700_000_000, EtapaExterna: 501, FunilExterno: 50, ContatoID: 601}},
	}))
	ctx := context.Background()
	e := s.funilDeVendas(true)

	conv := uuid.New()
	mustExec(t, s.DB, `INSERT INTO conversations (id, account_id, name, phone, funnel, stage, external_lead_id)
		VALUES ($1,$2,'Caio','5583900003333','Vendas','Novo',9001)`, conv, s.ContaID)

	kc, err := s.Srv.clienteKommo(ctx, s.ContaID)
	if err != nil {
		t.Fatal(err)
	}
	etapa, err := s.Srv.q().BuscarEtapaV1(ctx, dbv1.BuscarEtapaV1Params{ID: e.entregue, AccountID: s.ContaID})
	if err != nil {
		t.Fatal(err)
	}
	if msg, ok := s.Srv.moverParaEtapa(ctx, s.ContaID, buscarConv(t, s.DB, conv), kc, etapa, false, movidoPelaAutomacao); !ok {
		t.Fatalf("a automação devia mover o card: %s", msg)
	}
	if len(s.mudancasDeEtapa("9001")) != 1 {
		t.Fatalf("o card não foi movido no Kommo: %v", s.Kommo.Todas())
	}

	// O eco do webhook encontra a etapa igual e não grava de novo.
	if err := s.Srv.gravarEtapa(ctx, movidoPeloKommo, dbv1.AtualizarEtapaConversaV1Params{
		ID: conv, AccountID: s.ContaID, Funnel: "Vendas", Stage: "Entregue",
	}); err != nil {
		t.Fatal(err)
	}

	movs := s.movimentos(conv)
	if len(movs) != 2 || movs[1].origem != "automacao" || movs[1].etapaDe != "Novo" || movs[1].etapaPara != "Entregue" {
		t.Fatalf("caminho = %+v; queria a entrada e o movimento da automação", movs)
	}
}

// O espelho só acompanha o card da PRÓPRIA conversa: mover outro card do
// mesmo telefone não diz nada sobre a etapa desta.
func TestHistoricoDeEtapaEspelhaSoOCardDaConversa_Aceitacao(t *testing.T) {
	s := novaSuite(t)
	ctx := context.Background()
	s.funilLocal()

	conv := uuid.New()
	mustExec(t, s.DB, `INSERT INTO conversations (id, account_id, name, phone, funnel, stage, external_lead_id)
		VALUES ($1,$2,'Duda','5583900004444','Vendas','Entrada',9002)`, conv, s.ContaID)

	s.Srv.espelharCardMovido(ctx, s.ContaID, buscarConv(t, s.DB, conv), 9001, "Vendas", "Fechado", movidoPelaIA)
	if movs := s.movimentos(conv); len(movs) != 1 {
		t.Fatalf("outro card moveu esta conversa: %+v", movs)
	}
	s.Srv.espelharCardMovido(ctx, s.ContaID, buscarConv(t, s.DB, conv), 9002, "Vendas", "Fechado", movidoPelaIA)
	if movs := s.movimentos(conv); len(movs) != 2 || movs[1].origem != "ia" || movs[1].etapaPara != "Fechado" {
		t.Fatalf("caminho = %+v; queria o movimento da IA", movs)
	}
}

// A conversa de outra conta não existe para quem pergunta.
func TestHistoricoDeEtapaDeOutraConta_Aceitacao(t *testing.T) {
	s := novaSuite(t, comHTTP())
	ctx := context.Background()

	outra, conv := uuid.New(), uuid.New()
	t.Cleanup(func() {
		_, _ = s.DB.Exec(ctx, `DELETE FROM conversations WHERE account_id=$1`, outra)
		_, _ = s.DB.Exec(ctx, `DELETE FROM accounts WHERE id=$1`, outra)
	})
	mustExec(t, s.DB, `INSERT INTO accounts (id, name, subdomain) VALUES ($1,'Outra','')`, outra)
	mustExec(t, s.DB, `INSERT INTO conversations (id, account_id, name, phone, funnel, stage)
		VALUES ($1,$2,'Eva','5583900005555','Vendas','Entrada')`, conv, outra)

	if st, corpo := s.fazerJSON(http.MethodGet, s.contaPath("/conversations/"+conv.String()+"/stage-history"), nil); st != http.StatusNotFound {
		t.Fatalf("histórico de outra conta = %d %s; queria 404", st, corpo)
	}
	var n int
	if err := s.DB.QueryRow(ctx, `SELECT count(*) FROM movimentos_de_etapa WHERE account_id=$1`, outra).Scan(&n); err != nil || n != 1 {
		t.Fatalf("a outra conta devia ter o próprio movimento (%d, %v)", n, err)
	}
}
