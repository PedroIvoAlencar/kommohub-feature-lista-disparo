package importacao

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

// utf16le monta o que o Excel grava em "Texto Unicode": BOM FF FE e cada
// caractere em dois bytes little endian.
func utf16le(s string) []byte {
	out := []byte{0xFF, 0xFE}
	for _, r := range s {
		out = append(out, byte(r), byte(r>>8))
	}
	return out
}

func TestLerPlanilha(t *testing.T) {
	casos := []struct {
		nome       string
		dados      []byte
		dica       Dica
		encoding   string
		delim      string
		cabecalhos []string
		linhas     [][]string
		numeros    []int // números das linhas de dados no arquivo
		aviso      string
	}{
		{
			nome:       "UTF-8 com BOM e ponto e vírgula",
			dados:      []byte("\xEF\xBB\xBFNome;Telefone;Cidade\nJoão;(11) 98888-7777;São Paulo\n"),
			encoding:   UTF8,
			delim:      ";",
			cabecalhos: []string{"Nome", "Telefone", "Cidade"},
			linhas:     [][]string{{"João", "(11) 98888-7777", "São Paulo"}},
			numeros:    []int{2},
		},
		{
			nome:       "Windows-1252 do Excel pt-BR",
			dados:      []byte("Nome;Observa\xE7\xE3o\nConcei\xE7\xE3o;Ligar amanh\xE3\n"),
			encoding:   Windows1252,
			delim:      ";",
			cabecalhos: []string{"Nome", "Observação"},
			linhas:     [][]string{{"Conceição", "Ligar amanhã"}},
		},
		{
			nome:       "UTF-16 com tab (Texto Unicode do Excel)",
			dados:      utf16le("Nome\tCelular\r\nAna\t11988887777\r\n"),
			encoding:   UTF16,
			delim:      "\t",
			cabecalhos: []string{"Nome", "Celular"},
			linhas:     [][]string{{"Ana", "11988887777"}},
		},
		{
			nome:       "sep= do Excel na primeira linha",
			dados:      []byte("sep=;\nNome;Telefone\nAna;11988887777\n"),
			encoding:   UTF8,
			delim:      ";",
			cabecalhos: []string{"Nome", "Telefone"},
			linhas:     [][]string{{"Ana", "11988887777"}},
			numeros:    []int{2},
		},
		{
			nome:       "vírgula com aspas protegendo vírgula no valor",
			dados:      []byte("Nome,Endereço,Telefone\n\"Silva, Ana\",\"Rua A, 10\",11988887777\n"),
			encoding:   UTF8,
			delim:      ",",
			cabecalhos: []string{"Nome", "Endereço", "Telefone"},
			linhas:     [][]string{{"Silva, Ana", "Rua A, 10", "11988887777"}},
		},
		{
			nome:       "ponto e vírgula com decimal em vírgula não vira coluna a mais",
			dados:      []byte("Nome;Valor;Telefone\nAna;1.234,56;11988887777\nBia;99,90;11977776666\n"),
			encoding:   UTF8,
			delim:      ";",
			cabecalhos: []string{"Nome", "Valor", "Telefone"},
			linhas:     [][]string{{"Ana", "1.234,56", "11988887777"}, {"Bia", "99,90", "11977776666"}},
		},
		{
			nome:       "linha de título acima do cabeçalho",
			dados:      []byte("Leads da feira de setembro\n\nNome;Telefone\nAna;11988887777\n"),
			encoding:   UTF8,
			delim:      ";",
			cabecalhos: []string{"Nome", "Telefone"},
			linhas:     [][]string{{"Ana", "11988887777"}},
			numeros:    []int{4},
		},
		{
			nome:       "sem cabeçalho: a primeira linha já é dado",
			dados:      []byte("Ana;11988887777\nBia;11977776666\n"),
			encoding:   UTF8,
			delim:      ";",
			cabecalhos: []string{"Coluna A", "Coluna B"},
			linhas:     [][]string{{"Ana", "11988887777"}, {"Bia", "11977776666"}},
			numeros:    []int{1, 2},
			aviso:      "não parece ter linha de cabeçalho",
		},
		{
			nome:       "linhas tortas: curta completa, longa corta com aviso",
			dados:      []byte("Nome;Telefone;Cidade\nAna;11988887777\nBia;11977776666;Recife;extra\n"),
			encoding:   UTF8,
			delim:      ";",
			cabecalhos: []string{"Nome", "Telefone", "Cidade"},
			linhas:     [][]string{{"Ana", "11988887777", ""}, {"Bia", "11977776666", "Recife"}},
			aviso:      "mais colunas que o cabeçalho",
		},
		{
			nome:       "truque do Excel e espaço inseparável",
			dados:      []byte("Nome;Telefone\n\xC2\xA0Ana\xC2\xA0;=\"011988887777\"\n"),
			encoding:   UTF8,
			delim:      ";",
			cabecalhos: []string{"Nome", "Telefone"},
			linhas:     [][]string{{"Ana", "011988887777"}},
		},
		{
			nome:       "cabeçalhos repetidos e vazios ganham nome",
			dados:      []byte("Telefone;Telefone;\n11988887777;11977776666;x\n"),
			encoding:   UTF8,
			delim:      ";",
			cabecalhos: []string{"Telefone", "Telefone (2)", "Coluna C"},
			linhas:     [][]string{{"11988887777", "11977776666", "x"}},
		},
		{
			nome:       "dica força delimitador e linha do cabeçalho",
			dados:      []byte("titulo|x\nNome|Telefone\nAna|11988887777\n"),
			dica:       Dica{Delimitador: "|", LinhaCabecalho: 2},
			encoding:   UTF8,
			delim:      "|",
			cabecalhos: []string{"Nome", "Telefone"},
			linhas:     [][]string{{"Ana", "11988887777"}},
			numeros:    []int{3},
		},
	}
	for _, c := range casos {
		t.Run(c.nome, func(t *testing.T) {
			tab, err := LerPlanilha(c.dados, c.dica)
			if err != nil {
				t.Fatalf("LerPlanilha: %v", err)
			}
			if tab.Encoding != c.encoding {
				t.Errorf("encoding = %q, queria %q", tab.Encoding, c.encoding)
			}
			if tab.Delimitador != c.delim {
				t.Errorf("delimitador = %q, queria %q", tab.Delimitador, c.delim)
			}
			if !slices.Equal(tab.Cabecalhos, c.cabecalhos) {
				t.Errorf("cabeçalhos = %q, queria %q", tab.Cabecalhos, c.cabecalhos)
			}
			if len(tab.Linhas) != len(c.linhas) {
				t.Fatalf("linhas = %d, queria %d: %+v", len(tab.Linhas), len(c.linhas), tab.Linhas)
			}
			for i, l := range tab.Linhas {
				if !slices.Equal(l.Celulas, c.linhas[i]) {
					t.Errorf("linha %d = %q, queria %q", i, l.Celulas, c.linhas[i])
				}
				if c.numeros != nil && l.Numero != c.numeros[i] {
					t.Errorf("linha %d está no arquivo em %d, queria %d", i, l.Numero, c.numeros[i])
				}
			}
			if c.aviso != "" && !strings.Contains(strings.Join(tab.Avisos, " | "), c.aviso) {
				t.Errorf("avisos = %q, queria algo com %q", tab.Avisos, c.aviso)
			}
		})
	}
}

func TestLerPlanilhaRecusa(t *testing.T) {
	muitas := strings.Builder{}
	muitas.WriteString("Nome;Telefone\n")
	for range TetoLinhas + 1 {
		muitas.WriteString("Ana;11988887777\n")
	}
	casos := []struct {
		nome  string
		dados []byte
		erro  error
	}{
		{"xlsx pela assinatura", []byte("PK\x03\x04resto do zip"), ErrPlanilhaExcel},
		{"xls antigo pela assinatura", []byte{0xD0, 0xCF, 0x11, 0xE0, 0xA1}, ErrPlanilhaExcel},
		{"vazio", []byte("\n\n  \n"), ErrVazia},
		{"só cabeçalho", []byte("Nome;Telefone\n"), ErrVazia},
		{"linhas demais", []byte(muitas.String()), ErrLinhasDemais},
	}
	for _, c := range casos {
		t.Run(c.nome, func(t *testing.T) {
			if _, err := LerPlanilha(c.dados, Dica{}); !errors.Is(err, c.erro) {
				t.Errorf("erro = %v, queria %v", err, c.erro)
			}
		})
	}
}
