package ritmo

import (
	"testing"
	"time"
)

var saoPaulo = func() *time.Location {
	l, err := time.LoadLocation("America/Sao_Paulo")
	if err != nil {
		panic(err)
	}
	return l
}()

// quinta, 24/09/2026, no fuso da conta.
func as(h, m int) time.Time { return time.Date(2026, 9, 24, h, m, 0, 0, saoPaulo) }

func sequencia(valores ...int64) Sorteio {
	i := 0
	return func(n int64) int64 {
		v := valores[i%len(valores)] % n
		i++
		return v
	}
}

func TestIntervaloFicaNaFaixaEVaria(t *testing.T) {
	c := Padrao(saoPaulo)
	sortear := sequencia(0, int64(40*time.Second), int64(120*time.Second), int64(999*time.Hour))
	vistos := map[time.Duration]bool{}
	for range 8 {
		d := Intervalo(c, sortear)
		if d < c.IntervaloMin || d > c.IntervaloMax {
			t.Fatalf("intervalo %s fora de [%s, %s]", d, c.IntervaloMin, c.IntervaloMax)
		}
		vistos[d] = true
	}
	if len(vistos) < 3 {
		t.Errorf("o sorteio não variou o intervalo: %v", vistos)
	}
}

func TestIntervaloNuncaAbaixoDoMinimoOficial(t *testing.T) {
	// Mesmo configurado errado (Validar recusaria), o envio nunca sai com menos
	// de 6 s — a regra da Meta para a mesma pessoa.
	c := Config{IntervaloMin: time.Second, IntervaloMax: 2 * time.Second}
	if d := Intervalo(c, sequencia(0)); d < MinimoOficial {
		t.Errorf("intervalo %s abaixo do mínimo oficial", d)
	}
}

func TestLiberadoRespeitaOIntervaloSorteado(t *testing.T) {
	c := Padrao(saoPaulo)
	agora := as(10, 0)
	e := Estado{ProximoEnvio: agora.Add(90 * time.Second)}
	quando, motivo := Liberado(agora, e, c, true)
	if !quando.Equal(agora.Add(90*time.Second)) || motivo != PorIntervalo {
		t.Errorf("= %s %q; queria o fim do intervalo", quando, motivo)
	}
	if quando, motivo := Liberado(agora.Add(2*time.Minute), e, c, true); motivo != Livre || !quando.Equal(agora.Add(2*time.Minute)) {
		t.Errorf("depois do intervalo = %s %q; queria livre agora", quando, motivo)
	}
}

func TestJanelaSoValeParaProativa(t *testing.T) {
	c := Padrao(saoPaulo)
	noite := as(21, 30) // quinta, depois das 20h
	quando, motivo := Liberado(noite, Estado{}, c, true)
	if motivo != PorJanela || !quando.Equal(time.Date(2026, 9, 25, 8, 0, 0, 0, saoPaulo)) {
		t.Errorf("proativa às 21h30 = %s %q; queria sexta 08h", quando, motivo)
	}
	if _, motivo := Liberado(noite, Estado{}, c, false); motivo != Livre {
		t.Errorf("resposta a quem escreveu às 21h30 = %q; queria livre", motivo)
	}
	// Sábado à noite pula o domingo (fora dos dias padrão).
	sabado := time.Date(2026, 9, 26, 22, 0, 0, 0, saoPaulo)
	if quando, _ := Liberado(sabado, Estado{}, c, true); !quando.Equal(time.Date(2026, 9, 28, 8, 0, 0, 0, saoPaulo)) {
		t.Errorf("sábado 22h = %s; queria segunda 08h", quando)
	}
	// Madrugada do mesmo dia abre às 08h do próprio dia.
	if quando, _ := Liberado(as(6, 10), Estado{}, c, true); !quando.Equal(as(8, 0)) {
		t.Errorf("06h10 = %s; queria 08h do mesmo dia", quando)
	}
}

func TestIntervaloQueTerminaForaDaJanelaEsperaAJanela(t *testing.T) {
	c := Padrao(saoPaulo)
	agora := as(19, 58)
	e := Estado{ProximoEnvio: as(20, 1)}
	quando, motivo := Liberado(agora, e, c, true)
	if motivo != PorJanela || !quando.Equal(time.Date(2026, 9, 25, 8, 0, 0, 0, saoPaulo)) {
		t.Errorf("= %s %q; queria a janela de sexta", quando, motivo)
	}
}

func TestTetos(t *testing.T) {
	c := Padrao(saoPaulo)
	c.TetoPorHora, c.TetoPorDia = 3, 5
	agora := as(12, 0)
	hora := []time.Time{as(11, 10), as(11, 30), as(11, 50)}
	quando, motivo := Liberado(agora, Estado{Envios: hora}, c, false)
	if motivo != PorTetoDaHora || !quando.Equal(as(12, 10)) {
		t.Errorf("teto da hora = %s %q; queria 12h10 (sai o das 11h10)", quando, motivo)
	}
	dia := append([]time.Time{as(1, 0), as(2, 0)}, hora...)
	quando, motivo = Liberado(agora, Estado{Envios: dia}, c, false)
	if motivo != PorTetoDoDia || !quando.Equal(time.Date(2026, 9, 25, 1, 0, 0, 0, saoPaulo)) {
		t.Errorf("teto do dia = %s %q; queria 24h depois do mais antigo", quando, motivo)
	}
	// Envio de ontem não conta.
	if _, motivo := Liberado(agora, Estado{Envios: []time.Time{as(11, 50).Add(-25 * time.Hour)}}, c, false); motivo != Livre {
		t.Errorf("envio de mais de 24h contou: %q", motivo)
	}
}

func TestPausaVenceTudo(t *testing.T) {
	c := Padrao(saoPaulo)
	agora := as(10, 0)
	quando, motivo := Liberado(agora, Estado{PausadoAte: agora.Add(30 * time.Minute), ProximoEnvio: agora.Add(time.Minute)}, c, false)
	if motivo != PorPausa || !quando.Equal(agora.Add(30*time.Minute)) {
		t.Errorf("= %s %q; queria o fim da pausa", quando, motivo)
	}
}

func TestValidar(t *testing.T) {
	if err := Padrao(saoPaulo).Validar(); err != nil {
		t.Fatalf("o padrão tem de ser válido: %v", err)
	}
	quebra := func(f func(*Config)) error {
		c := Padrao(saoPaulo)
		f(&c)
		return c.Validar()
	}
	casos := map[string]func(*Config){
		"intervalo curto demais":  func(c *Config) { c.IntervaloMin = 5 * time.Second },
		"máximo menor que mínimo": func(c *Config) { c.IntervaloMax = c.IntervaloMin - time.Second },
		"teto zero":               func(c *Config) { c.TetoPorHora = 0 },
		"hora maior que dia":      func(c *Config) { c.TetoPorHora = c.TetoPorDia + 1 },
		"janela invertida":        func(c *Config) { c.JanelaInicio, c.JanelaFim = 20*60, 8*60 },
		"nenhum dia":              func(c *Config) { c.Dias = [7]bool{} },
	}
	for nome, f := range casos {
		if quebra(f) == nil {
			t.Errorf("%s: Validar aceitou", nome)
		}
	}
}
