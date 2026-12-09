// Package importacao lê a planilha que a agência exporta do Excel, do Google
// Planilhas ou de outro CRM e a devolve como tabela de texto — sem decidir o
// que cada coluna É (isso é o reconhecimento, que conhece o catálogo da conta).
//
// Tudo aqui é puro: bytes entram, Tabela sai. O que dá errado em planilha real
// e motivou cada decisão:
//   - Excel pt-BR salva "CSV separado por vírgulas" em Windows-1252 e com ";"
//     (a vírgula é o separador decimal); "Texto Unicode" sai em UTF-16 com tab.
//   - Algumas exportações começam com "sep=;" e outras com uma linha de título
//     acima do cabeçalho.
//   - Telefone longo vira ="011988887777" (o truque para não perder o zero).
package importacao

import (
	"bytes"
	"encoding/csv"
	"errors"
	"io"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/encoding/charmap"
	xunicode "golang.org/x/text/encoding/unicode"
	"golang.org/x/text/transform"
)

// Tetos da importação. Estão no domínio porque são regra do produto, não do
// transporte: a tela os mostra e o handler os aplica.
const (
	TetoBytes       = 5 << 20 // 5 MB: 20 mil linhas de lista de leads cabem folgado
	TetoLinhas      = 20000
	TetoColunas     = 100
	TetoCelula      = 2000
	linhasDeAmostra = 30 // para detectar delimitador
	linhasDeTopo    = 10 // onde procurar o cabeçalho
)

// Encodings que a leitura reconhece.
const (
	UTF8        = "utf-8"
	UTF16       = "utf-16"
	Windows1252 = "windows-1252"
)

var (
	// ErrPlanilhaExcel é o .xlsx/.xls enviado no lugar do CSV.
	ErrPlanilhaExcel = errors.New("este arquivo é uma planilha do Excel, não um CSV. No Excel, use Arquivo › Salvar como › CSV e envie de novo")
	// ErrVazia é o arquivo sem nenhuma linha com conteúdo.
	ErrVazia = errors.New("o arquivo está vazio")
	// ErrLinhasDemais e ErrColunasDemais passam do teto.
	ErrLinhasDemais  = errors.New("o arquivo tem mais de 20.000 linhas. Divida em arquivos menores e importe um de cada vez")
	ErrColunasDemais = errors.New("o arquivo tem mais de 100 colunas. Remova as colunas que não vai importar e envie de novo")
)

// Dica deixa quem enviou corrigir o que a detecção errou. Vazio = detectar.
type Dica struct {
	Encoding    string
	Delimitador string
	// LinhaCabecalho é 1-based; 0 = detectar.
	LinhaCabecalho int
}

// Tabela é a planilha lida.
type Tabela struct {
	Encoding       string
	Delimitador    string
	LinhaCabecalho int // 1-based; 0 = o arquivo não tinha cabeçalho
	Cabecalhos     []string
	Linhas         []Linha
	Avisos         []string
}

// Linha é uma linha de dados, com o número que ela tem NO ARQUIVO (é o que a
// pessoa procura no Excel quando o relatório aponta um erro).
type Linha struct {
	Numero  int
	Celulas []string
}

// LerPlanilha decodifica, detecta o delimitador e o cabeçalho e devolve as
// linhas de dados já limpas.
func LerPlanilha(dados []byte, dica Dica) (Tabela, error) {
	if ehPlanilhaExcel(dados) {
		return Tabela{}, ErrPlanilhaExcel
	}
	texto, encoding, err := decodificar(dados, dica.Encoding)
	if err != nil {
		return Tabela{}, err
	}
	texto = strings.ReplaceAll(texto, "\r\n", "\n")
	texto = strings.ReplaceAll(texto, "\r", "\n")

	tab := Tabela{Encoding: encoding}

	// "sep=;" na primeira linha é a dica do próprio Excel.
	if primeira, resto, ok := strings.Cut(texto, "\n"); ok || primeira != "" {
		if d, achou := strings.CutPrefix(strings.TrimSpace(strings.ToLower(primeira)), "sep="); achou && len(d) == 1 {
			if dica.Delimitador == "" {
				dica.Delimitador = strings.TrimSpace(primeira)[4:5]
			}
			texto = resto
		}
	}

	delim := dica.Delimitador
	if delim == "" {
		delim = detectarDelimitador(texto)
	}
	tab.Delimitador = delim

	registros, err := lerRegistros(texto, delim)
	if err != nil {
		return Tabela{}, err
	}
	// Linhas totalmente vazias não contam para nada — nem para o número de
	// colunas, nem como dado.
	var uteis []registroLido
	for _, r := range registros {
		if algumaPreenchida(r.celulas) {
			uteis = append(uteis, r)
		}
	}
	if len(uteis) == 0 {
		return Tabela{}, ErrVazia
	}

	idxCab := -1
	switch {
	case dica.LinhaCabecalho > 0:
		for i, r := range uteis {
			if r.numero >= dica.LinhaCabecalho {
				idxCab = i
				break
			}
		}
	default:
		idxCab = detectarCabecalho(uteis[:min(len(uteis), linhasDeTopo)])
	}

	var largura int
	if idxCab >= 0 {
		tab.LinhaCabecalho = uteis[idxCab].numero
		tab.Cabecalhos = limparTodas(uteis[idxCab].celulas)
		largura = len(tab.Cabecalhos)
		uteis = uteis[idxCab+1:]
	} else {
		for _, r := range uteis {
			largura = max(largura, len(r.celulas))
		}
		for i := range largura {
			tab.Cabecalhos = append(tab.Cabecalhos, "Coluna "+nomeDeColuna(i))
		}
		tab.Avisos = append(tab.Avisos, "O arquivo não parece ter linha de cabeçalho; as colunas foram chamadas de Coluna A, B, C…")
	}
	if largura > TetoColunas {
		return Tabela{}, ErrColunasDemais
	}
	if len(uteis) > TetoLinhas {
		return Tabela{}, ErrLinhasDemais
	}
	tab.Cabecalhos = nomesUnicos(tab.Cabecalhos)

	var tortas, cortadas int
	for _, r := range uteis {
		cel := limparTodas(r.celulas)
		switch {
		case len(cel) < largura:
			cel = append(cel, make([]string, largura-len(cel))...)
		case len(cel) > largura:
			if algumaPreenchida(cel[largura:]) {
				tortas++
			}
			cel = cel[:largura]
		}
		for i, c := range cel {
			if utf8.RuneCountInString(c) > TetoCelula {
				cel[i] = string([]rune(c)[:TetoCelula])
				cortadas++
			}
		}
		tab.Linhas = append(tab.Linhas, Linha{Numero: r.numero, Celulas: cel})
	}
	if tortas > 0 {
		tab.Avisos = append(tab.Avisos, plural(tortas, "linha tinha", "linhas tinham")+" mais colunas que o cabeçalho; o excedente foi ignorado.")
	}
	if cortadas > 0 {
		tab.Avisos = append(tab.Avisos, plural(cortadas, "célula passava", "células passavam")+" de 2.000 caracteres e foram cortadas.")
	}
	if len(tab.Linhas) == 0 {
		return Tabela{}, ErrVazia
	}
	return tab, nil
}

// ehPlanilhaExcel reconhece .xlsx (zip) e .xls (OLE) pela assinatura: a
// extensão mente, e o CSV lido como binário vira lixo sem aviso.
func ehPlanilhaExcel(b []byte) bool {
	return bytes.HasPrefix(b, []byte("PK\x03\x04")) ||
		bytes.HasPrefix(b, []byte{0xD0, 0xCF, 0x11, 0xE0})
}

func decodificar(b []byte, forcado string) (string, string, error) {
	var enc string
	switch {
	case forcado != "":
		enc = forcado
	case bytes.HasPrefix(b, []byte{0xEF, 0xBB, 0xBF}):
		return string(b[3:]), UTF8, nil
	case bytes.HasPrefix(b, []byte{0xFF, 0xFE}), bytes.HasPrefix(b, []byte{0xFE, 0xFF}):
		enc = UTF16
	case utf8.Valid(b):
		enc = UTF8
	default:
		enc = Windows1252
	}

	switch enc {
	case UTF8:
		return string(bytes.TrimPrefix(b, []byte{0xEF, 0xBB, 0xBF})), UTF8, nil
	case UTF16:
		// UseBOM respeita o BOM quando existe; sem ele, o Excel usa little endian.
		dec := xunicode.UTF16(xunicode.LittleEndian, xunicode.UseBOM).NewDecoder()
		out, _, err := transform.Bytes(dec, b)
		if err != nil {
			return "", "", errors.New("não foi possível ler o arquivo como UTF-16. Salve de novo como CSV UTF-8")
		}
		return string(out), UTF16, nil
	case Windows1252:
		out, _, err := transform.Bytes(charmap.Windows1252.NewDecoder(), b)
		if err != nil {
			return "", "", errors.New("não foi possível ler o arquivo como Windows-1252. Salve de novo como CSV UTF-8")
		}
		return string(out), Windows1252, nil
	default:
		return "", "", errors.New("encoding desconhecido: use utf-8, utf-16 ou windows-1252")
	}
}

// detectarDelimitador testa os candidatos nas primeiras linhas e fica com o
// que dá o maior número de colunas de forma CONSISTENTE. Empate vai para ";":
// no Excel pt-BR a vírgula é o separador decimal, e "1.234,56" partiria a
// coluna de valor em duas.
func detectarDelimitador(texto string) string {
	amostra := primeirasLinhas(texto, linhasDeAmostra)
	melhor, melhorNota := ";", -1.0
	for _, d := range []string{";", ",", "\t", "|"} {
		regs, err := lerRegistros(amostra, d)
		if err != nil || len(regs) == 0 {
			continue
		}
		contagem := map[int]int{}
		for _, r := range regs {
			if algumaPreenchida(r.celulas) {
				contagem[len(r.celulas)]++
			}
		}
		moda, freq, total := 0, 0, 0
		for n, f := range contagem {
			total += f
			if f > freq || (f == freq && n > moda) {
				moda, freq = n, f
			}
		}
		if moda < 2 || total == 0 {
			continue
		}
		nota := float64(freq)/float64(total)*10 + float64(moda)/100
		if nota > melhorNota {
			melhor, melhorNota = d, nota
		}
	}
	return melhor
}

type registroLido struct {
	numero  int
	celulas []string
}

func lerRegistros(texto, delim string) ([]registroLido, error) {
	r := csv.NewReader(strings.NewReader(texto))
	r.Comma, _ = utf8.DecodeRuneInString(delim)
	r.LazyQuotes = true
	r.FieldsPerRecord = -1
	r.TrimLeadingSpace = true
	r.ReuseRecord = false
	var out []registroLido
	for {
		cel, err := r.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		linha, _ := r.FieldPos(0)
		if err != nil {
			var pe *csv.ParseError
			if errors.As(err, &pe) {
				return nil, errors.New("a linha " + itoa(pe.StartLine) + " do arquivo está mal formada (aspas sem fechar?). Corrija e envie de novo")
			}
			return nil, err
		}
		out = append(out, registroLido{numero: linha, celulas: cel})
	}
	return out, nil
}

// detectarCabecalho acha a primeira linha que parece cabeçalho entre as do
// topo: ao menos metade preenchida e sem números longos (telefone, CPF).
// Devolve -1 quando a primeira linha já é dado.
func detectarCabecalho(topo []registroLido) int {
	for i, r := range topo {
		cel := limparTodas(r.celulas)
		preenchidas, comNumero := 0, 0
		for _, c := range cel {
			if c == "" {
				continue
			}
			preenchidas++
			if contaDigitos(c) >= 6 {
				comNumero++
			}
		}
		if preenchidas == 0 {
			continue
		}
		// Linha de título ("Leads da feira — setembro") tem uma célula só:
		// cabeçalho de verdade tem pelo menos duas, a menos que a planilha
		// inteira tenha uma coluna.
		larguraDoResto := len(cel)
		if i+1 < len(topo) {
			larguraDoResto = len(topo[i+1].celulas)
		}
		if preenchidas == 1 && larguraDoResto > 1 {
			continue
		}
		// Nome repetido NÃO desqualifica: "Telefone; Telefone" é comum em
		// exportação de CRM, e nomesUnicos desambigua depois.
		if comNumero == 0 && preenchidas*2 >= len(cel) {
			return i
		}
		// A primeira linha com conteúdo já é dado (tem telefone): sem cabeçalho.
		return -1
	}
	return -1
}

// limparCelula tira o que o Excel e o copiar-colar deixam: o ="…" que protege
// zero à esquerda, espaço inseparável, caracteres de largura zero.
func limparCelula(c string) string {
	c = strings.Map(func(r rune) rune {
		switch r {
		case '\u00a0', '\u2007', '\u202f':
			return ' '
		case '\u200b', '\u200c', '\u200d', '\ufeff':
			return -1
		}
		if unicode.IsControl(r) && r != '\t' && r != '\n' {
			return -1
		}
		return r
	}, c)
	c = strings.TrimSpace(c)
	if strings.HasPrefix(c, "=\"") && strings.HasSuffix(c, "\"") && len(c) >= 3 {
		c = c[2 : len(c)-1]
	}
	return strings.TrimSpace(c)
}

func limparTodas(cel []string) []string {
	out := make([]string, len(cel))
	for i, c := range cel {
		out[i] = limparCelula(c)
	}
	return out
}

// nomesUnicos deixa cada cabeçalho único ("Telefone", "Telefone (2)") e dá
// nome a coluna sem título: o mapeamento é por índice, mas a tela precisa
// mostrar algo que a pessoa reconheça.
func nomesUnicos(cab []string) []string {
	out := make([]string, len(cab))
	vistos := map[string]int{}
	for i, c := range cab {
		if c == "" {
			c = "Coluna " + nomeDeColuna(i)
		}
		k := strings.ToLower(c)
		vistos[k]++
		if vistos[k] > 1 {
			c = c + " (" + itoa(vistos[k]) + ")"
		}
		out[i] = c
	}
	return out
}

// nomeDeColuna é a letra da coluna como no Excel: 0 → A, 25 → Z, 26 → AA.
func nomeDeColuna(i int) string {
	s := ""
	for i++; i > 0; i = (i - 1) / 26 {
		s = string(rune('A'+(i-1)%26)) + s
	}
	return s
}

func primeirasLinhas(texto string, n int) string {
	var b strings.Builder
	for i, l := range strings.SplitN(texto, "\n", n+1) {
		if i == n {
			break
		}
		b.WriteString(l)
		b.WriteByte('\n')
	}
	return b.String()
}

func algumaPreenchida(cel []string) bool {
	for _, c := range cel {
		if strings.TrimSpace(c) != "" {
			return true
		}
	}
	return false
}

func contaDigitos(s string) int {
	n := 0
	for _, r := range s {
		if r >= '0' && r <= '9' {
			n++
		}
	}
	return n
}

func plural(n int, um, varios string) string {
	if n == 1 {
		return "1 " + um
	}
	return itoa(n) + " " + varios
}

func itoa(n int) string { return strconv.Itoa(n) }
