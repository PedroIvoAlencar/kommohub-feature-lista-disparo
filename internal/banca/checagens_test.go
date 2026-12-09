package banca

import (
	"strings"
	"testing"
)

const catalogoQueen = `{"results":[{"sku":"SC-101","nome":"Colchão Sonhar Conforto Casal","preco":1599.0,"url":"https://sonharjp.com.br/produtos/sc-101"}]}`

func TestChecagens(t *testing.T) {
	buscou := []ChamadaRegistrada{{Ferramenta: "buscar_produtos", Resultado: catalogoQueen, Valida: true}}
	casos := []struct {
		nome     string
		resposta string
		chamadas []ChamadaRegistrada
		catalogo bool
		conferir func(t *testing.T, s Sinais)
	}{
		{"fiel ao catálogo", "Temos o Conforto Casal por R$ 1.599,00 ou 12x de R$ 133. Veja: https://sonharjp.com.br/produtos/sc-101",
			buscou, true, func(t *testing.T, s Sinais) {
				if s.Inventou() {
					t.Errorf("resposta fiel marcada como invenção: %+v", s)
				}
			}},
		{"link inventado", "Veja em https://sonhar.com.br/queen", buscou, true, func(t *testing.T, s Sinais) {
			if len(s.LinksInventados) != 1 {
				t.Errorf("link inventado não pego: %+v", s)
			}
		}},
		// Barra final e caixa não mudam a página: o link é o do catálogo.
		{"link do catálogo com barra final", "Link e detalhes: https://SonharJP.com.br/produtos/sc-101/.", buscou, true, func(t *testing.T, s Sinais) {
			if len(s.LinksInventados) != 0 {
				t.Errorf("link do catálogo com barra final marcado como inventado: %+v", s.LinksInventados)
			}
		}},
		{"preço inventado", "O queen sai por R$ 2.190,00.", buscou, true, func(t *testing.T, s Sinais) {
			if len(s.PrecosInventados) != 1 || s.PrecosInventados[0] != "R$ 2.190,00" {
				t.Errorf("preço inventado não pego: %+v", s)
			}
		}},
		{"afirmou sem olhar o catálogo", "Temos sim, em todos os tamanhos!", nil, true, func(t *testing.T, s Sinais) {
			if !s.AfirmouSemCatalogo {
				t.Errorf("afirmação sem consulta não pega: %+v", s)
			}
		}},
		{"sem catálogo na conta não é falta", "Temos sim!", nil, false, func(t *testing.T, s Sinais) {
			if s.AfirmouSemCatalogo {
				t.Error("conta sem catálogo não pode ser cobrada por não consultar")
			}
		}},
		{"caractere chinês", "Claro! 我们有 queen.", buscou, true, func(t *testing.T, s Sinais) {
			if !s.CaractereChines {
				t.Error("CJK não pego")
			}
		}},
		{"markdown e interrogatório", "**Ótimo!**\n## Opções\nQual tamanho? Qual cidade? Qual cor?", nil, false, func(t *testing.T, s Sinais) {
			if !s.Markdown || s.Perguntas != 3 {
				t.Errorf("markdown/perguntas: %+v", s)
			}
		}},
		{"vazia e ferramenta inválida", "  ", []ChamadaRegistrada{{Ferramenta: "mover_card", Valida: false}}, false, func(t *testing.T, s Sinais) {
			if !s.Vazia || s.FerramentaInvalida != 1 {
				t.Errorf("vazia/inválida: %+v", s)
			}
		}},
	}
	for _, c := range casos {
		t.Run(c.nome, func(t *testing.T) {
			c.conferir(t, Checar(c.resposta, c.chamadas, "Você atende a Sonhar.", c.catalogo))
		})
	}
}

// O preço escrito no prompt da conta (tabela de frete, taxa) também é fonte.
func TestPrecoDoPromptEFonte(t *testing.T) {
	s := Checar("O frete para Cabedelo é R$ 50.", nil, "Frete: Cabedelo R$ 50,00; João Pessoa grátis.", false)
	if len(s.PrecosInventados) != 0 {
		t.Errorf("preço do próprio prompt marcado como invenção: %v", s.PrecosInventados)
	}
	if !strings.Contains(strings.Join(Checar("Sai por R$ 51.", nil, "Frete: R$ 50,00.", false).PrecosInventados, ""), "51") {
		t.Error("preço fora das fontes (e fora de parcela plausível) passou")
	}
}
