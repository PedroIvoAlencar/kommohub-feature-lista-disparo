package handlers

import (
	"strings"
	"unicode"
)

// Fala que só encerra a conversa. O gatilho lead_aguardando_equipe devolve a
// conversa à IA quando o lead espera a equipe — mas a última fala do lead nem
// sempre espera alguma coisa. Na Sonhar, em 20/10/2026, de 23 conversas que o
// gatilho pegaria, metade terminava em "Tá bem, obrigada", "Ok", "👍🏽" ou
// "Show de bola! Muito obrigado, Aparecido!": venda fechada pela atendente, e
// a IA voltaria só para responder a um agradecimento.
//
// A regra é conservadora de propósito. Pergunta nunca é encerramento, mídia
// sem texto também não (pode ser o comprovante), e "sim" fica de fora — quase
// sempre é resposta a uma pergunta da equipe. Errar para o lado de "espera" é
// a IA responder um "ok" a mais; errar para o outro é deixar um lead sem
// resposta, que é o que o gatilho existe para evitar.

// vocabularioDeEncerramento são as palavras que, sozinhas, só fecham a
// conversa. Sem acento e em minúsculas.
var vocabularioDeEncerramento = map[string]bool{
	"ok": true, "okay": true, "oks": true, "okk": true, "blz": true, "beleza": true,
	"certo": true, "ta": true, "bem": true, "bom": true, "otimo": true, "otima": true,
	"perfeito": true, "perfeita": true, "show": true, "top": true, "joia": true,
	"combinado": true, "entendi": true, "entendido": true, "tranquilo": true,
	"obrigado": true, "obrigada": true, "obg": true, "obgd": true, "brigado": true,
	"brigada": true, "valeu": true, "vlw": true, "muito": true, "mt": true, "mto": true,
	"de": true, "nada": true, "isso": true, "grato": true, "grata": true,
	"amem": true, "deus": true, "abencoe": true, "tudo": true,
}

// raizesDeAgradecimento marcam a fala que agradece — "Muito obrigado,
// Aparecido!" não está toda no vocabulário, mas é agradecimento.
var raizesDeAgradecimento = []string{"obrigad", "brigad", "valeu", "vlw", "agradec", "gratida", "obg"}

// palavrasDoAgradecimentoCurto é até onde uma fala com agradecimento ainda é só
// agradecimento. Mais longa que isso, ela costuma trazer outro assunto junto.
const palavrasDoAgradecimentoCurto = 8

// ehFalaDeEncerramento diz se a fala do lead só fecha a conversa — e por isso
// não deixa nada esperando resposta. `tipo` é o tipo da mensagem: mídia sem
// texto nunca é encerramento.
func ehFalaDeEncerramento(texto, tipo string) bool {
	t := strings.TrimSpace(texto)
	if t == "" {
		return false // mídia sem texto, ou nada: na dúvida, espera
	}
	if tipo != "" && tipo != "text" && tipo != "audio" {
		return false // imagem, documento: pode ser o comprovante
	}
	if strings.ContainsRune(t, '?') {
		return false
	}
	palavras := strings.FieldsFunc(semAcento(strings.ToLower(t)), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
	if len(palavras) == 0 {
		return true // só emoji e pontuação: 👍🏽, 👏🏼, 🙏
	}
	todasDeEncerramento := true
	agradece := false
	for _, p := range palavras {
		if !vocabularioDeEncerramento[p] {
			todasDeEncerramento = false
		}
		for _, raiz := range raizesDeAgradecimento {
			if strings.HasPrefix(p, raiz) {
				agradece = true
			}
		}
	}
	return todasDeEncerramento || (agradece && len(palavras) <= palavrasDoAgradecimentoCurto)
}
