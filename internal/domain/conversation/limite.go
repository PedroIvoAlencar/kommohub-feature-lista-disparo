package conversation

import (
	"strings"
	"unicode/utf8"
)

// DividirPorBytes corta o texto em pedaços de até limite BYTES, nas quebras
// entre palavras. O Direct do Instagram mede a mensagem em bytes, não em
// caracteres: "ção" gasta 5 bytes, e um texto de 700 letras acentuadas passa
// do limite de 1000. Palavra maior que o limite (um link enorme) é cortada no
// limite, sem partir um caractere ao meio.
func DividirPorBytes(texto string, limite int) []string {
	texto = strings.TrimSpace(texto)
	if texto == "" || limite <= 0 {
		return nil
	}
	var partes []string
	for len(texto) > limite {
		corte := strings.LastIndexAny(texto[:limite+1], " \n")
		if corte <= 0 {
			// Sem espaço dentro do limite: corta no último caractere inteiro.
			corte = limite
			for corte > 0 && !utf8.RuneStart(texto[corte]) {
				corte--
			}
		}
		partes = append(partes, strings.TrimSpace(texto[:corte]))
		texto = strings.TrimSpace(texto[corte:])
	}
	if texto != "" {
		partes = append(partes, texto)
	}
	return partes
}
