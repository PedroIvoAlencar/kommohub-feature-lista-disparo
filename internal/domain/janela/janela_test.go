package janela

import (
	"strings"
	"testing"
	"time"
)

func TestWhatsAppNaoTemJanela(t *testing.T) {
	agora := time.Date(2030, 1, 10, 10, 0, 0, 0, time.UTC)
	for _, ultima := range []time.Time{{}, agora.Add(-30 * 24 * time.Hour)} {
		for _, humano := range []bool{false, true} {
			r := Pode(WhatsApp, ultima, humano, agora)
			if !r.Pode || r.TagHumana || !r.FechaEm.IsZero() {
				t.Errorf("WhatsApp (última %v, humano %v) = %+v; queria livre, sem marca e sem prazo", ultima, humano, r)
			}
		}
	}
	if a, h := Fechamentos(WhatsApp, agora); !a.IsZero() || !h.IsZero() {
		t.Errorf("WhatsApp não tem fechamento: %v %v", a, h)
	}
}

func TestInstagramNaoIniciaConversa(t *testing.T) {
	agora := time.Date(2030, 1, 10, 10, 0, 0, 0, time.UTC)
	for _, humano := range []bool{false, true} {
		if r := Pode(Instagram, time.Time{}, humano, agora); r.Pode || !strings.Contains(r.Motivo, "não inicia conversa") {
			t.Errorf("lead que nunca escreveu (humano %v) = %+v", humano, r)
		}
	}
}

func TestInstagramJanelaDe24HorasE7Dias(t *testing.T) {
	ultima := time.Date(2030, 1, 10, 10, 0, 0, 0, time.UTC)
	casos := []struct {
		nome      string
		depois    time.Duration
		humano    bool
		pode, tag bool
		fecha     time.Duration
		motivo    string
	}{
		{"automática logo depois", time.Minute, false, true, false, Automatica, ""},
		{"automática no último segundo", Automatica - time.Second, false, true, false, Automatica, ""},
		{"automática às 24h exatas", Automatica, false, false, false, Automatica, "janela de 24 horas"},
		{"automática no dia seguinte", 30 * time.Hour, false, false, false, Automatica, "janela de 24 horas"},
		{"humana dentro das 24h vai sem marca", 2 * time.Hour, true, true, false, Automatica, ""},
		{"humana às 24h exatas leva a marca", Automatica, true, true, true, Humana, ""},
		{"humana no sexto dia leva a marca", 6 * 24 * time.Hour, true, true, true, Humana, ""},
		{"humana no último segundo", Humana - time.Second, true, true, true, Humana, ""},
		{"humana aos 7 dias exatos", Humana, true, false, false, Humana, "7 dias"},
	}
	for _, c := range casos {
		r := Pode(Instagram, ultima, c.humano, ultima.Add(c.depois))
		if r.Pode != c.pode || r.TagHumana != c.tag || !r.FechaEm.Equal(ultima.Add(c.fecha)) {
			t.Errorf("%s = %+v; queria pode=%v marca=%v fecha em +%s", c.nome, r, c.pode, c.tag, c.fecha)
		}
		if c.motivo == "" && r.Motivo != "" || c.motivo != "" && !strings.Contains(r.Motivo, c.motivo) {
			t.Errorf("%s: motivo %q, queria conter %q", c.nome, r.Motivo, c.motivo)
		}
	}
	a, h := Fechamentos(Instagram, ultima)
	if !a.Equal(ultima.Add(24*time.Hour)) || !h.Equal(ultima.Add(7*24*time.Hour)) {
		t.Errorf("fechamentos = %v, %v", a, h)
	}
}
