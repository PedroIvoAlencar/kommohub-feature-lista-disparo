package agent

import (
	"reflect"
	"testing"
)

func TestExtrairLinks(t *testing.T) {
	casos := []struct {
		nome, texto string
		links       []string
	}{
		{"fim de frase", "Veja em https://loja.com/p/firme.", []string{"https://loja.com/p/firme"}},
		{"www sem esquema", "o site é www.loja.com.br, olha lá", []string{"www.loja.com.br"}},
		{"negrito do WhatsApp", "*https://loja.com/p*", []string{"https://loja.com/p"}},
		{"markdown", "[a página](https://loja.com/p) do item", []string{"https://loja.com/p"}},
		{"entre aspas no JSON", `{"url":"https://loja.com/p/1"}`, []string{"https://loja.com/p/1"}},
		{"repetido fica", "https://a.com e https://a.com", []string{"https://a.com", "https://a.com"}},
		{"httpd não é link", "o servidor httpd caiu", nil},
		{"sem link", "Ele é de molas?", nil},
	}
	for _, c := range casos {
		veio := ExtrairLinks(c.texto)
		if len(veio) == 0 && len(c.links) == 0 {
			continue
		}
		if !reflect.DeepEqual(veio, c.links) {
			t.Errorf("%s: ExtrairLinks(%q) = %q, queria %q", c.nome, c.texto, veio, c.links)
		}
	}
}

func TestNormalizarLink(t *testing.T) {
	mesmos := []string{
		"https://www.Loja.com.br/p/",
		"http://loja.com.br/p",
		"loja.com.br/p",
		"www.loja.com.br/p/",
	}
	for _, l := range mesmos {
		if n := NormalizarLink(l); n != "loja.com.br/p" {
			t.Errorf("NormalizarLink(%q) = %q, queria loja.com.br/p", l, n)
		}
	}
	// A query string separa variantes do mesmo produto.
	if NormalizarLink("https://loja.com/p?cor=azul") == NormalizarLink("https://loja.com/p?cor=preto") {
		t.Error("variantes com query diferente viraram o mesmo link")
	}
}

func TestLinksRepetidos(t *testing.T) {
	enviados := []string{"https://sonharjp.com.br/produtos/sonhar-firme-ortopedico", "www.loja.com/b"}
	resposta := "Não, ele é de espuma D33. Link e detalhes: https://SONHARJP.com.br/produtos/sonhar-firme-ortopedico/ " +
		"— e o box: https://loja.com/b. Novo: https://loja.com/c e de novo https://sonharjp.com.br/produtos/sonhar-firme-ortopedico"
	veio := LinksRepetidos(resposta, enviados)
	queria := []string{"https://SONHARJP.com.br/produtos/sonhar-firme-ortopedico/", "https://loja.com/b"}
	if !reflect.DeepEqual(veio, queria) {
		t.Errorf("LinksRepetidos = %q, queria %q (distintos, na ordem do texto, sem o novo)", veio, queria)
	}
	if r := LinksRepetidos("Quer ver o casal? https://loja.com/c", enviados); r != nil {
		t.Errorf("link novo acusado de repetido: %q", r)
	}
	if r := LinksRepetidos("https://loja.com/b", nil); r != nil {
		t.Errorf("sem nada enviado, nada é repetido: %q", r)
	}
}

func TestTemLink(t *testing.T) {
	casos := []struct {
		nome, texto string
		link        bool
	}{
		{"com esquema", "Veja em https://loja.com/p", true},
		{"www", "o site é www.loja.com.br", true},
		{"sem esquema, com caminho", "Dá uma olhada em sonharjp.com.br/produtos/sonhar-conforto", true},
		{"sem esquema, fim de frase", "Nosso site é sonharjp.com.br.", true},
		{"negrito do WhatsApp", "*sonharjp.com.br*", true},
		{"wa.me", "chama no wa.me/5583999990000", true},
		{"final raro com caminho", "tudo em linktr.ee/sonhar", true},
		{"caixa alta", "INSTAGRAM.COM/sonharjp", true},
		{"final de loja", "compre em sonhar.store", true},
		{"preço", "Temos o box baú king por R$ 2.400, com entrega grátis!", false},
		{"medida", "molas ensacadas 2.2 e espuma D33", false},
		{"e-mail", "manda para contato@sonharjp.com.br que eu vejo", false},
		{"arroba do Instagram", "segue o @sonharjp lá", false},
		{"abreviação colada", "o Dr.João te atende", false},
		{"frase sem espaço", "Temos sim.Quer ver as cores?", false},
		{"httpd", "o servidor httpd caiu", false},
		{"sem nada", "Ele é de molas?", false},
	}
	for _, c := range casos {
		if veio := TemLink(c.texto); veio != c.link {
			t.Errorf("%s: TemLink(%q) = %v, queria %v", c.nome, c.texto, veio, c.link)
		}
	}
}
