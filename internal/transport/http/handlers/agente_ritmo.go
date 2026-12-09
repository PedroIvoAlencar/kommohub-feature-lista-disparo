package handlers

import (
	"strings"
	"time"
)

// O ritmo da resposta: em quantas mensagens ela sai e quanto o lead espera por
// cada uma.
//
// A resposta do agente saía numa bolha só, instantânea. Duas coisas separam
// isso de uma pessoa digitando: gente manda a ideia em pedaços, e gente demora
// um tempo proporcional ao que escreve. A evidência é conhecida — atraso
// dinâmico calculado pela complexidade aumenta a percepção de humanidade e a
// satisfação, e dividir um bloco longo em duas mensagens curtas funciona
// melhor do que despejar tudo junto.
//
// E a tensão com "responder rápido converte mais" é aparente, não real:
// speed-to-lead se mede em MINUTOS (responder em 5 minutos vale ~8x), o ritmo
// aqui se mede em SEGUNDOS. O teto de tetoDeRitmoPorTurno existe para que
// ninguém confunda as duas escalas.

// ritmoDaConta é o enum do painel. É enum e não milissegundos de propósito: um
// campo em ms é o primeiro botão cru do produto, e é o botão que alguém põe em
// 60000 para "dar mais naturalidade".
type ritmoDaConta string

const (
	// ritmoInstantaneo mantém o comportamento antigo: uma bolha, sem espera.
	ritmoInstantaneo ritmoDaConta = "instantaneo"
	// ritmoNatural é o padrão de quem liga o recurso.
	ritmoNatural ritmoDaConta = "natural"
	// ritmoCalmo espera um pouco mais — atendimento consultivo, ticket alto.
	ritmoCalmo ritmoDaConta = "calmo"
)

const (
	// tetoDeRitmoPorTurno é o orçamento TOTAL de espera de um turno. Não é
	// configurável por conta de propósito: é a garantia de que o recurso de
	// humanização nunca vire lead esperando.
	tetoDeRitmoPorTurno = 20 * time.Second

	// tetoDeDelayPorParte limita cada mensagem isolada — e o número sai da
	// aritmética, não do gosto: maxPartesDaResposta × este teto precisa caber
	// em tetoDeRitmoPorTurno (3 × 6s = 18s ≤ 20s). Mexer num sem olhar o
	// outro é como o recurso vira lead esperando meio minuto.
	tetoDeDelayPorParte = 6 * time.Second

	// tamanhoQueMereceDivisao: abaixo disso a resposta já tem tamanho de
	// mensagem, e dividir piora. Cerca de três frases — que é onde um bloco
	// começa a parecer texto de e-mail no WhatsApp.
	tamanhoQueMereceDivisao = 180

	// maxPartesDaResposta é o teto absoluto. Três bolhas já é o limite entre
	// "conversa" e "rajada" — acima disso o lead recebe notificação demais.
	maxPartesDaResposta = 3
)

// dividirResposta quebra a resposta em mensagens curtas, em fronteira de
// frase. Devolve uma parte só quando dividir não ajudaria.
//
// Nunca parte no meio de um link: URL cortada chega quebrada e o lead não
// clica. Pelo mesmo motivo a fronteira é sempre o fim de uma frase — cortar
// "1.599 reais" em "1." e "599 reais" é um incidente comercial, não um
// detalhe estético.
func dividirResposta(texto string, ritmo ritmoDaConta) []string {
	texto = strings.TrimSpace(texto)
	if ritmo == ritmoInstantaneo || len([]rune(texto)) <= tamanhoQueMereceDivisao {
		return []string{texto}
	}

	frases := fatiarEmFrases(texto)
	if len(frases) < 2 {
		return []string{texto} // uma frase só: não há onde cortar sem quebrar
	}

	// Quantas mensagens a resposta merece — e o mínimo que resolve. Uma
	// resposta de duzentos caracteres em três bolhas não é conversa, é
	// notificação em rajada; o alvo é o MENOR número de partes que deixa cada
	// uma com tamanho de mensagem.
	total := len([]rune(texto))
	desejadas := (total + tamanhoQueMereceDivisao - 1) / tamanhoQueMereceDivisao
	if desejadas > maxPartesDaResposta {
		desejadas = maxPartesDaResposta
	}
	if desejadas < 2 {
		desejadas = 2 // chegou aqui porque passou do limiar: divide em duas
	}
	alvo := total / desejadas

	var partes []string
	atual := strings.Builder{}
	for _, f := range frases {
		if atual.Len() > 0 && len([]rune(atual.String()))+len([]rune(f)) > alvo && len(partes) < desejadas-1 {
			partes = append(partes, strings.TrimSpace(atual.String()))
			atual.Reset()
		}
		if atual.Len() > 0 {
			atual.WriteString(" ")
		}
		atual.WriteString(f)
	}
	if resto := strings.TrimSpace(atual.String()); resto != "" {
		partes = append(partes, resto)
	}
	if len(partes) == 0 {
		return []string{texto}
	}
	return partes
}

// fatiarEmFrases quebra o texto em frases, mantendo a pontuação. Um ponto
// dentro de link ("sonharjp.com.br") ou de número ("1.599") NÃO é fim de
// frase: o corte só acontece quando o que vem depois começa palavra nova.
func fatiarEmFrases(texto string) []string {
	var frases []string
	var atual strings.Builder
	runas := []rune(texto)

	for i, r := range runas {
		atual.WriteRune(r)
		if r != '.' && r != '!' && r != '?' && r != '\n' {
			continue
		}
		// Precisa de espaço (ou fim) depois: "1.599" e "com.br" seguem com
		// dígito ou letra colada, e não são fronteira de frase.
		if i+1 < len(runas) && runas[i+1] != ' ' && runas[i+1] != '\n' {
			continue
		}
		if f := strings.TrimSpace(atual.String()); f != "" {
			frases = append(frases, f)
		}
		atual.Reset()
	}
	if f := strings.TrimSpace(atual.String()); f != "" {
		frases = append(frases, f)
	}
	return frases
}

// delayDaParte diz quanto esperar antes de mandar esta mensagem — o tempo que
// uma pessoa levaria para escrevê-la.
//
// A conta é grosseira de propósito: uma base (o tempo de ler o que o lead
// disse e começar a responder) mais um tanto por caractere, com teto. Precisão
// aqui não compra nada; o que compra é não chegar instantâneo nem tarde.
func delayDaParte(texto string, ritmo ritmoDaConta) time.Duration {
	if ritmo == ritmoInstantaneo {
		return 0
	}
	base, porCaractere := 800*time.Millisecond, 18*time.Millisecond
	if ritmo == ritmoCalmo {
		base, porCaractere = 1500*time.Millisecond, 28*time.Millisecond
	}
	d := base + time.Duration(len([]rune(texto)))*porCaractere
	if d > tetoDeDelayPorParte {
		return tetoDeDelayPorParte
	}
	return d
}

// ritmoValido traduz o que veio do banco; desconhecido cai no instantâneo, que
// é o comportamento de sempre.
func ritmoValido(v string) ritmoDaConta {
	switch ritmoDaConta(v) {
	case ritmoNatural:
		return ritmoNatural
	case ritmoCalmo:
		return ritmoCalmo
	default:
		return ritmoInstantaneo
	}
}
