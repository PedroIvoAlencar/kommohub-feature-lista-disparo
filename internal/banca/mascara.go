// Package banca compara modelos de linguagem no nosso sistema de conversa: os
// mesmos momentos reais, reencenados para cada candidato, com checagens que não
// dependem de opinião e juízes que precisam citar o que criticam.
//
// Este pacote é puro — máscara, checagens, juiz, agregação e relatório — e não
// sabe de banco nem de provedor. Quem monta a cena e roda os candidatos é o
// handlers.RodarBanca, porque a cena TEM de ser a que o turno de produção
// monta (ver montarRequisicaoDoTurno); aqui mora o que dá para testar numa
// tabela.
package banca

import (
	"fmt"
	"regexp"
	"strings"
	"unicode"
)

// Mascara troca o que identifica uma pessoa por pseudônimos coerentes antes de
// a conversa sair para qualquer provedor.
//
// Coerentes, e não "[NOME]": um marcador muda o comportamento do modelo — ele
// passa a falar do marcador, ou evita o nome — e a banca mediria a reação ao
// marcador, não ao atendimento. "Marina Alves" vira sempre o mesmo nome falso,
// em todo lugar da cena, e o primeiro nome dela vira o primeiro nome falso.
//
// É melhor esforço, e o relatório diz isso: nome e telefone conhecidos saem
// sempre; CPF, CNPJ, e-mail, CEP e telefone escrito no texto saem por padrão;
// endereço e sobrenome solto no meio da frase podem passar.
type Mascara struct {
	nomes     map[string]string // forma normalizada → pseudônimo
	ordem     []string          // formas conhecidas, da mais longa para a mais curta
	telefones map[string]string // só dígitos → telefone falso
	outros    map[string]string // e-mail/CPF/CNPJ/CEP → falso
	proximo   int
}

func NovaMascara() *Mascara {
	return &Mascara{
		nomes:     map[string]string{},
		telefones: map[string]string{},
		outros:    map[string]string{},
	}
}

var (
	primeirosNomes = []string{"Ana", "Bruno", "Carla", "Diego", "Elaine", "Fábio", "Gabriela", "Heitor",
		"Isabela", "Júlio", "Karina", "Lucas", "Mirela", "Nelson", "Olívia", "Paulo", "Renata", "Sérgio",
		"Tatiana", "Vinícius", "Yara", "Wagner"}
	sobrenomes = []string{"Souza", "Lima", "Costa", "Rocha", "Almeida", "Barbosa", "Cardoso", "Dias",
		"Freitas", "Gomes", "Moreira", "Pinheiro"}
)

// Conhecer registra o nome de uma pessoa da cena (o lead, o atendente). O nome
// completo e o primeiro nome passam a ser trocados onde aparecerem. Nome sem
// letra nenhuma ("~", um emoji, o próprio telefone) não é nome.
func (m *Mascara) Conhecer(nome string) {
	nome = strings.TrimSpace(nome)
	partes := strings.Fields(nome)
	if len(partes) == 0 || !temLetra(nome) {
		return
	}
	if _, ja := m.nomes[normalizarNome(nome)]; ja {
		return
	}
	i := m.proximo
	m.proximo++
	falsoPrimeiro := primeirosNomes[i%len(primeirosNomes)]
	falsoCompleto := falsoPrimeiro + " " + sobrenomes[(i/len(primeirosNomes)+i)%len(sobrenomes)]

	m.registrarNome(nome, falsoCompleto)
	if len(partes) > 1 && len([]rune(partes[0])) >= 3 {
		m.registrarNome(partes[0], falsoPrimeiro)
	}
}

func (m *Mascara) registrarNome(real, falso string) {
	chave := normalizarNome(real)
	if len([]rune(chave)) < 3 {
		return // "Jo" casaria dentro de palavras demais
	}
	if _, ja := m.nomes[chave]; ja {
		return
	}
	m.nomes[chave] = falso
	m.ordem = append(m.ordem, real)
	// Mais longo primeiro: "Marina Alves" antes de "Marina", senão sobra
	// "Ana Alves" com o sobrenome verdadeiro.
	for j := len(m.ordem) - 1; j > 0 && len(m.ordem[j]) > len(m.ordem[j-1]); j-- {
		m.ordem[j], m.ordem[j-1] = m.ordem[j-1], m.ordem[j]
	}
}

// ConhecerTelefone registra o telefone do lead, para sair também do prompt da
// conta — onde {{telefone}} foi interpolado.
func (m *Mascara) ConhecerTelefone(tel string) {
	if d := soDigitos(tel); len(d) >= 8 {
		m.telefoneFalso(d)
	}
}

// Texto aplica tudo: nomes conhecidos, documentos, e-mails, CEP e telefones.
// É o que vale para o histórico, o contexto do lead e as respostas gravadas.
func (m *Mascara) Texto(s string) string {
	if s == "" {
		return s
	}
	s = m.trocarNomes(s)
	s = reEmail.ReplaceAllStringFunc(s, func(e string) string {
		return m.outro(strings.ToLower(e), func(n int) string { return fmt.Sprintf("cliente%d@exemplo.com.br", n) })
	})
	s = reCNPJ.ReplaceAllStringFunc(s, func(d string) string {
		return m.outro(soDigitos(d), func(n int) string { return fmt.Sprintf("00.000.000/0000-%02d", n%100) })
	})
	s = reCPF.ReplaceAllStringFunc(s, func(d string) string {
		return m.outro(soDigitos(d), func(n int) string { return fmt.Sprintf("000.000.%03d-00", n%1000) })
	})
	s = reCEP.ReplaceAllStringFunc(s, func(d string) string {
		return m.outro(soDigitos(d), func(n int) string { return fmt.Sprintf("00000-%03d", n%1000) })
	})
	s = reTelefone.ReplaceAllStringFunc(s, func(t string) string {
		d := soDigitos(t)
		// Dez a treze dígitos é telefone (com ou sem 55 e DDD). Menos que
		// isso é preço, código de produto, quantidade — e trocar preço por
		// número falso quebraria justamente a checagem de preço inventado.
		if len(d) < 10 || len(d) > 13 {
			return t
		}
		return m.telefoneFalso(d)
	})
	return s
}

// SoConhecidos troca só o que foi registrado — nomes e o telefone do lead. É o
// que vale para o prompt da conta: o telefone e o endereço da LOJA são
// conteúdo do atendimento, e trocá-los mudaria o que o candidato deve dizer.
func (m *Mascara) SoConhecidos(s string) string {
	s = m.trocarNomes(s)
	return reTelefone.ReplaceAllStringFunc(s, func(t string) string {
		if falso, ok := m.telefones[soDigitos(t)]; ok {
			return falso
		}
		return t
	})
}

func (m *Mascara) trocarNomes(s string) string {
	for _, real := range m.ordem {
		falso := m.nomes[normalizarNome(real)]
		re := regexp.MustCompile(`(?i)(^|[^\p{L}])(` + regexp.QuoteMeta(real) + `)($|[^\p{L}])`)
		// Duas passadas: o regex consome o separador da direita, e duas
		// ocorrências coladas ("Marina, Marina") deixariam a segunda de fora.
		for range 2 {
			s = re.ReplaceAllString(s, "${1}"+falso+"${3}")
		}
	}
	return s
}

func (m *Mascara) telefoneFalso(digitos string) string {
	// O mesmo número, com ou sem o 55, é o mesmo telefone.
	chave := strings.TrimPrefix(digitos, "55")
	if f, ok := m.telefones[chave]; ok {
		m.telefones[digitos] = f
		return f
	}
	n := len(m.telefones) + 1
	f := fmt.Sprintf("(11) 90000-%04d", n)
	m.telefones[chave] = f
	m.telefones[digitos] = f
	return f
}

func (m *Mascara) outro(chave string, fabricar func(int) string) string {
	if f, ok := m.outros[chave]; ok {
		return f
	}
	f := fabricar(len(m.outros) + 1)
	m.outros[chave] = f
	return f
}

var (
	reEmail    = regexp.MustCompile(`[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}`)
	reCNPJ     = regexp.MustCompile(`\b\d{2}\.\d{3}\.\d{3}/\d{4}-\d{2}\b`)
	reCPF      = regexp.MustCompile(`\b\d{3}\.\d{3}\.\d{3}-\d{2}\b`)
	reCEP      = regexp.MustCompile(`\b\d{5}-\d{3}\b`)
	reTelefone = regexp.MustCompile(`\+?\(?\d[\d\s().-]{8,18}\d`)
)

func soDigitos(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func temLetra(s string) bool {
	for _, r := range s {
		if unicode.IsLetter(r) {
			return true
		}
	}
	return false
}

func normalizarNome(s string) string {
	return strings.ToLower(strings.Join(strings.Fields(s), " "))
}
