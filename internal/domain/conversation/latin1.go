package conversation

import (
	"strings"
	"unicode"
)

// ParaLatin1 adapta o texto para canal que só aceita ISO-8859-1 (o pós-venda
// do Mercado Livre recusa a mensagem inteira por um caractere fora dele).
//
// O que tem equivalente vira o equivalente — as aspas curvas que o modelo
// escreve por hábito, travessões, reticências —, e o que não tem (emoji,
// símbolos) sai. Acento português fica: está todo dentro do Latin-1.
func ParaLatin1(texto string) string {
	var b strings.Builder
	b.Grow(len(texto))
	for _, r := range texto {
		if r <= 0xFF {
			b.WriteRune(r)
			continue
		}
		if troca, ok := equivalentesLatin1[r]; ok {
			b.WriteString(troca)
			continue
		}
		if unicode.IsSpace(r) {
			b.WriteByte(' ')
		}
		// O resto (emoji, seletores de variação, símbolos) sai.
	}
	return limparEspacos(b.String())
}

var equivalentesLatin1 = map[rune]string{
	'‘': "'", '’': "'", '‚': "'", '′': "'",
	'“': `"`, '”': `"`, '„': `"`, '″': `"`,
	'–': "-", '—': "-", '―': "-", '−': "-", '‐': "-", '‑': "-",
	'…': "...",
	'•': "-", '‣': "-", '◦': "-",
	'€': "EUR",
	'™': "(TM)",
	'→': "->", '←': "<-",
	'✓': "v", '✔': "v",
}

// limparEspacos tira o espaço duplo e o espaço antes da pontuação que a
// remoção de um emoji deixa para trás ("Chegou 🚚 !" vira "Chegou!").
func limparEspacos(s string) string {
	for strings.Contains(s, "  ") {
		s = strings.ReplaceAll(s, "  ", " ")
	}
	for _, p := range []string{" .", " ,", " !", " ?", " :", " ;"} {
		s = strings.ReplaceAll(s, p, p[1:])
	}
	linhas := strings.Split(s, "\n")
	for i, l := range linhas {
		linhas[i] = strings.TrimSpace(l)
	}
	return strings.TrimSpace(strings.Join(linhas, "\n"))
}
