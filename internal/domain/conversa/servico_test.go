package conversa

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
)

type repoFalso struct {
	conversas    []Conversa
	total        int64
	naoLidas     int64
	ultimoFiltro Filtro
	msgs         []Mensagem
}

func (r *repoFalso) Listar(_ context.Context, _ uuid.UUID, f Filtro) ([]Conversa, int64, int64, error) {
	r.ultimoFiltro = f
	return r.conversas, r.total, r.naoLidas, nil
}
func (r *repoFalso) Buscar(_ context.Context, _, id uuid.UUID) (Conversa, error) {
	for _, c := range r.conversas {
		if c.ID == id {
			return c, nil
		}
	}
	return Conversa{}, ErrNaoEncontrada
}
func (r *repoFalso) Mensagens(_ context.Context, _, _ uuid.UUID, _ *time.Time, _ int) ([]Mensagem, error) {
	return r.msgs, nil
}
func (r *repoFalso) EtapasDistintas(context.Context, uuid.UUID) ([]string, error) {
	return nil, nil
}

// autorizador controlável.
type autorizadorFalso struct{ err error }

func (a autorizadorFalso) AutorizarLeitura(context.Context, uuid.UUID, uuid.UUID) error {
	return a.err
}

func TestListarExigeAutorizacao(t *testing.T) {
	proibido := errors.New("sem acesso")
	s := NovoServico(&repoFalso{}, autorizadorFalso{err: proibido})

	if _, err := s.Listar(context.Background(), uuid.New(), uuid.New(), Filtro{}); !errors.Is(err, proibido) {
		t.Fatalf("listou sem autorização: %v", err)
	}
}

func TestListarNormalizaPaginacao(t *testing.T) {
	repo := &repoFalso{total: 100}
	s := NovoServico(repo, autorizadorFalso{})

	casos := []struct {
		pagina, porPagina          int
		esperaPagina, esperaPorPag int
	}{
		{0, 0, 1, 30},    // zeros viram os padrões
		{-5, -5, 1, 30},  // negativos também
		{2, 500, 2, 100}, // per_page acima do teto é cortado
		{3, 20, 3, 20},   // válido passa
	}
	for _, c := range casos {
		_, err := s.Listar(context.Background(), uuid.New(), uuid.New(), Filtro{Pagina: c.pagina, PorPagina: c.porPagina})
		if err != nil {
			t.Fatalf("Listar: %v", err)
		}
		if repo.ultimoFiltro.Pagina != c.esperaPagina || repo.ultimoFiltro.PorPagina != c.esperaPorPag {
			t.Errorf("(%d,%d) normalizou para (%d,%d), esperava (%d,%d)",
				c.pagina, c.porPagina, repo.ultimoFiltro.Pagina, repo.ultimoFiltro.PorPagina, c.esperaPagina, c.esperaPorPag)
		}
	}
}

// TemMais é o que o cliente usa para saber se há próxima página. Errar aqui faz
// o inbox parar cedo ou pedir uma página vazia.
func TestTemMaisCalculadoCorretamente(t *testing.T) {
	casos := []struct {
		total      int64
		pagina     int
		porPagina  int
		retornou   int
		esperaMais bool
	}{
		{100, 1, 30, 30, true},  // primeira de várias
		{100, 4, 30, 10, false}, // última, parcial
		{30, 1, 30, 30, false},  // exatamente uma página
		{0, 1, 30, 0, false},    // vazio
		{61, 2, 30, 30, true},   // meio, ainda sobra 1
	}
	for _, c := range casos {
		repo := &repoFalso{total: c.total, conversas: make([]Conversa, c.retornou)}
		s := NovoServico(repo, autorizadorFalso{})

		pag, err := s.Listar(context.Background(), uuid.New(), uuid.New(), Filtro{Pagina: c.pagina, PorPagina: c.porPagina})
		if err != nil {
			t.Fatalf("Listar: %v", err)
		}
		if pag.TemMais != c.esperaMais {
			t.Errorf("total=%d pág=%d/%d retornou=%d → TemMais=%v, esperava %v",
				c.total, c.pagina, c.porPagina, c.retornou, pag.TemMais, c.esperaMais)
		}
	}
}

func TestStatusDaConversa(t *testing.T) {
	casos := []struct {
		status  string
		pausada bool
		humano  bool
		espera  Status
	}{
		{"ia", false, false, StatusIA},
		{"", false, false, StatusIA},       // sem status é IA
		{"ia", true, false, StatusPausada}, // pausada vence o status
		{"ia", false, true, StatusHumano},  // humano vence tudo
		{"ia", true, true, StatusHumano},   // humano vence a pausa também
		{"handoff", false, false, StatusHandoff},
		{"closed", false, false, StatusEncerrada},
	}
	for _, c := range casos {
		if got := StatusDaConversa(c.status, c.pausada, c.humano); got != c.espera {
			t.Errorf("StatusDaConversa(%q,%v,%v) = %q, esperava %q", c.status, c.pausada, c.humano, got, c.espera)
		}
	}
}

func TestURLDoCard(t *testing.T) {
	if got := URLDoCard("clinica", 12345); got != "https://clinica.kommo.com/leads/detail/12345" {
		t.Errorf("URL do card = %q", got)
	}
	// Sem subdomínio ou sem lead, não há link — a conversa ainda não foi vinculada.
	if got := URLDoCard("", 12345); got != "" {
		t.Errorf("montou URL sem subdomínio: %q", got)
	}
	if got := URLDoCard("clinica", 0); got != "" {
		t.Errorf("montou URL sem lead: %q", got)
	}
}

func TestMensagensExigeAutorizacao(t *testing.T) {
	proibido := errors.New("sem acesso")
	s := NovoServico(&repoFalso{}, autorizadorFalso{err: proibido})

	if _, err := s.Mensagens(context.Background(), uuid.New(), uuid.New(), uuid.New(), nil, 30); !errors.Is(err, proibido) {
		t.Fatalf("leu mensagens sem autorização: %v", err)
	}
}

func TestFiltroDeStatusChegaNoRepo(t *testing.T) {
	repo := &repoFalso{}
	s := NovoServico(repo, autorizadorFalso{})

	_, err := s.Listar(context.Background(), uuid.New(), uuid.New(), Filtro{
		Status: []Status{StatusHandoff, StatusHumano},
		Busca:  "maria",
	})
	if err != nil {
		t.Fatalf("Listar: %v", err)
	}
	if len(repo.ultimoFiltro.Status) != 2 || repo.ultimoFiltro.Busca != "maria" {
		t.Errorf("o filtro não chegou ao repositório: %+v", repo.ultimoFiltro)
	}
}

// A paginação por cursor: TemMais é "veio um lote cheio", e o próximo cursor é
// o created_at da mensagem mais antiga do lote. Errar isso faz o scroll infinito
// parar cedo ou entrar em loop.
func TestMensagensCursor(t *testing.T) {
	base := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	tresMsgs := []Mensagem{
		{ID: uuid.New(), CriadaEm: base},
		{ID: uuid.New(), CriadaEm: base.Add(-time.Minute)},
		{ID: uuid.New(), CriadaEm: base.Add(-2 * time.Minute)}, // a mais antiga
	}

	t.Run("lote cheio tem próxima página", func(t *testing.T) {
		s := NovoServico(&repoFalso{msgs: tresMsgs}, autorizadorFalso{})
		lote, err := s.Mensagens(context.Background(), uuid.New(), uuid.New(), uuid.New(), nil, 3)
		if err != nil {
			t.Fatalf("Mensagens: %v", err)
		}
		if !lote.TemMais {
			t.Error("lote cheio deveria indicar mais páginas")
		}
		if lote.ProximoCursor == nil || !lote.ProximoCursor.Equal(tresMsgs[2].CriadaEm) {
			t.Errorf("cursor = %v, esperava o created_at da mais antiga (%v)", lote.ProximoCursor, tresMsgs[2].CriadaEm)
		}
	})

	t.Run("lote parcial é o fim", func(t *testing.T) {
		s := NovoServico(&repoFalso{msgs: tresMsgs}, autorizadorFalso{})
		lote, err := s.Mensagens(context.Background(), uuid.New(), uuid.New(), uuid.New(), nil, 30)
		if err != nil {
			t.Fatalf("Mensagens: %v", err)
		}
		if lote.TemMais {
			t.Error("lote menor que o pedido é o começo da conversa — não há mais")
		}
	})

	t.Run("conversa vazia não tem cursor", func(t *testing.T) {
		s := NovoServico(&repoFalso{}, autorizadorFalso{})
		lote, err := s.Mensagens(context.Background(), uuid.New(), uuid.New(), uuid.New(), nil, 30)
		if err != nil {
			t.Fatalf("Mensagens: %v", err)
		}
		if lote.TemMais || lote.ProximoCursor != nil {
			t.Error("conversa vazia não deveria ter próxima página nem cursor")
		}
	})
}
