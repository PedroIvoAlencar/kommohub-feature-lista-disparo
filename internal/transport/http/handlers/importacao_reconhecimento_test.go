package handlers

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/agenciabs7/kommohub/api/gen"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
)

// catalogoDeTeste é uma conta com dois funis (os dois têm etapa "Novo"), três
// campos na ficha e duas pessoas na equipe.
func catalogoDeTeste() (catalogoDaImportacao, map[string]uuid.UUID) {
	ids := map[string]uuid.UUID{
		"funilVendas": uuid.New(), "funilPos": uuid.New(),
		"novoVendas": uuid.New(), "proposta": uuid.New(), "novoPos": uuid.New(),
		"interesse": uuid.New(), "renda": uuid.New(), "nascimento": uuid.New(), "email": uuid.New(),
		"karol": uuid.New(), "ana": uuid.New(),
	}
	sp, _ := time.LoadLocation("America/Sao_Paulo")
	opcoes, _ := json.Marshal([]string{"Casa", "Apartamento", "Terreno"})
	return catalogoDaImportacao{
		funis: []dbv1.Pipeline{
			{ID: ids["funilVendas"], Name: "Vendas"},
			{ID: ids["funilPos"], Name: "Pós-venda"},
		},
		etapas: []dbv1.PipelineStage{
			{ID: ids["novoVendas"], PipelineID: ids["funilVendas"], Name: "Novo"},
			{ID: ids["proposta"], PipelineID: ids["funilVendas"], Name: "Proposta enviada"},
			{ID: ids["novoPos"], PipelineID: ids["funilPos"], Name: "Novo"},
		},
		campos: []dbv1.CustomField{
			{ID: ids["interesse"], Name: "Tipo de imóvel", FieldType: "select", Enums: opcoes},
			{ID: ids["renda"], Name: "Renda mensal", FieldType: "number", Enums: json.RawMessage(`[]`)},
			{ID: ids["nascimento"], Name: "Data de nascimento", FieldType: "date", Enums: json.RawMessage(`[]`)},
			{ID: ids["email"], Name: "E-mail", FieldType: "text", Enums: json.RawMessage(`[]`)},
		},
		membros: []dbv1.ListarElegiveisV1Row{
			{UserID: ids["karol"], Name: "Karol Carvalho", Email: "karol@agencia.com"},
			{UserID: ids["ana"], Name: "Ana Paula", Email: "ana@agencia.com"},
		},
		numerosDaCasa: map[string]bool{"5583999990000": true},
		local:         sp,
	}, ids
}

func sugestao(t *testing.T, cols []gen.ImportColumn, cabecalho string) *gen.ImportSuggestion {
	t.Helper()
	for _, c := range cols {
		if c.Header == cabecalho {
			return c.Suggestion
		}
	}
	t.Fatalf("coluna %q não existe", cabecalho)
	return nil
}

func TestReconhecerColunas(t *testing.T) {
	cat, ids := catalogoDeTeste()
	cab := []string{"Nome do Cliente", "WhatsApp", "Etapa", "Vendedor", "Imóvel desejado", "Renda", "E-mail", "Observação", "Coluna H"}
	linhas := [][]string{
		{"Maria Souza", "(83) 98888-7777", "Proposta enviada", "Karol", "Casa", "R$ 5.000,00", "maria@x.com", "ligar à tarde", "5583977776666"},
		{"João Lima", "83 97777-6666", "Proposta enviada", "Ana Paula", "Apartamento", "3200", "joao@x.com", "", "5583966665555"},
		{"Pedro Alves", "8396666-5555", "Proposta enviada", "karol@agencia.com", "Terreno", "", "", "", "5583955554444"},
	}
	cols := reconhecerColunas(cab, linhas, cat)

	casos := []struct {
		cabecalho string
		kind      gen.ImportTargetKind
		campo     string
	}{
		{"Nome do Cliente", "name", ""},
		{"WhatsApp", "phone", ""},
		{"Etapa", "stage", ""},
		{"Vendedor", "assignee", ""},
		{"Imóvel desejado", "field", "interesse"}, // pelo conteúdo: opções do select
		{"Renda", "field", "renda"},               // o cabeçalho está contido no nome do campo
		{"E-mail", "field", "email"},
	}
	for _, c := range casos {
		s := sugestao(t, cols, c.cabecalho)
		if s == nil {
			t.Errorf("%q ficou sem sugestão, queria %s", c.cabecalho, c.kind)
			continue
		}
		if s.Target.Kind != c.kind {
			t.Errorf("%q sugerido como %s (%s), queria %s", c.cabecalho, s.Target.Kind, s.Reason, c.kind)
			continue
		}
		if c.campo != "" && (s.Target.FieldID == nil || *s.Target.FieldID != ids[c.campo]) {
			t.Errorf("%q sugerido para o campo errado: %v", c.cabecalho, s.Target.FieldID)
		}
	}
	// Um destino por coluna, uma coluna por destino: "Coluna H" também tem
	// telefones, mas o telefone já foi para "WhatsApp" (nome + conteúdo).
	if s := sugestao(t, cols, "Coluna H"); s != nil && s.Target.Kind == "phone" {
		t.Errorf("duas colunas sugeridas como telefone")
	}
	if s := sugestao(t, cols, "Observação"); s != nil {
		t.Errorf("Observação não casa com nada, sugerido %s", s.Target.Kind)
	}
	// As amostras e o preenchimento ajudam quem confere.
	for _, c := range cols {
		if c.Header == "Renda" && (len(c.Samples) != 2 || c.FillRate < 0.6 || c.FillRate > 0.7) {
			t.Errorf("Renda: amostras %v, preenchimento %.2f", c.Samples, c.FillRate)
		}
	}
}

func TestReconhecerEmailSemCampoSugereIgnorarComMotivo(t *testing.T) {
	cat, _ := catalogoDeTeste()
	cat.campos = cat.campos[:3] // sem o campo E-mail
	cols := reconhecerColunas([]string{"Telefone", "Email"},
		[][]string{{"83988887777", "a@b.com"}, {"83977776666", "c@d.com"}}, cat)
	s := sugestao(t, cols, "Email")
	if s == nil || s.Target.Kind != "ignore" || !strings.Contains(s.Reason, "crie um em Campos") {
		t.Errorf("e-mail sem campo devia ser ignorado com o motivo, veio %+v", s)
	}
}

func mapear(t *testing.T, cat catalogoDaImportacao, nCol int, m []gen.ImportColumnMapping, op gen.ImportOptions) mapeamentoResolvido {
	t.Helper()
	r, err := resolverMapeamento(m, op, nCol, cat)
	if err != nil {
		t.Fatalf("resolverMapeamento: %v", err)
	}
	return r
}

func alvo(kind gen.ImportTargetKind) gen.ImportTarget { return gen.ImportTarget{Kind: kind} }

func alvoCampo(id uuid.UUID) gen.ImportTarget { return gen.ImportTarget{Kind: "field", FieldID: &id} }

func codigos(ps []gen.ImportProblem) string {
	var out []string
	for _, p := range ps {
		out = append(out, p.Code)
	}
	return strings.Join(out, ",")
}

func TestInterpretarLinha(t *testing.T) {
	cat, ids := catalogoDeTeste()
	m := mapear(t, cat, 7, []gen.ImportColumnMapping{
		{ColumnIndex: 0, Target: alvo("name")},
		{ColumnIndex: 1, Target: alvo("phone")},
		{ColumnIndex: 2, Target: alvo("stage")},
		{ColumnIndex: 3, Target: alvo("assignee")},
		{ColumnIndex: 4, Target: alvoCampo(ids["interesse"])},
		{ColumnIndex: 5, Target: alvoCampo(ids["renda"])},
		{ColumnIndex: 6, Target: alvoCampo(ids["nascimento"])},
	}, gen.ImportOptions{})

	t.Run("linha completa", func(t *testing.T) {
		l := interpretarLinha([]string{"Maria", "(83) 8888-7777", "proposta ENVIADA", "Karol", "casa", "R$ 1.234,56", "15/03/1985"}, 2, m, cat)
		if l.Invalida || l.Telefone != "5583988887777" || l.Chave != "5583988887777" || l.Nome != "Maria" {
			t.Fatalf("linha = %+v", l)
		}
		if l.Etapa == nil || l.Etapa.ID != ids["proposta"] || l.FunilNome != "Vendas" {
			t.Errorf("etapa = %+v funil %q", l.Etapa, l.FunilNome)
		}
		if l.Responsavel == nil || *l.Responsavel != ids["karol"] {
			t.Errorf("responsável = %v", l.Responsavel)
		}
		if l.Campos[ids["interesse"]] != "Casa" || l.Campos[ids["renda"]] != "1234.56" || l.Campos[ids["nascimento"]] != "15/03/1985" {
			t.Errorf("campos = %v", l.Campos)
		}
		if len(l.Problemas) != 0 {
			t.Errorf("problemas inesperados: %v", codigos(l.Problemas))
		}
	})

	t.Run("célula vazia não vira valor e valor ruim cai só no campo", func(t *testing.T) {
		l := interpretarLinha([]string{"", "83988887777", "", "", "Chácara", "", "ontem"}, 3, m, cat)
		if l.Invalida {
			t.Fatal("valor ruim num campo derrubou a linha")
		}
		if len(l.Campos) != 0 {
			t.Errorf("campos vazios ou inválidos viraram valor: %v", l.Campos)
		}
		if got := codigos(l.Problemas); got != "valor_invalido,valor_invalido" {
			t.Errorf("problemas = %s", got)
		}
		if l.Etapa != nil || l.Responsavel != nil {
			t.Error("célula vazia de etapa/responsável virou valor")
		}
	})

	t.Run("telefone inválido derruba a linha", func(t *testing.T) {
		l := interpretarLinha([]string{"Zé", "5,5E+12", "", "", "", "", ""}, 4, m, cat)
		if !l.Invalida || codigos(l.Problemas) != "notacao_cientifica" {
			t.Errorf("linha = %+v problemas %s", l, codigos(l.Problemas))
		}
	})

	t.Run("número da equipe é pulado", func(t *testing.T) {
		l := interpretarLinha([]string{"Equipe", "83 99999-0000", "", "", "", "", ""}, 5, m, cat)
		if !l.DaCasa {
			t.Errorf("número da casa não foi marcado: %s", codigos(l.Problemas))
		}
	})

	t.Run("etapa ambígua e desconhecida viram problema, não chute", func(t *testing.T) {
		l := interpretarLinha([]string{"", "83988887777", "Novo", "Fulano", "", "", ""}, 6, m, cat)
		if l.Etapa != nil {
			t.Errorf("etapa \"Novo\" existe em dois funis e foi escolhida %v", l.Etapa.PipelineID)
		}
		if got := codigos(l.Problemas); got != "etapa_ambigua,responsavel_desconhecido" {
			t.Errorf("problemas = %s", got)
		}
	})

	t.Run("etapa ambígua desempata pelo funil da etapa padrão", func(t *testing.T) {
		padrao := ids["novoPos"]
		m2 := mapear(t, cat, 7, []gen.ImportColumnMapping{
			{ColumnIndex: 1, Target: alvo("phone")},
			{ColumnIndex: 2, Target: alvo("stage")},
		}, gen.ImportOptions{DefaultStageID: &padrao})
		l := interpretarLinha([]string{"", "83988887777", "Novo", "", "", "", ""}, 7, m2, cat)
		if l.Etapa == nil || l.Etapa.ID != ids["novoPos"] {
			t.Errorf("etapa = %+v, queria o Novo do Pós-venda", l.Etapa)
		}
	})

	t.Run("valor desconhecido traduzido na revisão", func(t *testing.T) {
		proposta := ids["proposta"]
		m2 := mapear(t, cat, 7, []gen.ImportColumnMapping{
			{ColumnIndex: 1, Target: alvo("phone")},
			{ColumnIndex: 2, Target: alvo("stage")},
		}, gen.ImportOptions{StageValues: []gen.ImportValueMap{{Value: "Em negociação", ID: &proposta}}})
		l := interpretarLinha([]string{"", "83988887777", "em negociacao", "", "", "", ""}, 8, m2, cat)
		if l.Etapa == nil || l.Etapa.ID != proposta {
			t.Errorf("etapa = %+v", l.Etapa)
		}
	})
}

func TestResolverMapeamentoRecusa(t *testing.T) {
	cat, ids := catalogoDeTeste()
	casos := []struct {
		nome string
		m    []gen.ImportColumnMapping
		quer string
	}{
		{"sem telefone", []gen.ImportColumnMapping{{ColumnIndex: 0, Target: alvo("name")}}, "coluna do telefone"},
		{"dois telefones", []gen.ImportColumnMapping{{ColumnIndex: 0, Target: alvo("phone")}, {ColumnIndex: 1, Target: alvo("phone")}}, "só uma coluna"},
		{"coluna fora do arquivo", []gen.ImportColumnMapping{{ColumnIndex: 9, Target: alvo("phone")}}, "não existe"},
		{"campo que não existe", []gen.ImportColumnMapping{{ColumnIndex: 0, Target: alvo("phone")}, {ColumnIndex: 1, Target: alvoCampo(uuid.New())}}, "não existe mais"},
		{"campo com duas colunas", []gen.ImportColumnMapping{{ColumnIndex: 0, Target: alvo("phone")}, {ColumnIndex: 1, Target: alvoCampo(ids["renda"])}, {ColumnIndex: 2, Target: alvoCampo(ids["renda"])}}, "duas colunas"},
	}
	for _, c := range casos {
		t.Run(c.nome, func(t *testing.T) {
			_, err := resolverMapeamento(c.m, gen.ImportOptions{}, 3, cat)
			if err == nil || !strings.Contains(err.Error(), c.quer) {
				t.Errorf("erro = %v, queria algo com %q", err, c.quer)
			}
		})
	}
}

func TestNumeroBR(t *testing.T) {
	casos := map[string]string{"R$ 1.234,56": "1234.56", "1234,5": "1234.5", "1,234.56": "1234.56", "3200": "3200", "-12,5": "-12.5"}
	for in, quer := range casos {
		if got, ok := numeroBR(in); !ok || got != quer {
			t.Errorf("numeroBR(%q) = %q, %v; queria %q", in, got, ok, quer)
		}
	}
	if _, ok := numeroBR("dois mil"); ok {
		t.Error("texto virou número")
	}
}
