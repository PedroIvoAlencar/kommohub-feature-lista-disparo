package banca

import (
	"strings"
	"testing"
)

func TestMascaraTrocaPessoaEPreservaAtendimento(t *testing.T) {
	m := NovaMascara()
	m.Conhecer("Marina Alves")
	m.Conhecer("Carlos") // o atendente
	m.ConhecerTelefone("5583911120000")

	historico := m.Texto("Oi, sou a Marina Alves, meu cpf é 123.456.789-00 e o e-mail marina.alves@gmail.com. " +
		"Me liga no (83) 91112-0000 ou no 83 98877-6655. Moro no CEP 58310-000. " +
		"O Carlos disse que o colchão SC-101 sai por R$ 1.599,00 em 12x.")

	for _, vazou := range []string{"Marina", "Alves", "123.456.789-00", "marina.alves@gmail.com",
		"91112-0000", "98877-6655", "58310-000", "Carlos"} {
		if strings.Contains(historico, vazou) {
			t.Errorf("vazou %q:\n%s", vazou, historico)
		}
	}
	// O que é do atendimento, não da pessoa, fica: preço, código, parcelas.
	for _, fica := range []string{"SC-101", "R$ 1.599,00", "12x"} {
		if !strings.Contains(historico, fica) {
			t.Errorf("a máscara estragou %q:\n%s", fica, historico)
		}
	}

	// Coerência: a mesma pessoa vira o mesmo pseudônimo em toda a cena.
	contexto := m.Texto("Você está falando com Marina.")
	primeiro := strings.Fields(m.Texto("Marina Alves"))[0]
	if !strings.Contains(contexto, primeiro) {
		t.Errorf("o primeiro nome falso não é o mesmo nas duas partes da cena: %q vs %q", contexto, primeiro)
	}
	if m.Texto("(83) 91112-0000") != m.Texto("5583911120000") {
		t.Error("o mesmo telefone, com e sem o 55, virou dois telefones falsos")
	}
}

// No prompt da conta só sai o que é do lead — o telefone da loja é conteúdo do
// atendimento, e o candidato precisa dele para responder "qual o telefone?".
func TestMascaraNoPromptSoTrocaOConhecido(t *testing.T) {
	m := NovaMascara()
	m.Conhecer("Marina Alves")
	m.ConhecerTelefone("5583911120000")

	sistema := m.SoConhecidos("Você fala com Marina (83 91112-0000). A loja atende no (83) 3222-1000 e no contato@sonhar.com.br.")
	if strings.Contains(sistema, "Marina") || strings.Contains(sistema, "91112-0000") {
		t.Errorf("o lead vazou no prompt: %s", sistema)
	}
	for _, fica := range []string{"(83) 3222-1000", "contato@sonhar.com.br"} {
		if !strings.Contains(sistema, fica) {
			t.Errorf("o dado da loja sumiu do prompt (%q): %s", fica, sistema)
		}
	}
}

func TestMascaraNaoTrocaPedacoDePalavra(t *testing.T) {
	m := NovaMascara()
	m.Conhecer("Ana")
	if saida := m.Texto("Banana e cabana, falou a Ana."); !strings.HasPrefix(saida, "Banana e cabana") || strings.Contains(saida, "a Ana.") {
		t.Errorf("nome casou dentro de palavra ou não foi trocado: %q", saida)
	}
	m.Conhecer("~") // nome sem letra não é nome
	if saida := m.Texto("~ tudo bem"); saida != "~ tudo bem" {
		t.Errorf("'~' virou nome: %q", saida)
	}
}
