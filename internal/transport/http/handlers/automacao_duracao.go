package handlers

import (
	"math"
	"strconv"
	"time"

	"github.com/agenciabs7/kommohub/api/gen"
)

// Prazo de automação escrito na unidade de quem monta a regra.
//
// Até aqui cada gatilho tinha a sua unidade congelada no contrato — `hours` no
// sem_resposta, `interval_minutes` no periódico, `offset_minutes` no agendado —
// e quem queria três dias escrevia 4320. Além de ilegível na volta, o número
// perdia a intenção de quem o escreveu.
//
// A `Duracao` do contrato guarda valor e unidade. Os campos numéricos antigos
// continuam existindo e sendo escritos como espelho, porque o acervo de regras
// da v1 está gravado neles e porque o v1 ainda lê o mesmo `trigger_desc`.
//
// As três unidades convertem exatamente para minutos, então `duracaoEmMinutos`
// não perde nada. `aplicarDuracao` existe à parte porque somar um dia não é
// sempre somar 24 horas: em fuso com horário de verão, é o calendário que manda.
// O Brasil não tem mais horário de verão, mas o código não é o lugar de assumir
// isso — `AddDate` custa o mesmo.

// Minutos de cada unidade.
const (
	minutosPorHora = 60
	minutosPorDia  = 24 * minutosPorHora
)

// minutosDaUnidade devolve quantos minutos vale uma unidade. Unidade
// desconhecida vale um minuto: um prazo absurdamente curto é visível no
// histórico de execuções, enquanto zero passaria por "sem espera".
func minutosDaUnidade(u gen.UnidadeTempo) int {
	switch u {
	case gen.Minuto:
		return 1
	case gen.Hora:
		return minutosPorHora
	case gen.Dia:
		return minutosPorDia
	default:
		return 1
	}
}

// rotuloUnidade devolve o nome da unidade no singular, para a mensagem de erro
// que o operador lê.
func rotuloUnidade(u gen.UnidadeTempo) string {
	switch u {
	case gen.Minuto:
		return "minuto"
	case gen.Hora:
		return "hora"
	case gen.Dia:
		return "dia"
	default:
		return string(u)
	}
}

// duracaoEmMinutos converte pela aproximação. Preserva o sinal.
func duracaoEmMinutos(d gen.Duracao) int {
	return d.Valor * minutosDaUnidade(d.Unidade)
}

// duracaoEmHoras converte para horas, sem arredondar — as condições comparam
// número fracionário ("faltam 1,5 hora para vencer").
func duracaoEmHoras(d gen.Duracao) float64 {
	return float64(duracaoEmMinutos(d)) / float64(minutosPorHora)
}

// duracaoEmHorasInteiras arredonda para cima, com mínimo de 1. É o espelho do
// campo `hours` do gatilho sem_resposta: 30 minutos viram 1 hora, porque zero
// ali significaria "sem espera" e a regra dispararia para todo mundo.
func duracaoEmHorasInteiras(d gen.Duracao) int {
	h := int(math.Ceil(math.Abs(duracaoEmHoras(d))))
	if h < 1 {
		return 1
	}
	return h
}

// duracaoDeHoras constrói a duração equivalente a N horas — a leitura de uma
// regra do acervo, que só tem o campo numérico antigo.
func duracaoDeHoras(h int) gen.Duracao {
	return gen.Duracao{Valor: h, Unidade: gen.Hora}
}

// duracaoDeMinutos constrói a duração equivalente a N minutos.
func duracaoDeMinutos(m int) gen.Duracao {
	return gen.Duracao{Valor: m, Unidade: gen.Minuto}
}

// duracaoLegivelDeMinutos escolhe a MAIOR unidade que divide o valor exato:
// 4320 minutos volta como "3 dias", 90 volta como "90 minutos".
//
// É assim que os passos de cadência ganham unidade sem nenhuma coluna nova. O
// passo é agendado em minutos e sempre foi — a unidade só existe para quem
// escreve e para quem lê depois. Derivar em vez de guardar tem duas
// consequências boas: os passos que já estão gravados passam a aparecer em dias
// sem backfill nenhum, e não é preciso um ALTER TABLE num banco de produção sem
// backup. E com só três unidades, todas exatas, a volta é sem ambiguidade.
func duracaoLegivelDeMinutos(m int) gen.Duracao {
	if m == 0 {
		return gen.Duracao{Valor: 0, Unidade: gen.Minuto}
	}
	for _, u := range []gen.UnidadeTempo{gen.Dia, gen.Hora} {
		passo := minutosDaUnidade(u)
		if m%passo == 0 {
			return gen.Duracao{Valor: m / passo, Unidade: u}
		}
	}
	return gen.Duracao{Valor: m, Unidade: gen.Minuto}
}

// rotuloDuracao escreve a duração como o operador diria: "3 dias", "1 hora".
func rotuloDuracao(d gen.Duracao) string {
	n := d.Valor
	if n < 0 {
		n = -n
	}
	rotulo := rotuloUnidade(d.Unidade)
	if n != 1 {
		rotulo += "s"
	}
	return strconv.Itoa(d.Valor) + " " + rotulo
}

// inverterDuracao troca o sinal. As janelas do tick olham para trás a partir de
// agora, então precisam do simétrico do prazo configurado.
func inverterDuracao(d gen.Duracao) gen.Duracao {
	return gen.Duracao{Valor: -d.Valor, Unidade: d.Unidade}
}

// aplicarDuracao soma a duração ao instante, andando no calendário quando a
// unidade é de calendário. Valor negativo anda para trás.
func aplicarDuracao(t time.Time, d gen.Duracao) time.Time {
	switch d.Unidade {
	case gen.Minuto:
		return t.Add(time.Duration(d.Valor) * time.Minute)
	case gen.Hora:
		return t.Add(time.Duration(d.Valor) * time.Hour)
	case gen.Dia:
		return t.AddDate(0, 0, d.Valor)
	default:
		return t.Add(time.Duration(d.Valor) * time.Minute)
	}
}
