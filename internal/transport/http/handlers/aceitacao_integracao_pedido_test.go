package handlers

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/agenciabs7/kommohub/internal/integracao/protocolo"
	"github.com/agenciabs7/kommohub/internal/integracao/protocolo/contrato"
)

// A venda do Mercado Livre que vira lead: com "cada venda cria um lead"
// ligado, o primeiro estado abre (ou reaproveita) o card do comprador na
// etapa escolhida — só para frente —, e os seguintes viram nota. Card com
// conversa nunca é apagado.

type etapasDeVenda struct{ novo, venda, entregue uuid.UUID }

// funilDeVendas é Novo → Venda Mercado Livre → Entregue. Com Kommo, as etapas
// têm o id do CRM (funil 50, status 501–503); sem, só existem no painel.
func (s *suite) funilDeVendas(comKommo bool) etapasDeVenda {
	s.T.Helper()
	externo := func(id int64) any {
		if !comKommo {
			return nil
		}
		return id
	}
	funil := uuid.New()
	e := etapasDeVenda{novo: uuid.New(), venda: uuid.New(), entregue: uuid.New()}
	mustExec(s.T, s.DB, `INSERT INTO pipelines (id, account_id, name, external_id) VALUES ($1,$2,'Vendas',$3)`, funil, s.ContaID, externo(50))
	for i, et := range []struct {
		id   uuid.UUID
		nome string
	}{{e.novo, "Novo"}, {e.venda, "Venda Mercado Livre"}, {e.entregue, "Entregue"}} {
		mustExec(s.T, s.DB, `INSERT INTO pipeline_stages (id, account_id, pipeline_id, name, sort, external_id) VALUES ($1,$2,$3,$4,$5,$6)`,
			et.id, s.ContaID, funil, et.nome, i+1, externo(int64(501+i)))
	}
	return e
}

func (s *suite) vendaViraLead(etapa uuid.UUID) {
	s.T.Helper()
	mustExec(s.T, s.DB, `UPDATE integracao_contas SET lead_por_pedido=true, etapa_do_pedido=$2 WHERE account_id=$1`, s.ContaID, etapa)
}

// venda é o estado da venda da fixture com o status dado.
func (s *suite) venda(status string) protocolo.Evento {
	s.T.Helper()
	var ev protocolo.Evento
	if err := json.Unmarshal(contrato.Fixture("evento_pedido"), &ev); err != nil {
		s.T.Fatal(err)
	}
	ev.ID = "pedido:" + ev.Pedido.ID + ":" + status
	ev.ContaID = s.ContaID
	ev.Em = time.Now()
	ev.Pedido.Status = status
	return ev
}

// registrosDaVenda são as linhas que a venda deixou na conversa.
func (s *suite) registrosDaVenda(conv uuid.UUID) []string {
	s.T.Helper()
	linhas, err := s.DB.Query(context.Background(), `SELECT body FROM messages
		WHERE conversation_id=$1 AND type='event' AND external_id LIKE 'mercadolivre:pedido:%' ORDER BY created_at`, conv)
	if err != nil {
		s.T.Fatal(err)
	}
	defer linhas.Close()
	var out []string
	for linhas.Next() {
		var b string
		_ = linhas.Scan(&b)
		out = append(out, b)
	}
	return out
}

// mudancasDeEtapa são os PATCH do card que levam status_id — a tag também é
// PATCH no card, mas não mexe na etapa.
func (s *suite) mudancasDeEtapa(lead string) []string {
	s.T.Helper()
	var out []string
	for _, r := range s.Kommo.Em("/api/v4/leads/" + lead) {
		if r.Metodo == http.MethodPatch && strings.Contains(string(r.Corpo), "status_id") {
			out = append(out, string(r.Corpo))
		}
	}
	return out
}

func TestIntegracoes_VendaAbreUmCardNaEtapaComNotaETag(t *testing.T) {
	s := novaSuite(t, comIntegracao(), comHTTP(), comKommo(cenarioKommo{}))
	ctx := context.Background()
	s.mercadoLivreConectado()
	etapas := s.funilDeVendas(true)
	s.vendaViraLead(etapas.venda)

	// A mesma venda entregue duas vezes ao mesmo tempo, e de novo depois: um
	// card, uma nota.
	ev := s.venda("paid")
	var wg sync.WaitGroup
	sts := make([]int, 2)
	for i := range sts {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sts[i], _ = s.entregarEvento(ev)
		}()
	}
	wg.Wait()
	s.entregar(ev)
	if sts[0] != http.StatusOK || sts[1] != http.StatusOK {
		t.Fatalf("entregas concorrentes = %v", sts)
	}

	conv := s.conversaDoComprador("987654321")
	var lead *int64
	var nome, funil, etapa string
	_ = s.DB.QueryRow(ctx, `SELECT external_lead_id, name, funnel, stage FROM conversations WHERE id=$1`, conv).Scan(&lead, &nome, &funil, &etapa)
	if lead == nil || *lead != 7700001 || nome != "João Batista" || funil != "Vendas" || etapa != "Venda Mercado Livre" {
		t.Fatalf("conversa = card %v, nome %q, %s › %s", lead, nome, funil, etapa)
	}
	criacoes := s.Kommo.Em("/api/v4/leads/complex")
	if len(criacoes) != 1 {
		t.Fatalf("cards criados = %d, queria 1", len(criacoes))
	}
	var pedido []map[string]any
	_ = json.Unmarshal(criacoes[0].Corpo, &pedido)
	if len(pedido) != 1 || pedido[0]["pipeline_id"] != float64(50) || pedido[0]["status_id"] != float64(502) || pedido[0]["name"] != "João Batista" {
		t.Errorf("card criado = %s; queria no funil 50, etapa 502, com o nome do comprador", criacoes[0].Corpo)
	}
	notas := s.Kommo.Em("/api/v4/leads/7700001/notes")
	if len(notas) != 1 {
		t.Fatalf("notas = %d, queria 1", len(notas))
	}
	for _, trecho := range []string{"Nova venda no Mercado Livre", "1× Chácara 1.850 m²", "joao.compras88", "https://www.mercadolivre.com.br/vendas/2000009834/detalhe"} {
		if !strings.Contains(string(notas[0].Corpo), trecho) {
			t.Errorf("a nota não diz %q: %s", trecho, notas[0].Corpo)
		}
	}
	tagueado := false
	for _, r := range s.Kommo.Em("/api/v4/leads/7700001") {
		tagueado = tagueado || r.Metodo == http.MethodPatch && strings.Contains(string(r.Corpo), `"name":"Mercado Livre"`)
	}
	if !tagueado {
		t.Errorf("o card não ganhou a tag do Mercado Livre: %v", s.Kommo.Todas())
	}
	if m := s.mudancasDeEtapa("7700001"); len(m) != 0 {
		t.Errorf("o card nasceu na etapa e ainda assim foi movido: %v", m)
	}
	if r := s.registrosDaVenda(conv); len(r) != 1 || !strings.HasPrefix(r[0], "Venda 2000009834 no Mercado Livre paga · ") {
		t.Fatalf("registros na conversa = %q", r)
	}

	// O cancelamento depois vira nota no mesmo card — nada é apagado.
	s.entregar(s.venda("cancelled"))
	if n := len(s.Kommo.Em("/api/v4/leads/complex")); n != 1 {
		t.Errorf("o cancelamento criou card: %d criações", n)
	}
	notas = s.Kommo.Em("/api/v4/leads/7700001/notes")
	if len(notas) != 2 || !strings.Contains(string(notas[1].Corpo), "agora cancelada") {
		t.Errorf("nota do cancelamento = %d notas", len(notas))
	}
	for _, r := range s.Kommo.Todas() {
		if r.Metodo == http.MethodDelete {
			t.Errorf("chamada de remoção no CRM: %s %s", r.Metodo, r.Caminho)
		}
	}
	_ = s.DB.QueryRow(ctx, `SELECT external_lead_id FROM conversations WHERE id=$1`, conv).Scan(&lead)
	if lead == nil || *lead != 7700001 {
		t.Errorf("depois do cancelamento, o card da conversa = %v", lead)
	}
	if r := s.registrosDaVenda(conv); len(r) != 2 || !strings.Contains(r[1], "cancelada") {
		t.Errorf("registros na conversa = %q", r)
	}
}

func TestIntegracoes_VendaLevaOCardQueJaExistiaSoParaFrente(t *testing.T) {
	for _, c := range []struct {
		nome       string
		etapaAtual int64
		move       bool
	}{
		{"card antes da etapa da venda anda", 501, true},
		{"card depois da etapa da venda fica", 503, false},
	} {
		t.Run(c.nome, func(t *testing.T) {
			s := novaSuite(t, comIntegracao(), comHTTP(), comKommo(cenarioKommo{
				ContatoID: 880001,
				Leads:     []leadDeTeste{{ID: 9001, CriadoUnix: 1700000000, EtapaExterna: c.etapaAtual, FunilExterno: 50, ContatoID: 880001}},
			}))
			ctx := context.Background()
			s.mercadoLivreConectado()
			etapas := s.funilDeVendas(true)
			s.vendaViraLead(etapas.venda)

			// O comprador perguntou antes, e a conversa já tem card.
			s.entregar(s.pergunta("111", "Tem escritura?", "987654321"))
			conv := s.conversaDoComprador("987654321")
			mustExec(t, s.DB, `UPDATE conversations SET external_lead_id=9001 WHERE id=$1`, conv)

			s.entregar(s.venda("paid"))
			if n := len(s.Kommo.Em("/api/v4/leads/complex")); n != 0 {
				t.Errorf("a conversa já tinha card e a venda criou outro (%d)", n)
			}
			if n := len(s.Kommo.Em("/api/v4/leads/9001/notes")); n != 1 {
				t.Errorf("notas no card existente = %d, queria 1", n)
			}
			m := s.mudancasDeEtapa("9001")
			if c.move && (len(m) != 1 || !strings.Contains(m[0], `"status_id":502`)) {
				t.Errorf("movimentos = %v; queria levar o card à etapa 502", m)
			}
			if !c.move && len(m) != 0 {
				t.Errorf("o card retrocedeu: %v", m)
			}
			var nome string
			_ = s.DB.QueryRow(ctx, `SELECT name FROM conversations WHERE id=$1`, conv).Scan(&nome)
			if nome != "João Batista" {
				t.Errorf("nome = %q; o nome real da venda não tomou o lugar do apelido", nome)
			}
		})
	}
}

func TestIntegracoes_VendaQueJaNasceCanceladaNaoAbreCard(t *testing.T) {
	s := novaSuite(t, comIntegracao(), comHTTP(), comKommo(cenarioKommo{}))
	ctx := context.Background()
	s.mercadoLivreConectado()
	etapas := s.funilDeVendas(true)
	s.vendaViraLead(etapas.venda)

	s.entregar(s.venda("cancelled"))
	conv := s.conversaDoComprador("987654321")
	var lead *int64
	_ = s.DB.QueryRow(ctx, `SELECT external_lead_id FROM conversations WHERE id=$1`, conv).Scan(&lead)
	if lead != nil || len(s.Kommo.Em("/api/v4/leads/complex")) != 0 {
		t.Errorf("a venda cancelada abriu card: %v", lead)
	}
	if r := s.registrosDaVenda(conv); len(r) != 1 || !strings.Contains(r[0], "cancelada") {
		t.Errorf("registros na conversa = %q", r)
	}
}

func TestIntegracoes_VendaSemKommoMoveAConversa(t *testing.T) {
	s := novaSuite(t, comIntegracao(), comHTTP())
	ctx := context.Background()
	s.mercadoLivreConectado()
	etapas := s.funilDeVendas(false)
	s.vendaViraLead(etapas.venda)

	s.entregar(s.venda("paid"))
	conv := s.conversaDoComprador("987654321")
	var lead *int64
	var etapa string
	_ = s.DB.QueryRow(ctx, `SELECT external_lead_id, stage FROM conversations WHERE id=$1`, conv).Scan(&lead, &etapa)
	if lead != nil || etapa != "Venda Mercado Livre" {
		t.Errorf("sem Kommo: card %v, etapa %q; queria a conversa na etapa da venda", lead, etapa)
	}
}

func TestIntegracoes_VendaComOInterruptorDesligadoNaoEntra(t *testing.T) {
	s := novaSuite(t, comIntegracao(), comHTTP(), comKommo(cenarioKommo{}))
	ctx := context.Background()
	s.mercadoLivreConectado()

	s.entregar(s.venda("paid"))
	var n int
	_ = s.DB.QueryRow(ctx, `SELECT count(*) FROM conversations WHERE account_id=$1 AND canal='mercadolivre'`, s.ContaID).Scan(&n)
	if n != 0 || len(s.Kommo.Todas()) != 0 {
		t.Errorf("com a venda desligada: %d conversas, %d chamadas ao CRM", n, len(s.Kommo.Todas()))
	}
}
