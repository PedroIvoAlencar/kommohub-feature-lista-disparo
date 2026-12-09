// Package ritmo decide quando um número de WhatsApp pode fazer o próximo envio
// automático.
//
// Por que existe: cadência e automação mandavam tudo o que vencia de uma vez,
// em laço. Um número que dispara dezenas de mensagens em segundos é o padrão
// que mais gera bloqueio e denúncia, e o que o WhatsApp restringe primeiro. A
// fila por número (handlers/envio_automatico.go) pergunta aqui, a cada vez, se
// e quando pode enviar.
//
// Os números padrão partem dos limites que a Meta publica para a API oficial:
// nunca menos de 6 s para a mesma pessoa (131056) e um primeiro degrau de 250
// pessoas por dia. Espaçar reduz volume e denúncias; não torna permitido o
// envio em massa pelo WhatsApp comum — isso a tela diz com todas as letras.
//
// Tudo aqui é puro: o relógio e o sorteio entram por parâmetro, e é assim que
// os testes provam o espaçamento sem esperar de verdade.
package ritmo

import (
	"errors"
	"fmt"
	"time"
)

// MinimoOficial é o espaçamento que a Meta exige entre duas mensagens para a
// mesma pessoa. O intervalo entre envios de um número nunca fica abaixo disso,
// o que garante a regra para qualquer destinatário.
const MinimoOficial = 6 * time.Second

// IntervaloMinimoPermitido é o menor intervalo que a conta pode configurar.
const IntervaloMinimoPermitido = 20 * time.Second

// Config é o ritmo de um número.
type Config struct {
	IntervaloMin time.Duration
	IntervaloMax time.Duration
	TetoPorHora  int
	TetoPorDia   int
	// Janela das mensagens proativas, em minutos desde a meia-noite no fuso
	// da conta: [JanelaInicio, JanelaFim).
	JanelaInicio int
	JanelaFim    int
	// Dias em que a janela abre, indexado por time.Weekday.
	Dias [7]bool
	Fuso *time.Location
}

// Padrao é o ritmo de quem nunca configurou: de 60 a 180 s entre envios, 30
// por hora, 200 por dia (abaixo do primeiro degrau oficial), proativas das 08h
// às 20h de segunda a sábado.
func Padrao(fuso *time.Location) Config {
	if fuso == nil {
		fuso = time.UTC
	}
	return Config{
		IntervaloMin: 60 * time.Second,
		IntervaloMax: 180 * time.Second,
		TetoPorHora:  30,
		TetoPorDia:   200,
		JanelaInicio: 8 * 60,
		JanelaFim:    20 * 60,
		Dias: [7]bool{
			time.Monday: true, time.Tuesday: true, time.Wednesday: true,
			time.Thursday: true, time.Friday: true, time.Saturday: true,
		},
		Fuso: fuso,
	}
}

// Validar recusa o ritmo que não faz sentido ou que tiraria o freio. A
// mensagem é a que a tela mostra.
func (c Config) Validar() error {
	switch {
	case c.IntervaloMin < IntervaloMinimoPermitido:
		return fmt.Errorf("o intervalo mínimo entre envios é de %d segundos", int(IntervaloMinimoPermitido.Seconds()))
	case c.IntervaloMax < c.IntervaloMin:
		return errors.New("o intervalo máximo não pode ser menor que o mínimo")
	case c.TetoPorHora < 1 || c.TetoPorDia < 1:
		return errors.New("os tetos por hora e por dia precisam ser de pelo menos 1 envio")
	case c.TetoPorHora > c.TetoPorDia:
		return errors.New("o teto por hora não pode passar do teto por dia")
	case c.JanelaInicio < 0 || c.JanelaFim > 24*60 || c.JanelaInicio >= c.JanelaFim:
		return errors.New("a janela de horário precisa começar antes de terminar, dentro do dia")
	}
	for _, d := range c.Dias {
		if d {
			return nil
		}
	}
	return errors.New("escolha ao menos um dia da semana para as mensagens proativas")
}

// Motivo diz por que o número ainda não pode enviar. Vazio: pode agora.
type Motivo string

const (
	Livre         Motivo = ""
	PorIntervalo  Motivo = "intervalo"
	PorJanela     Motivo = "janela"
	PorTetoDaHora Motivo = "teto_hora"
	PorTetoDoDia  Motivo = "teto_dia"
	PorPausa      Motivo = "pausado"
)

// Estado é o que o número já fez.
type Estado struct {
	// ProximoEnvio é o fim do intervalo sorteado no último envio.
	ProximoEnvio time.Time
	// PausadoAte segura o número (falhas seguidas, desconexão). Zero: não.
	PausadoAte time.Time
	// Envios são os instantes dos envios das últimas 24 horas, em qualquer ordem.
	Envios []time.Time
}

// Liberado responde quando o número pode fazer o próximo envio e, se não é
// agora, por quê. Vale o maior dos impedimentos — o motivo devolvido é o do
// que termina por último, que é o que a pessoa precisa saber.
//
// A janela de horário só vale para mensagem proativa: responder quem escreveu
// nas últimas 24 horas não espera o dia seguinte.
func Liberado(agora time.Time, e Estado, c Config, proativa bool) (time.Time, Motivo) {
	quando, motivo := agora, Livre
	considerar := func(t time.Time, m Motivo) {
		if t.After(quando) {
			quando, motivo = t, m
		}
	}
	considerar(e.ProximoEnvio, PorIntervalo)
	considerar(e.PausadoAte, PorPausa)
	considerar(liberaTeto(agora, e.Envios, time.Hour, c.TetoPorHora), PorTetoDaHora)
	considerar(liberaTeto(agora, e.Envios, 24*time.Hour, c.TetoPorDia), PorTetoDoDia)
	if proativa {
		// A janela é conferida no instante em que os outros impedimentos já
		// terminaram: esperar o intervalo e cair às 20h01 é esperar a janela.
		considerar(proximaAbertura(quando, c), PorJanela)
	}
	return quando, motivo
}

// liberaTeto é o instante em que o teto da janela móvel volta a ter vaga: o
// envio mais antigo que ainda conta sai da janela.
func liberaTeto(agora time.Time, envios []time.Time, janela time.Duration, teto int) time.Time {
	var dentro []time.Time
	for _, t := range envios {
		if t.After(agora.Add(-janela)) && !t.After(agora) {
			dentro = append(dentro, t)
		}
	}
	if len(dentro) < teto {
		return time.Time{}
	}
	// O que precisa sair para abrir vaga é o (len-teto+1)-ésimo mais antigo.
	ordenar(dentro)
	return dentro[len(dentro)-teto].Add(janela)
}

func ordenar(ts []time.Time) {
	for i := 1; i < len(ts); i++ {
		for j := i; j > 0 && ts[j].Before(ts[j-1]); j-- {
			ts[j], ts[j-1] = ts[j-1], ts[j]
		}
	}
}

// proximaAbertura é t, se t cai dentro da janela; senão, o próximo início de
// janela num dia permitido.
func proximaAbertura(t time.Time, c Config) time.Time {
	local := t.In(fusoOuUTC(c.Fuso))
	for dias := 0; dias <= 7; dias++ {
		dia := time.Date(local.Year(), local.Month(), local.Day()+dias, 0, 0, 0, 0, local.Location())
		if !c.Dias[dia.Weekday()] {
			continue
		}
		abre := dia.Add(time.Duration(c.JanelaInicio) * time.Minute)
		fecha := dia.Add(time.Duration(c.JanelaFim) * time.Minute)
		switch {
		case dias == 0 && !local.Before(abre) && local.Before(fecha):
			return t
		case !abre.Before(local):
			return abre
		}
	}
	return t // sem dia permitido: Validar já recusa essa configuração
}

func fusoOuUTC(l *time.Location) *time.Location {
	if l == nil {
		return time.UTC
	}
	return l
}

// Sorteio devolve um inteiro em [0, n). Em produção, math/rand; nos testes,
// uma sequência fixa.
type Sorteio func(n int64) int64

// Intervalo sorteia o espaço até o próximo envio, uniforme entre o mínimo e o
// máximo da configuração, e nunca abaixo do mínimo oficial por destinatário.
// Um ritmo fixo concentra os envios em rajadas iguais (e todos os números
// da plataforma no mesmo segundo); variar espalha a carga no tempo.
func Intervalo(c Config, sortear Sorteio) time.Duration {
	faixa := int64(c.IntervaloMax - c.IntervaloMin)
	d := c.IntervaloMin
	if faixa > 0 {
		d += time.Duration(sortear(faixa + 1))
	}
	if d < MinimoOficial {
		d = MinimoOficial
	}
	return d
}
