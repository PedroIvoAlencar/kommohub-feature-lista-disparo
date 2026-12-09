package agent

import (
	"errors"
	"testing"
	"time"
)

func expedienteComercial() Expediente {
	sp, err := time.LoadLocation("America/Sao_Paulo")
	if err != nil {
		sp = time.UTC
	}
	return Expediente{
		Inicio: 8 * time.Hour,
		Fim:    19 * time.Hour,
		Dias: []time.Weekday{
			time.Monday, time.Tuesday, time.Wednesday, time.Thursday, time.Friday,
		},
		Fuso: sp,
	}
}

func em(t *testing.T, valor string) time.Time {
	t.Helper()
	sp, err := time.LoadLocation("America/Sao_Paulo")
	if err != nil {
		sp = time.UTC
	}
	parsed, err := time.ParseInLocation("2006-01-02 15:04", valor, sp)
	if err != nil {
		t.Fatalf("data de teste inválida %q: %v", valor, err)
	}
	return parsed
}

func TestExpedienteAberto(t *testing.T) {
	e := expedienteComercial()

	casos := []struct {
		quando string
		aberto bool
		nota   string
	}{
		{"2026-08-06 12:00", true, "quinta ao meio-dia"},
		{"2026-08-06 08:00", true, "exatamente na abertura"},
		{"2026-08-06 18:59", true, "um minuto antes de fechar"},
		{"2026-08-06 19:00", false, "exatamente no fechamento — já fechado"},
		{"2026-08-06 07:59", false, "um minuto antes de abrir"},
		{"2026-08-06 23:30", false, "madrugada"},
		{"2026-08-08 12:00", false, "sábado ao meio-dia"},
		{"2026-08-09 12:00", false, "domingo ao meio-dia"},
	}

	for _, c := range casos {
		t.Run(c.nota, func(t *testing.T) {
			if got := e.Aberto(em(t, c.quando)); got != c.aberto {
				t.Errorf("Aberto(%s) = %v, esperava %v", c.quando, got, c.aberto)
			}
		})
	}
}

func TestProximaAbertura(t *testing.T) {
	e := expedienteComercial()

	casos := []struct {
		quando   string
		esperado string
		nota     string
	}{
		{"2026-08-06 06:00", "2026-08-06 08:00", "de madrugada, abre no mesmo dia"},
		{"2026-08-06 20:00", "2026-08-07 08:00", "depois de fechar, abre no dia seguinte"},
		{"2026-08-07 20:00", "2026-08-10 08:00", "sexta à noite pula o fim de semana"},
		{"2026-08-08 10:00", "2026-08-10 08:00", "sábado espera até segunda"},
		{"2026-08-09 10:00", "2026-08-10 08:00", "domingo espera até segunda"},
	}

	for _, c := range casos {
		t.Run(c.nota, func(t *testing.T) {
			got := e.ProximaAbertura(em(t, c.quando))
			want := em(t, c.esperado)

			if !got.Equal(want) {
				t.Errorf("ProximaAbertura(%s) = %s, esperava %s",
					c.quando, got.Format("2006-01-02 15:04 MST"), want.Format("2006-01-02 15:04 MST"))
			}
		})
	}
}

// Dentro do expediente, a próxima abertura é o dia seguinte — quem chama só
// pergunta isso quando já sabe que está fechado, mas a função não pode devolver
// um horário no passado em nenhum caso.
func TestProximaAberturaNuncaVoltaNoTempo(t *testing.T) {
	e := expedienteComercial()

	for _, quando := range []string{
		"2026-08-06 06:00", "2026-08-06 12:00", "2026-08-06 20:00",
		"2026-08-08 03:00", "2026-08-09 23:59",
	} {
		agora := em(t, quando)
		if got := e.ProximaAbertura(agora); got.Before(agora) {
			t.Errorf("ProximaAbertura(%s) devolveu %s, que está no passado",
				quando, got.Format("2006-01-02 15:04"))
		}
	}
}

func TestExpedienteSemDiasNaoTravaEmLoop(t *testing.T) {
	e := Expediente{Inicio: 8 * time.Hour, Fim: 19 * time.Hour, Fuso: time.UTC}

	agora := em(t, "2026-08-06 12:00")
	if e.Aberto(agora) {
		t.Error("expediente sem dias configurados não deveria estar aberto")
	}
	if got := e.ProximaAbertura(agora); !got.Equal(agora) {
		t.Errorf("sem dias, ProximaAbertura deveria devolver o próprio instante, veio %s", got)
	}
}

// ---------------------------------------------------------------- guardas

func TestGuardasLiberamQuandoTudoOk(t *testing.T) {
	g := Guardas{
		AgenteAtivo:       true,
		DentroDoHorario:   true,
		DentroDoOrcamento: true,
		PassaNoFiltro:     true,
	}
	if err := g.Bloqueio(); err != nil {
		t.Fatalf("esperava passagem livre, bloqueou com %v", err)
	}
}

func TestGuardasBloqueiamPeloMotivoCerto(t *testing.T) {
	ok := Guardas{
		AgenteAtivo:       true,
		DentroDoHorario:   true,
		DentroDoOrcamento: true,
		PassaNoFiltro:     true,
	}

	casos := []struct {
		nota     string
		mutar    func(*Guardas)
		esperado error
	}{
		{"agente desligado", func(g *Guardas) { g.AgenteAtivo = false }, ErrAgenteDesligado},
		{"conversa pausada", func(g *Guardas) { g.ConversaPausada = true }, ErrConversaPausada},
		{"humano atendendo", func(g *Guardas) { g.AtendimentoHumano = true }, ErrAtendimentoHumano},
		{"lead pediu parar", func(g *Guardas) { g.LeadPediuParar = true }, ErrOptOut},
		{"fora do filtro", func(g *Guardas) { g.PassaNoFiltro = false }, ErrForaDoFiltro},
		{"sem orçamento", func(g *Guardas) { g.DentroDoOrcamento = false }, ErrOrcamentoExcedido},
		{"fora do horário", func(g *Guardas) { g.DentroDoHorario = false }, ErrForaDoHorario},
	}

	for _, c := range casos {
		t.Run(c.nota, func(t *testing.T) {
			g := ok
			c.mutar(&g)
			if err := g.Bloqueio(); !errors.Is(err, c.esperado) {
				t.Errorf("bloqueou com %v, esperava %v", err, c.esperado)
			}
		})
	}
}

// A ordem importa: fora do horário é o único bloqueio que reagenda em vez de
// descartar. Se ele vencesse um opt-out, o turno de um lead que pediu para
// parar voltaria na manhã seguinte.
func TestOptOutVenceForaDoHorario(t *testing.T) {
	g := Guardas{
		AgenteAtivo:       true,
		LeadPediuParar:    true,
		DentroDoHorario:   false,
		DentroDoOrcamento: true,
		PassaNoFiltro:     true,
	}
	if err := g.Bloqueio(); !errors.Is(err, ErrOptOut) {
		t.Fatalf("bloqueou com %v, esperava ErrOptOut — o turno seria reagendado indevidamente", err)
	}
}
