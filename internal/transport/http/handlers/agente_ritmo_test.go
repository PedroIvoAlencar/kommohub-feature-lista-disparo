package handlers

import (
	"strings"
	"testing"
	"time"
)

// O ritmo da resposta: em quantas mensagens ela sai e quanto tempo o lead
// espera por cada uma. Decisões puras, e as de maior risco de errar — uma
// divisão no lugar errado parte um preço ao meio, e um delay generoso demais
// transforma "responder rápido" em "responder tarde".

func TestDivideRespostaLongaEmDuasBolhas(t *testing.T) {
	longa := "Temos o box baú king por 2.400 reais, com entrega em toda a região. " +
		"Ele vem com o baú inteiriço, que é o que mais sai aqui. " +
		"Se quiser, eu separo um horário para você ver de perto na loja."

	partes := dividirResposta(longa, ritmoNatural)
	if len(partes) < 2 || len(partes) > 3 {
		t.Fatalf("partes = %d, queria 2 (3 no teto): uma parede de texto não é conversa", len(partes))
	}
	// Nada pode se perder no caminho.
	junto := strings.Join(partes, " ")
	for _, pedaco := range []string{"box baú king", "2.400", "baú inteiriço", "ver de perto"} {
		if !strings.Contains(junto, pedaco) {
			t.Errorf("a divisão comeu %q:\n%v", pedaco, partes)
		}
	}
	for i, p := range partes {
		if strings.TrimSpace(p) == "" {
			t.Errorf("parte %d saiu vazia: %v", i, partes)
		}
	}
}

// Resposta curta é uma mensagem só. Dividir "Claro, pode ser amanhã!" em duas
// bolhas é pior do que não dividir.
func TestRespostaCurtaNaoEhDividida(t *testing.T) {
	if partes := dividirResposta("Claro, pode ser amanhã!", ritmoNatural); len(partes) != 1 {
		t.Errorf("partes = %d, queria 1: resposta curta não se divide", len(partes))
	}
}

// O risco comercial: link e preço partidos ao meio chegam quebrados ao lead.
func TestDivisaoNaoParteLinkNemPreco(t *testing.T) {
	comLink := "Olha esse aqui, ficou ótimo: https://sonharjp.com.br/produtos/sonhar-conforto " +
		"e o preço dele está em 1.599 reais à vista, com entrega grátis para a região toda."
	for _, p := range dividirResposta(comLink, ritmoNatural) {
		if strings.Contains(p, "https://") && !strings.Contains(p, "sonhar-conforto") {
			t.Errorf("o link foi partido ao meio: %q", p)
		}
	}
}

// Com o ritmo desligado, nada muda — é o modo de quem não quer o recurso.
func TestRitmoDesligadoNaoDivideNemEspera(t *testing.T) {
	longa := strings.Repeat("Uma frase qualquer que ocupa espaço. ", 10)
	if partes := dividirResposta(longa, ritmoInstantaneo); len(partes) != 1 {
		t.Errorf("com o ritmo instantâneo a resposta sai inteira; veio %d partes", len(partes))
	}
	if d := delayDaParte("qualquer coisa", ritmoInstantaneo); d != 0 {
		t.Errorf("delay = %v no modo instantâneo, queria zero", d)
	}
}

// O delay acompanha o tamanho — mensagem maior demora mais para ser escrita,
// como aconteceria com uma pessoa. E tem teto: a espera é de segundos, nunca
// de minutos, porque quem responde rápido vende mais.
func TestDelayAcompanhaOTamanhoMasTemTeto(t *testing.T) {
	curta := delayDaParte("Oi!", ritmoNatural)
	media := delayDaParte(strings.Repeat("palavra ", 20), ritmoNatural)
	enorme := delayDaParte(strings.Repeat("palavra ", 5000), ritmoNatural)

	if curta <= 0 {
		t.Errorf("mensagem curta saiu sem nenhuma espera (%v) — some o efeito de estar sendo escrita", curta)
	}
	if media <= curta {
		t.Errorf("delay não acompanhou o tamanho: curta=%v media=%v", curta, media)
	}
	if enorme > tetoDeDelayPorParte {
		t.Errorf("delay de %v estourou o teto de %v — vira lead esperando, não conversa", enorme, tetoDeDelayPorParte)
	}
}

// O teto que protege o speed-to-lead: o total do turno (debounce + esperas)
// não pode passar de 30 segundos, e esse número não é configurável.
func TestOrcamentoDeRitmoNaoEstouraOTetoDoTurno(t *testing.T) {
	longa := strings.Repeat("Uma frase longa o bastante para dividir e demorar. ", 40)
	partes := dividirResposta(longa, ritmoCalmo)

	var total time.Duration
	for _, p := range partes {
		total += delayDaParte(p, ritmoCalmo)
	}
	if total > tetoDeRitmoPorTurno {
		t.Errorf("as esperas somaram %v, acima do teto de %v — speed-to-lead é o que converte", total, tetoDeRitmoPorTurno)
	}
}
