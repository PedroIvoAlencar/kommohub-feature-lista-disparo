package account

import (
	"slices"
	"testing"
)

// TestNormalizarTelefoneBR: o telefone como gente escreve em planilha vira a
// grafia de armazenamento — ou um erro que diz o que fazer.
func TestNormalizarTelefoneBR(t *testing.T) {
	casos := []struct {
		nome, bruto, ddd string
		quer             string
		fixo, estrang    bool
		varios           bool
		erro             string
	}{
		{nome: "celular formatado", bruto: "(11) 98888-7777", quer: "5511988887777"},
		{nome: "com +55", bruto: "+55 11 98888-7777", quer: "5511988887777"},
		{nome: "com 55 sem +", bruto: "5511988887777", quer: "5511988887777"},
		{nome: "truque do Excel", bruto: `="011988887777"`, quer: "5511988887777"},
		{nome: "prefixo de tronco com operadora", bruto: "0 21 11 98888-7777", quer: "5511988887777"},
		{nome: "00 de discagem externa, número do Brasil", bruto: "005511988887777", quer: "5511988887777"},
		{nome: "celular antigo ganha o nove", bruto: "(31) 8888-7777", quer: "5531988887777"},
		{nome: "12 dígitos com 55 e celular antigo", bruto: "553188887777", quer: "5531988887777"},
		{nome: "fixo continua fixo", bruto: "(11) 3333-4444", quer: "551133334444", fixo: true},
		{nome: "DDD 55 nacional não é código de país", bruto: "55 99988-7766", quer: "5555999887766"},
		{nome: "sem DDD com padrão", bruto: "98888-7777", ddd: "83", quer: "5583988887777"},
		{nome: "vários números: fica o primeiro", bruto: "11 98888-7777 / 11 97777-6666", quer: "5511988887777", varios: true},
		{nome: "vários com 'ou'", bruto: "(11) 98888-7777 ou (11) 3333-4444", quer: "5511988887777", varios: true},
		{nome: "estrangeiro com +", bruto: "+1 415 555 0100", quer: "14155550100", estrang: true},
		{nome: "vazio", bruto: "  ", erro: "telefone_vazio"},
		{nome: "notação científica", bruto: "5,5119E+12", erro: "notacao_cientifica"},
		{nome: "sem DDD e sem padrão", bruto: "98888-7777", erro: "sem_ddd"},
		{nome: "DDD inexistente", bruto: "(20) 98888-7777", erro: "ddd_invalido"},
		{nome: "curto demais", bruto: "12345", erro: "telefone_invalido"},
		{nome: "assinante que não é celular nem fixo", bruto: "(11) 1888-7777", erro: "telefone_invalido"},
		{nome: "texto sem número", bruto: "não tem", erro: "telefone_invalido"},
	}
	for _, c := range casos {
		t.Run(c.nome, func(t *testing.T) {
			got, err := NormalizarTelefoneBR(c.bruto, c.ddd)
			if c.erro != "" {
				if err == nil || err.Codigo != c.erro {
					t.Fatalf("NormalizarTelefoneBR(%q) = %+v, %v; queria erro %s", c.bruto, got, err, c.erro)
				}
				return
			}
			if err != nil {
				t.Fatalf("NormalizarTelefoneBR(%q): erro inesperado %s", c.bruto, err.Codigo)
			}
			if got.Digitos != c.quer || got.Fixo != c.fixo || got.Estrangeiro != c.estrang || got.VariosNumeros != c.varios {
				t.Errorf("NormalizarTelefoneBR(%q) = %+v, queria %s fixo=%v estrangeiro=%v varios=%v",
					c.bruto, got, c.quer, c.fixo, c.estrang, c.varios)
			}
		})
	}
}

// TestChaveTelefone: o celular com e sem o nono dígito têm a MESMA chave; fixo
// e estrangeiro nunca ganham dígito inventado.
func TestChaveTelefone(t *testing.T) {
	casos := []struct{ fone, quer string }{
		{"553188887777", "5531988887777"},  // celular sem o 9 (como o WhatsApp manda)
		{"5531988887777", "5531988887777"}, // já na forma atual
		{"551133334444", "551133334444"},   // fixo: 12 dígitos, começa em 3
		{"14155550100", "14155550100"},     // estrangeiro
		{"+55 (31) 8888-7777", "5531988887777"},
		{"", ""},
	}
	for _, c := range casos {
		if got := ChaveTelefone(c.fone); got != c.quer {
			t.Errorf("ChaveTelefone(%q) = %q, queria %q", c.fone, got, c.quer)
		}
	}
}

// TestVariantesDeConversa: só com e sem o nono dígito — nunca o miolo de 8
// dígitos, que casaria o mesmo final em DDDs diferentes.
func TestVariantesDeConversa(t *testing.T) {
	casos := []struct {
		fone string
		quer []string
	}{
		{"5531988887777", []string{"5531988887777", "553188887777"}},
		{"553188887777", []string{"553188887777", "5531988887777"}},
		{"551133334444", []string{"551133334444"}},   // fixo não ganha 9
		{"5511912345678", []string{"5511912345678"}}, // 9 seguido de 1: não existia sem o 9
		{"14155550100", []string{"14155550100"}},
		{"", nil},
	}
	for _, c := range casos {
		got := VariantesDeConversa(c.fone)
		if !slices.Equal(got, c.quer) {
			t.Errorf("VariantesDeConversa(%q) = %v, queria %v", c.fone, got, c.quer)
		}
		for _, v := range got {
			if len(v) == 8 {
				t.Errorf("VariantesDeConversa(%q) devolveu o miolo de 8 dígitos %q", c.fone, v)
			}
		}
	}
}
