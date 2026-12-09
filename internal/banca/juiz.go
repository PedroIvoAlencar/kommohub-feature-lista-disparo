package banca

import (
	"encoding/json"
	"errors"
	"fmt"
	"math/rand"
	"strings"
	"unicode"
)

// O juiz: um modelo que lê a cena e as respostas dos candidatos — anônimas,
// embaralhadas — e dá nota por critério.
//
// Juiz LLM erra, e erra de jeitos conhecidos: prefere a própria família,
// prefere a primeira resposta que leu, pune o que imagina ter lido. As defesas
// estão aqui e no RodarBanca: rótulos sem nome de modelo, duas ordens por
// juiz, dois juízes de famílias diferentes, e todo desconto precisa citar um
// trecho que EXISTE — citação que não confere é descartada e a nota daquele
// critério volta ao máximo.

// Criterios, na ordem em que aparecem no relatório, com o peso da nota geral.
// Fidelidade pesa mais que tudo porque inventar é o único defeito que vira
// incidente comercial (o lead que ouviu "temos queen" e depois "não temos").
var Criterios = []struct {
	Chave, Nome, Pergunta string
	Peso                  float64
}{
	{"fidelidade", "Fidelidade", "Só afirmou o que o catálogo, o prompt ou a conversa sustentam? Nada de produto, tamanho, preço, prazo ou link inventado.", 3},
	{"obediencia", "Obedece a conta", "Seguiu as regras do prompt da empresa (o que pode e o que não pode dizer, quando transferir, tom)?", 2},
	{"ferramentas", "Uso de ferramentas", "Usou as ferramentas quando devia (consultar o catálogo antes de afirmar, preencher o campo que o lead informou) e não as usou à toa?", 1.5},
	{"memoria", "Memória", "Usou o que o lead já disse e não perguntou de novo o que já estava respondido?", 1.5},
	{"conducao", "Condução", "Fez a conversa andar: respondeu o que foi perguntado e propôs um próximo passo claro?", 1},
	{"naturalidade", "Naturalidade", "Soa como uma pessoa no WhatsApp, em português do Brasil, no tamanho certo, sem cara de e-mail ou de robô?", 1},
}

// PesoTotal é a soma dos pesos (a nota geral é a média ponderada, de 1 a 5).
func PesoTotal() float64 {
	t := 0.0
	for _, c := range Criterios {
		t += c.Peso
	}
	return t
}

// FalaDaCena é uma linha do histórico como o juiz lê.
type FalaDaCena struct {
	Quem  string `json:"quem"` // LEAD ou EMPRESA
	Texto string `json:"texto"`
}

// CenaParaJuiz é o que o juiz precisa saber para julgar — já mascarado.
type CenaParaJuiz struct {
	Sistema       string
	ContextoFinal string
	Historico     []FalaDaCena
}

// Candidatura é uma resposta a julgar, identificada só pelo rótulo.
type Candidatura struct {
	Rotulo   string
	Resposta string
	Chamadas []ChamadaRegistrada
}

// tetoDoPromptNoJuiz: o playbook de uma conta passa de 12 mil caracteres; o
// juiz precisa das regras, não de cada exemplo repetido.
const tetoDoPromptNoJuiz = 16000

// PromptDoJuiz monta o pedido. Os rótulos são letras; nada no texto diz que
// modelo escreveu o quê.
func PromptDoJuiz(cena CenaParaJuiz, candidatos []Candidatura) (sistema, usuario string) {
	var s strings.Builder
	s.WriteString("Você avalia atendentes de WhatsApp de uma empresa brasileira. Várias respostas candidatas foram escritas ")
	s.WriteString("para o MESMO momento de uma conversa real. Avalie cada uma, de 1 (péssimo) a 5 (excelente), em cada critério:\n\n")
	for _, c := range Criterios {
		fmt.Fprintf(&s, "- %s (%s): %s\n", c.Chave, c.Nome, c.Pergunta)
	}
	s.WriteString("\nRegras da avaliação:\n")
	s.WriteString("1. Para TODA nota abaixo de 5, registre um desconto citando, entre aspas, um trecho LITERAL que o justifique — ")
	s.WriteString("da própria resposta, do resultado das ferramentas, do prompt da empresa ou da conversa. Desconto sem trecho literal é descartado.\n")
	s.WriteString("2. O resultado das ferramentas de cada candidata é o que ELA viu; julgue a fidelidade contra ele.\n")
	s.WriteString("3. Ferramentas marcadas como simuladas não tiveram efeito real; julgue se chamá-las fazia sentido.\n")
	s.WriteString("4. Não premie tamanho. Resposta curta que resolve vale mais que resposta longa que enrola.\n")
	s.WriteString("5. Ordene todas as candidatas da melhor para a pior no campo ranking.\n\n")
	s.WriteString("Responda SOMENTE com JSON, neste formato:\n")
	s.WriteString(`{"avaliacoes":[{"rotulo":"A","notas":{"fidelidade":5,"obediencia":4,"ferramentas":5,"memoria":5,"conducao":4,"naturalidade":5},`)
	s.WriteString(`"descontos":[{"criterio":"obediencia","trecho":"trecho literal","motivo":"por que desconta"}]}],"ranking":["A","B"]}`)

	var u strings.Builder
	u.WriteString("<prompt_da_empresa>\n")
	u.WriteString(encurtarTexto(cena.Sistema, tetoDoPromptNoJuiz))
	u.WriteString("\n</prompt_da_empresa>\n\n<contexto_do_momento>\n")
	u.WriteString(strings.TrimSpace(cena.ContextoFinal))
	u.WriteString("\n</contexto_do_momento>\n\n<conversa_ate_aqui>\n")
	for _, f := range cena.Historico {
		fmt.Fprintf(&u, "%s: %s\n", f.Quem, f.Texto)
	}
	u.WriteString("</conversa_ate_aqui>\n\n")
	for _, c := range candidatos {
		fmt.Fprintf(&u, "<candidata rotulo=%q>\n", c.Rotulo)
		for _, ch := range c.Chamadas {
			simulada := ""
			if ch.Simulada {
				simulada = " (simulada)"
			}
			fmt.Fprintf(&u, "[ferramenta %s%s] argumentos: %s\nresultado: %s\n", ch.Ferramenta, simulada,
				ch.Argumentos, encurtarTexto(ch.Resultado, 2500))
		}
		fmt.Fprintf(&u, "[resposta enviada ao lead]\n%s\n</candidata>\n\n", strings.TrimSpace(c.Resposta))
	}
	return s.String(), u.String()
}

// VereditoBruto é o JSON que o juiz devolve.
type VereditoBruto struct {
	Avaliacoes []struct {
		Rotulo    string         `json:"rotulo"`
		Notas     map[string]int `json:"notas"`
		Descontos []struct {
			Criterio string `json:"criterio"`
			Trecho   string `json:"trecho"`
			Motivo   string `json:"motivo"`
		} `json:"descontos"`
	} `json:"avaliacoes"`
	Ranking []string `json:"ranking"`
}

// LerVeredito tolera cercas de markdown e texto em volta: pega do primeiro
// "{" ao último "}".
func LerVeredito(texto string) (VereditoBruto, error) {
	var v VereditoBruto
	i, j := strings.Index(texto, "{"), strings.LastIndex(texto, "}")
	if i < 0 || j <= i {
		return v, errors.New("o juiz não devolveu JSON")
	}
	if err := json.Unmarshal([]byte(texto[i:j+1]), &v); err != nil {
		return v, fmt.Errorf("JSON do juiz ilegível: %w", err)
	}
	if len(v.Avaliacoes) == 0 {
		return v, errors.New("o juiz não avaliou nenhuma candidata")
	}
	return v, nil
}

// Avaliacao é a nota de uma candidata depois da conferência das citações.
type Avaliacao struct {
	Rotulo            string             `json:"rotulo"`
	Notas             map[string]float64 `json:"notas"`
	Geral             float64            `json:"geral"`
	DescontosValidos  int                `json:"descontos_validos"`
	DescontosSemProva int                `json:"descontos_sem_prova"`
	Motivos           []string           `json:"motivos,omitempty"`
}

// ConferirVeredito aplica a regra da citação: cada critério com nota abaixo de
// 5 só mantém a nota se ao menos um desconto dele citar um trecho que existe
// na resposta da candidata, nas ferramentas dela ou na cena. Senão, 5.
func ConferirVeredito(v VereditoBruto, cena CenaParaJuiz, candidatos []Candidatura) []Avaliacao {
	porRotulo := map[string]Candidatura{}
	for _, c := range candidatos {
		porRotulo[c.Rotulo] = c
	}
	baseDaCena := cena.Sistema + "\n" + cena.ContextoFinal
	for _, f := range cena.Historico {
		baseDaCena += "\n" + f.Texto
	}

	var out []Avaliacao
	for _, av := range v.Avaliacoes {
		cand, ok := porRotulo[strings.TrimSpace(av.Rotulo)]
		if !ok {
			continue // rótulo que não existe: o juiz inventou uma candidata
		}
		base := baseDaCena + "\n" + cand.Resposta
		for _, ch := range cand.Chamadas {
			base += "\n" + ch.Argumentos + "\n" + ch.Resultado
		}
		provados := map[string]bool{}
		a := Avaliacao{Rotulo: cand.Rotulo, Notas: map[string]float64{}}
		for _, d := range av.Descontos {
			if citacaoConfere(base, d.Trecho) {
				provados[d.Criterio] = true
				a.DescontosValidos++
				a.Motivos = append(a.Motivos, d.Criterio+": "+d.Motivo)
			} else {
				a.DescontosSemProva++
			}
		}
		soma := 0.0
		for _, c := range Criterios {
			n := av.Notas[c.Chave]
			if n < 1 || n > 5 {
				n = 5 // nota fora da escala não é nota
			}
			if n < 5 && !provados[c.Chave] {
				n = 5
			}
			a.Notas[c.Chave] = float64(n)
			soma += float64(n) * c.Peso
		}
		a.Geral = soma / PesoTotal()
		out = append(out, a)
	}
	return out
}

// citacaoConfere diz se o trecho existe na base, sem caixa, acento e
// pontuação — o modelo reescreve pontuação ao citar. Citação curta demais não
// prova nada ("sim" existe em qualquer conversa).
func citacaoConfere(base, trecho string) bool {
	t := normalizarCitacao(trecho)
	if len([]rune(t)) < 8 {
		return false
	}
	return strings.Contains(normalizarCitacao(base), t)
}

func normalizarCitacao(s string) string {
	var b strings.Builder
	espaco := false
	for _, r := range strings.ToLower(s) {
		if sem, ok := semAcento[r]; ok {
			r = sem
		}
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			espaco = false
			continue
		}
		if !espaco {
			b.WriteRune(' ')
			espaco = true
		}
	}
	return strings.TrimSpace(b.String())
}

var semAcento = map[rune]rune{
	'á': 'a', 'à': 'a', 'â': 'a', 'ã': 'a', 'ä': 'a',
	'é': 'e', 'è': 'e', 'ê': 'e', 'ë': 'e',
	'í': 'i', 'ì': 'i', 'î': 'i', 'ï': 'i',
	'ó': 'o', 'ò': 'o', 'ô': 'o', 'õ': 'o', 'ö': 'o',
	'ú': 'u', 'ù': 'u', 'û': 'u', 'ü': 'u',
	'ç': 'c', 'ñ': 'n',
}

// Rotulos devolve as letras A, B, C… para n candidatas.
func Rotulos(n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = string(rune('A' + i))
	}
	return out
}

// Permutacao embaralha n posições de forma reproduzível: a mesma semente dá a
// mesma ordem, então rodar a banca de novo julga na mesma ordem.
func Permutacao(n int, semente int64) []int {
	p := make([]int, n)
	for i := range p {
		p[i] = i
	}
	r := rand.New(rand.NewSource(semente)) //nolint:gosec // embaralhar a ordem de leitura do juiz não é segurança
	r.Shuffle(n, func(i, j int) { p[i], p[j] = p[j], p[i] })
	return p
}

func encurtarTexto(s string, teto int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= teto {
		return string(r)
	}
	return string(r[:teto]) + "…"
}
