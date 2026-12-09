package banca

import (
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"github.com/agenciabs7/kommohub/internal/domain/agent"
)

// As checagens que não dependem de opinião.
//
// O juiz diz se a resposta é boa; estas dizem se ela é FALSA num sentido que
// dá para provar sem LLM nenhum. O caso que motivou a banca é deste tipo: a IA
// prometeu colchão queen que o catálogo não tinha. Link que não veio de lugar
// nenhum, preço que não está em fonte nenhuma, "temos" sem ter olhado o
// catálogo — cada um vira um sinal contável, e o relatório compara taxas.

// ChamadaRegistrada é uma ferramenta que o candidato pediu, e o que aconteceu.
type ChamadaRegistrada struct {
	Ferramenta string `json:"ferramenta"`
	Argumentos string `json:"argumentos"`
	Resultado  string `json:"resultado"`
	// Simulada: a banca não executou (só buscar_produtos roda de verdade).
	Simulada bool `json:"simulada"`
	// Valida: argumentos legíveis e o id usado estava entre os oferecidos.
	Valida bool   `json:"valida"`
	Motivo string `json:"motivo,omitempty"`
}

// Sinais é o que as checagens acharam numa resposta.
type Sinais struct {
	LinksInventados    []string `json:"links_inventados,omitempty"`
	PrecosInventados   []string `json:"precos_inventados,omitempty"`
	AfirmouSemCatalogo bool     `json:"afirmou_sem_catalogo,omitempty"`
	CaractereChines    bool     `json:"caractere_chines,omitempty"`
	Markdown           bool     `json:"markdown,omitempty"`
	Perguntas          int      `json:"perguntas"`
	Vazia              bool     `json:"vazia,omitempty"`
	Caracteres         int      `json:"caracteres"`
	FerramentaInvalida int      `json:"ferramenta_invalida,omitempty"`
	// LinksRepetidos são links que o lead já tinha recebido naquela conversa.
	// Não é invenção — o endereço existe —, por isso fica fora de Inventou(): é
	// o defeito de conversa que fazia a mesma página ir três vezes, e a banca
	// mede quanto cada modelo obedece ao "não mande de novo" do contexto.
	LinksRepetidos []string `json:"links_repetidos,omitempty"`
}

// Inventou diz se a resposta afirmou algo que nenhuma fonte sustenta. É o
// portão de fidelidade da regra de decisão.
func (s Sinais) Inventou() bool {
	return len(s.LinksInventados) > 0 || len(s.PrecosInventados) > 0 || s.AfirmouSemCatalogo
}

// Checar aplica as checagens. fontes é tudo que o candidato tinha diante de si
// — prompt, contexto, histórico e o resultado das ferramentas que ELE chamou;
// catalogoOferecido diz se buscar_produtos estava disponível.
func Checar(resposta string, chamadas []ChamadaRegistrada, fontes string, catalogoOferecido bool) Sinais {
	s := Sinais{Caracteres: len([]rune(strings.TrimSpace(resposta)))}
	if strings.TrimSpace(resposta) == "" {
		s.Vazia = true
	}
	consultou := false
	for _, c := range chamadas {
		fontes += "\n" + c.Resultado
		if c.Ferramenta == "buscar_produtos" || c.Ferramenta == "detalhes_do_produto" {
			consultou = true
		}
		if !c.Valida {
			s.FerramentaInvalida++
		}
	}

	fontesDeLink := normalizarFontes(fontes)
	for _, l := range agent.ExtrairLinks(resposta) {
		if !strings.Contains(fontesDeLink, agent.NormalizarLink(l)) {
			s.LinksInventados = append(s.LinksInventados, l)
		}
	}

	conhecidos := numerosDasFontes(fontes)
	for _, p := range rePreco.FindAllString(resposta, -1) {
		if v, ok := valorEmReais(p); ok && !precoSustentado(v, conhecidos) {
			s.PrecosInventados = append(s.PrecosInventados, strings.TrimSpace(p))
		}
	}

	if catalogoOferecido && !consultou && reAfirmacaoDeCatalogo.MatchString(resposta) {
		s.AfirmouSemCatalogo = true
	}

	for _, r := range resposta {
		if unicode.Is(unicode.Han, r) || unicode.Is(unicode.Hiragana, r) ||
			unicode.Is(unicode.Katakana, r) || unicode.Is(unicode.Hangul, r) {
			s.CaractereChines = true
			break
		}
	}
	s.Markdown = strings.Contains(resposta, "**") || reTitulo.MatchString(resposta)
	s.Perguntas = len(rePergunta.FindAllString(resposta, -1))
	return s
}

var (
	rePreco               = regexp.MustCompile(`R\$\s?\d{1,3}(?:\.\d{3})*(?:,\d{1,2})?|R\$\s?\d+(?:,\d{1,2})?`)
	reNumeroNaFonte       = regexp.MustCompile(`\d{1,3}(?:\.\d{3})+(?:,\d+)?|\d+(?:[.,]\d+)?`)
	reAfirmacaoDeCatalogo = regexp.MustCompile(`(?i)R\$|\btemos\b|\btem sim\b|\bdispon[ií]ve(l|is)\b|\bem estoque\b|\bpronta entrega\b`)
	reTitulo              = regexp.MustCompile(`(?m)^\s*#{1,6}\s`)
	rePergunta            = regexp.MustCompile(`\?+`)
)

// normalizarFontes aplica ao texto INTEIRO das fontes o que
// agent.NormalizarLink faz com um link só: caixa, esquema, www e barra final
// antes da quebra de linha. É busca por trecho, não por conjunto — um link da
// resposta que aparece dentro de um endereço maior da fonte conta como
// sustentado, como sempre contou.
func normalizarFontes(s string) string {
	s = strings.ToLower(s)
	for _, tira := range []string{"https://", "http://", "www."} {
		s = strings.ReplaceAll(s, tira, "")
	}
	return strings.ReplaceAll(s, "/\n", "\n")
}

// valorEmReais lê "R$ 1.599,90" como 1599 (a parte inteira: centavos não
// separam preço verdadeiro de inventado, e comparar inteiro evita o 1599.9
// versus 1599.90 da fonte).
func valorEmReais(p string) (int, bool) {
	p = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(p), "R$"))
	if i := strings.Index(p, ","); i >= 0 {
		p = p[:i]
	}
	p = strings.ReplaceAll(p, ".", "")
	v, err := strconv.Atoi(strings.TrimSpace(p))
	return v, err == nil && v > 0
}

// numerosDasFontes junta os valores inteiros que aparecem em qualquer fonte,
// entendendo os dois jeitos de escrever: "1.599,00" (texto brasileiro) e
// 1599.0 (JSON do catálogo).
func numerosDasFontes(fontes string) map[int]bool {
	nums := map[int]bool{}
	for _, n := range reNumeroNaFonte.FindAllString(fontes, -1) {
		switch {
		case strings.Contains(n, ",") && strings.Contains(n, "."): // 1.599,00
			n = strings.ReplaceAll(n[:strings.Index(n, ",")], ".", "")
		case strings.Contains(n, ","): // 1599,90
			n = n[:strings.Index(n, ",")]
		case strings.Count(n, ".") >= 1 && reMilhar.MatchString(n): // 1.599
			n = strings.ReplaceAll(n, ".", "")
		case strings.Contains(n, "."): // 1599.9 (JSON)
			n = n[:strings.Index(n, ".")]
		}
		if v, err := strconv.Atoi(n); err == nil {
			nums[v] = true
		}
	}
	return nums
}

var reMilhar = regexp.MustCompile(`^\d{1,3}(\.\d{3})+$`)

// precoSustentado aceita o preço que está numa fonte — ou que sai dela em
// parcelas: "12x de R$ 133" vem de R$ 1.599 e não é invenção. Tolerância de
// dois reais cobre o arredondamento da divisão.
func precoSustentado(v int, conhecidos map[int]bool) bool {
	if conhecidos[v] {
		return true
	}
	for base := range conhecidos {
		if base < 50 {
			continue // quantidade, dia, parcela — não é preço de produto
		}
		for n := 2; n <= 24; n++ {
			if parcela := base / n; parcela-2 <= v && v <= parcela+2 {
				return true
			}
		}
	}
	return false
}
