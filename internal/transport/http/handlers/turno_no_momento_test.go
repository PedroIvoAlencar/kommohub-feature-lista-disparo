package handlers

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
)

// O turno visto de um instante do passado: é o que a banca de modelos usa para
// perguntar a cada candidato "o que você responderia AQUI?". Se o corte vazar,
// o candidato responde sabendo o que o lead só disse depois — e a banca mede
// clarividência, não inteligência.

// cenaNoPassado semeia uma conversa com três falas espaçadas e, na ficha e no
// resumo, coisas ditas ANTES e DEPOIS do momento de corte.
func cenaNoPassado(t *testing.T, s *suite) (conv uuid.UUID, corte time.Time) {
	t.Helper()
	mustExec(t, s.DB, `UPDATE accounts SET name='Sonhar Colchões' WHERE id=$1`, s.ContaID)
	mustExec(t, s.DB, `INSERT INTO ai_agents (account_id, model, system_prompt) VALUES ($1,'gpt-4o-mini','Atenda bem.')`, s.ContaID)

	conv = uuid.New()
	mustExec(t, s.DB, `INSERT INTO conversations (id, account_id, name, phone) VALUES ($1,$2,'Marina Alves','5583911170001')`, conv, s.ContaID)

	corte = time.Date(2026, 9, 10, 15, 0, 0, 0, time.UTC)
	antes, depois := corte.Add(-2*time.Hour), corte.Add(2*time.Hour)
	for _, m := range []struct {
		quando       time.Time
		autor, texto string
	}{
		{antes, "lead", "tem colchão casal?"},
		{corte, "ai", "Temos sim! Qual cidade?"}, // a resposta que o candidato vai reescrever
		{depois, "lead", "moro em Cabedelo, fechado"},
	} {
		direcao := "in"
		if m.autor == "ai" {
			direcao = "out"
		}
		mustExec(t, s.DB, `INSERT INTO messages (account_id, conversation_id, direction, author, type, body, created_at)
			VALUES ($1,$2,$3,$4,'text',$5,$6)`, s.ContaID, conv, direcao, m.autor, m.texto, m.quando)
	}

	tamanho, cidade := uuid.New(), uuid.New()
	mustExec(t, s.DB, `INSERT INTO custom_fields (id, account_id, entity, name, field_type, ai_fill_enabled, sort) VALUES
		($1,$2,'lead','Tamanho','text',true,1), ($3,$2,'lead','Cidade de entrega','text',true,2)`, tamanho, s.ContaID, cidade)
	mustExec(t, s.DB, `INSERT INTO custom_field_values (account_id, conversation_id, field_id, value, filled_by, updated_at)
		VALUES ($1,$2,$3,'casal','ai',$4), ($1,$2,$5,'Cabedelo','ai',$6)`, s.ContaID, conv, tamanho, antes, cidade, depois)
	mustExec(t, s.DB, `INSERT INTO summaries (account_id, conversation_id, lead_label, intent, objections, next_steps, sentiment, created_at)
		VALUES ($1,$2,'Marina','fechou a compra','nenhuma','entregar','pos',$3)`, s.ContaID, conv, depois)
	return conv, corte
}

func TestHistoricoAteOMomento(t *testing.T) {
	s := novaSuite(t)
	conv, corte := cenaNoPassado(t, s)

	falas := s.Srv.historicoAte(context.Background(), s.ContaID, conv, &corte)
	if len(falas) != 1 || falas[0].Texto != "tem colchão casal?" {
		t.Fatalf("histórico no momento = %+v, queria só a fala anterior ao corte", falas)
	}

	// Sem corte é o turno de produção: tudo.
	if todas := s.Srv.historicoParaLLM(context.Background(), s.ContaID, conv); len(todas) != 3 {
		t.Errorf("sem corte vieram %d falas, queria 3", len(todas))
	}
}

func TestContextoDoMomentoNaoSabeOFuturo(t *testing.T) {
	s := novaSuite(t)
	ctx := context.Background()
	conv, corte := cenaNoPassado(t, s)

	agente, err := s.Srv.q().BuscarAgenteV1(ctx, s.ContaID)
	if err != nil {
		t.Fatal(err)
	}
	c, err := s.Srv.q().BuscarConversaV1(ctx, dbv1.BuscarConversaV1Params{ID: conv, AccountID: s.ContaID})
	if err != nil {
		t.Fatal(err)
	}
	req, _ := s.Srv.montarRequisicaoDoTurno(ctx, s.ContaID, agente, c, false,
		momentoDoTurno{Agora: corte, Ate: corte}, s.Srv.historicoAte(ctx, s.ContaID, conv, &corte))

	final := req.ContextoFinal
	if !strings.Contains(final, "10/09/2026") {
		t.Errorf("o relógio do modelo não é o do momento:\n%s", final)
	}
	if !strings.Contains(final, "casal") {
		t.Errorf("o que o lead já tinha dito sumiu:\n%s", final)
	}
	for _, futuro := range []string{"Cabedelo", "fechou a compra"} {
		if strings.Contains(final, futuro) {
			t.Errorf("o contexto do momento sabe o futuro (%q):\n%s", futuro, final)
		}
	}
	// A cidade que ainda não tinha sido dita volta a ser pendência.
	if !strings.Contains(final, "Ainda falta descobrir: Cidade de entrega") {
		t.Errorf("a cidade devia estar pendente no momento:\n%s", final)
	}

	// No turno de produção (sem corte) a ficha inteira e o resumo aparecem.
	req, _ = s.Srv.montarRequisicaoDoTurno(ctx, s.ContaID, agente, c, false,
		momentoDoTurno{Agora: time.Now()}, nil)
	for _, agora := range []string{"Cabedelo", "fechou a compra"} {
		if !strings.Contains(req.ContextoFinal, agora) {
			t.Errorf("sem corte, o contexto perdeu %q:\n%s", agora, req.ContextoFinal)
		}
	}
}

// Os links que o lead já recebeu, vistos de um instante. Quatro envios em
// volta do corte: A antes, B EXATAMENTE no corte (a resposta que a banca está
// reencenando), C depois e D escrito pelo próprio lead. No momento, só A é
// "já recebido": B é o link que o candidato está sendo testado para mandar, C
// ainda não aconteceu e D nunca saiu de nós. Sem corte (o turno de produção)
// são A, B e C — o que saiu, de quem quer que tenha saído — e nunca D.
func TestLinksEnviadosRespeitamOCorteDoMomento(t *testing.T) {
	s := novaSuite(t)
	ctx := context.Background()
	conv := uuid.New()
	mustExec(t, s.DB, `INSERT INTO conversations (id, account_id, name, phone) VALUES ($1,$2,'Karol','5583911170002')`, conv, s.ContaID)

	corte := time.Date(2026, 9, 23, 15, 27, 8, 0, time.UTC)
	for _, m := range []struct {
		quando            time.Time
		direcao, autor, t string
	}{
		{corte.Add(-time.Hour), "out", "ai", "Link e detalhes: https://loja.com/p/a"},
		{corte.Add(-30 * time.Minute), "out", "human", "[atendente manda o catálogo] www.loja.com/catalogo"},
		{corte, "out", "ai", "Link e detalhes: https://loja.com/p/b"},
		{corte.Add(time.Hour), "out", "ai", "Olha este: https://loja.com/p/c"},
		{corte.Add(-45 * time.Minute), "in", "lead", "vi este aqui https://loja.com/p/d"},
	} {
		mustExec(t, s.DB, `INSERT INTO messages (account_id, conversation_id, direction, author, type, body, created_at)
			VALUES ($1,$2,$3,$4,'text',$5,$6)`, s.ContaID, conv, m.direcao, m.autor, m.t, m.quando)
	}

	noMomento := strings.Join(s.Srv.linksJaEnviados(ctx, s.ContaID, conv, corte), " ")
	if noMomento != "https://loja.com/p/a www.loja.com/catalogo" {
		t.Errorf("no momento = %q, queria só o que saiu ANTES do corte (A e o do atendente)", noMomento)
	}

	agora := strings.Join(s.Srv.linksJaEnviados(ctx, s.ContaID, conv, time.Time{}), " ")
	if agora != "https://loja.com/p/a www.loja.com/catalogo https://loja.com/p/b https://loja.com/p/c" {
		t.Errorf("sem corte = %q, queria tudo que saiu, na ordem de envio, sem o link do lead", agora)
	}
}
