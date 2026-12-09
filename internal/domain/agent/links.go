package agent

import (
	"regexp"
	"strings"
)

// O que conta como link numa conversa — definido uma vez só.
//
// Quem precisa saber disso é gente que não se conhece: o turno (o lead já
// recebeu este endereço?), a nota do catálogo (este resultado traz link?) e a
// banca (o candidato inventou ou repetiu um endereço?). Cada um com a sua
// versão era como a nota do catálogo decidia "tem link" procurando o campo
// `"url"` — o nome que UM servidor de catálogo usa. Aqui a regra é o texto:
// qualquer endereço que o lead conseguiria tocar, venha de onde vier.

var reLink = regexp.MustCompile(`(?i)(https?://|www\.)[^\s<>"'\])]+`)

// ExtrairLinks devolve os endereços do texto na ordem em que aparecem,
// repetidos inclusive — quem conta ocorrências (a banca) precisa deles.
//
// A pontuação colada no fim sai: "veja em https://loja.com/p." termina a
// frase, não o endereço, e o negrito do WhatsApp (*…*) também encosta no link.
func ExtrairLinks(texto string) []string {
	achados := reLink.FindAllString(texto, -1)
	out := make([]string, 0, len(achados))
	for _, l := range achados {
		l = strings.TrimRight(l, ".,;:!?)*_~”’»")
		if l != "" {
			out = append(out, l)
		}
	}
	return out
}

// NormalizarLink tira de um endereço o que muda sem mudar a página: caixa,
// esquema, www e barra final. "https://www.Loja.com.br/p/" e "loja.com.br/p"
// levam ao mesmo lugar. A query string fica: ?cor=azul e ?cor=preto costumam
// ser variantes diferentes do mesmo produto.
func NormalizarLink(link string) string {
	l := strings.ToLower(strings.TrimSpace(link))
	l = strings.TrimPrefix(l, "https://")
	l = strings.TrimPrefix(l, "http://")
	l = strings.TrimPrefix(l, "www.")
	return strings.TrimSuffix(l, "/")
}

// LinksRepetidos diz quais endereços do texto já estão entre os enviados —
// distintos, na ordem em que aparecem no texto.
func LinksRepetidos(texto string, enviados []string) []string {
	ja := make(map[string]bool, len(enviados))
	for _, e := range enviados {
		ja[NormalizarLink(e)] = true
	}
	var out []string
	visto := map[string]bool{}
	for _, l := range ExtrairLinks(texto) {
		n := NormalizarLink(l)
		if ja[n] && !visto[n] {
			visto[n] = true
			out = append(out, l)
		}
	}
	return out
}

// TemLink diz se o texto traz algum endereço — inclusive o escrito sem
// esquema nem www, "loja.com.br/produtos/x", que o WhatsApp também torna
// tocável.
//
// ExtrairLinks não pega esse caso, e para quem só conta links repetidos tudo
// bem. Para a resposta em áudio, não: a voz soletra "loja ponto com ponto br
// barra produtos", e o lead não tem o que tocar. Por isso aqui a régua é
// larga, e o erro que ela aceita é o seguro — uma frase que não tinha link
// sair em texto.
func TemLink(texto string) bool {
	if len(ExtrairLinks(texto)) > 0 {
		return true
	}
	for _, m := range reDominioSolto.FindAllStringSubmatchIndex(texto, -1) {
		if m[0] > 0 && texto[m[0]-1] == '@' {
			continue // e-mail: contato@loja.com.br é endereço de e-mail, não link
		}
		// Com caminho é link, qualquer que seja o final (linktr.ee/loja,
		// wa.me/5583…). Sem caminho, só os finais de site: é o que separa
		// "loja.com.br" de "Dr.João" e de "sim.Quer" digitado sem espaço.
		if m[4] >= 0 || finaisDeSite[strings.ToLower(texto[m[2]:m[3]])] {
			return true
		}
	}
	return false
}

// reDominioSolto: rótulos separados por ponto terminando em letras. O final
// só de letras é o que deixa de fora preço (R$ 2.400) e medida (molas 2.2).
var reDominioSolto = regexp.MustCompile(`(?i)\b[a-z0-9][a-z0-9-]*(?:\.[a-z0-9][a-z0-9-]*)*\.([a-z]{2,24})\b(/)?`)

var finaisDeSite = map[string]bool{
	"com": true, "br": true, "net": true, "org": true, "io": true, "app": true,
	"dev": true, "ai": true, "info": true, "biz": true, "store": true, "shop": true,
	"site": true, "online": true, "link": true, "digital": true, "tech": true,
	"xyz": true, "club": true, "vip": true, "top": true, "pt": true, "gov": true, "edu": true,
}
