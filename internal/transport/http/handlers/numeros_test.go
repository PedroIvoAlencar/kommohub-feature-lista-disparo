package handlers

import (
	"testing"
)

// A IA por número.
//
// O pedido é simples de enunciar e fácil de errar: o cliente quer a IA no
// comercial e humano no suporte. Errar para o lado do silêncio é pior — um
// lead sem resposta é pior do que uma resposta a mais — então a ausência de
// configuração e a falha de leitura têm de significar "atende".

func TestLinhaDaFonteSoSaiQuandoHaFonte(t *testing.T) {
	if l := linhaDaFonte("Instagram"); l != "\n\nEste lead chegou por: Instagram." {
		t.Errorf("linha = %q", l)
	}
	// Fonte vazia não pendura "Origem: " no prompt — ruído que o modelo tenta
	// interpretar.
	for _, vazia := range []string{"", "   ", "\n"} {
		if l := linhaDaFonte(vazia); l != "" {
			t.Errorf("fonte %q gerou %q; devia não gerar linha", vazia, l)
		}
	}
}
