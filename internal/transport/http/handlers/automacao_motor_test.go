package handlers

import (
	"testing"
	"time"

	"github.com/google/uuid"
	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/agenciabs7/kommohub/api/gen"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
)

func pStr(s string) *string                 { return &s }
func pBool(b bool) *bool                    { return &b }
func pUUID(u uuid.UUID) *openapi_types.UUID { return &u }

var (
	tagVip   = uuid.New()
	tagFrio  = uuid.New()
	funilA   = uuid.New()
	etapaX   = uuid.New()
	etapaY   = uuid.New()
	campoCPF = uuid.New()
)

// contexto de exemplo: um lead "João" na etapa X do funil A, com a tag VIP, que
// mandou "quero um orçamento", 30h sem resposta, CPF preenchido.
func ctxExemplo() contextoAutomacao {
	return contextoAutomacao{
		Mensagem:         "Quero um Orçamento",
		NomeLead:         "João da Silva",
		HorasSemResposta: 30,
		TagsAtuais:       map[uuid.UUID]bool{tagVip: true},
		FunilID:          funilA,
		EtapaID:          etapaX,
		EtapaAnteriorID:  etapaY,
		Campos:           map[uuid.UUID]string{campoCPF: "123.456.789-00"},
	}
}

func TestAvaliarCondicoes(t *testing.T) {
	casos := []struct {
		nota  string
		conds []gen.AutomationCondition
		quer  bool
	}{
		{"lista vazia dispara sempre", nil, true},
		{
			"mensagem contém (ignora caixa por padrão)",
			[]gen.AutomationCondition{{Field: gen.ConditionFieldMensagem, Operator: gen.Contains, Value: pStr("orçamento")}},
			true,
		},
		{
			"mensagem contém com case_sensitive não bate na caixa errada",
			[]gen.AutomationCondition{{Field: gen.ConditionFieldMensagem, Operator: gen.Contains, Value: pStr("orçamento"), CaseSensitive: pBool(true)}},
			false,
		},
		{
			"nome é diferente de",
			[]gen.AutomationCondition{{Field: gen.ConditionFieldNome, Operator: gen.Ne, Value: pStr("Maria")}},
			true,
		},
		{
			"campo personalizado contém",
			[]gen.AutomationCondition{{Field: gen.ConditionFieldCampo, Operator: gen.Contains, Value: pStr("123.456"), FieldID: pUUID(campoCPF)}},
			true,
		},
		{
			"horas >= 24 (lead sumiu)",
			[]gen.AutomationCondition{{Field: gen.ConditionFieldHoras, Operator: gen.Gte, Value: pStr("24")}},
			true,
		},
		{
			"horas <= 24 não bate com 30h",
			[]gen.AutomationCondition{{Field: gen.ConditionFieldHoras, Operator: gen.Lte, Value: pStr("24")}},
			false,
		},
		{
			"tag presente (eq = tem a tag)",
			[]gen.AutomationCondition{{Field: gen.ConditionFieldTag, Operator: gen.Eq, TagID: pUUID(tagVip)}},
			true,
		},
		{
			"tag ausente com eq falha",
			[]gen.AutomationCondition{{Field: gen.ConditionFieldTag, Operator: gen.Eq, TagID: pUUID(tagFrio)}},
			false,
		},
		{
			"tag ausente com ne passa (não tem a tag)",
			[]gen.AutomationCondition{{Field: gen.ConditionFieldTag, Operator: gen.Ne, TagID: pUUID(tagFrio)}},
			true,
		},
		{
			"funil é o A",
			[]gen.AutomationCondition{{Field: gen.ConditionFieldFunil, Operator: gen.Eq, PipelineID: pUUID(funilA)}},
			true,
		},
		{
			"etapa é a X",
			[]gen.AutomationCondition{{Field: gen.ConditionFieldEtapa, Operator: gen.Eq, StageID: pUUID(etapaX)}},
			true,
		},
		{
			"etapa anterior é a Y",
			[]gen.AutomationCondition{{Field: gen.ConditionFieldEtapaAnterior, Operator: gen.Eq, StageID: pUUID(etapaY)}},
			true,
		},
		{
			"E lógico: uma condição falha derruba tudo",
			[]gen.AutomationCondition{
				{Field: gen.ConditionFieldMensagem, Operator: gen.Contains, Value: pStr("orçamento")},
				{Field: gen.ConditionFieldTag, Operator: gen.Eq, TagID: pUUID(tagFrio)},
			},
			false,
		},
		{
			"E lógico: todas batem",
			[]gen.AutomationCondition{
				{Field: gen.ConditionFieldMensagem, Operator: gen.Contains, Value: pStr("orçamento")},
				{Field: gen.ConditionFieldHoras, Operator: gen.Gte, Value: pStr("24")},
				{Field: gen.ConditionFieldTag, Operator: gen.Eq, TagID: pUUID(tagVip)},
			},
			true,
		},
		{
			"operador sem sentido no tipo (gte em texto) não dispara",
			[]gen.AutomationCondition{{Field: gen.ConditionFieldNome, Operator: gen.Gte, Value: pStr("João")}},
			false,
		},
		{
			"horas com valor não numérico não dispara",
			[]gen.AutomationCondition{{Field: gen.ConditionFieldHoras, Operator: gen.Gte, Value: pStr("vinte")}},
			false,
		},
	}

	ctx := ctxExemplo()
	for _, c := range casos {
		t.Run(c.nota, func(t *testing.T) {
			if got := avaliarCondicoes(c.conds, ctx); got != c.quer {
				t.Fatalf("avaliarCondicoes = %v, queria %v", got, c.quer)
			}
		})
	}
}

// Blocos: dentro do bloco vale E, entre blocos vale OU. O acervo inteiro está
// gravado sem bloco nenhum, e precisa continuar sendo um E de tudo.
func TestBlocosDeCondicaoEOu(t *testing.T) {
	quente := uuid.New()
	etapa := uuid.New()
	ctx := contextoAutomacao{
		TagsAtuais: map[uuid.UUID]bool{quente: true},
		EtapaID:    uuid.New(), // etapa DIFERENTE da exigida
		Agora:      time.Now(),
	}
	naEtapa := gen.AutomationCondition{
		Field: gen.ConditionFieldEtapa, Operator: gen.Eq, StageID: pUUID(etapa),
	}
	tagQuente := gen.AutomationCondition{
		Field: gen.ConditionFieldTag, Operator: gen.Eq, TagID: pUUID(quente),
	}

	// Sem bloco: E de tudo. A etapa não bate, então a regra não dispara.
	if avaliarCondicoes([]gen.AutomationCondition{naEtapa, tagQuente}, ctx) {
		t.Error("sem bloco deveria ser E: a etapa não bate, a regra não podia disparar")
	}

	// Em blocos diferentes: OU. A tag sozinha basta.
	bloco0, bloco1 := 0, 1
	naEtapa.Grupo, tagQuente.Grupo = &bloco0, &bloco1
	if !avaliarCondicoes([]gen.AutomationCondition{naEtapa, tagQuente}, ctx) {
		t.Error("blocos diferentes deveriam ser OU: a tag bate, a regra tinha de disparar")
	}

	// Duas condições no MESMO bloco voltam a ser E — e o bloco falha inteiro.
	tagQuente.Grupo = &bloco0
	if avaliarCondicoes([]gen.AutomationCondition{naEtapa, tagQuente}, ctx) {
		t.Error("mesmo bloco é E: com a etapa fora, o bloco inteiro devia falhar")
	}
}

// Condições sobre o resumo que a IA já gerou.
func TestCondicoesDeResumo(t *testing.T) {
	comResumo := contextoAutomacao{
		Resumo: &dbv1.Summary{
			Intent: "quer orçamento de laser", Objections: "achou caro",
			Sentiment: "neg", AuditStatus: "Violação",
		},
		Agora: time.Now(),
	}

	casos := []struct {
		nome    string
		cond    gen.AutomationCondition
		querido bool
	}{
		{"intenção contém", gen.AutomationCondition{
			Field: gen.ConditionFieldResumoIntencao, Operator: gen.Contains, Value: pStr("orçamento")}, true},
		{"objeção contém", gen.AutomationCondition{
			Field: gen.ConditionFieldResumoObjecoes, Operator: gen.Contains, Value: pStr("caro")}, true},
		{"sentimento negativo", gen.AutomationCondition{
			Field: gen.ConditionFieldResumoSentimento, Operator: gen.Eq, Value: pStr("negativo")}, true},
		{"sentimento positivo não bate", gen.AutomationCondition{
			Field: gen.ConditionFieldResumoSentimento, Operator: gen.Eq, Value: pStr("positivo")}, false},
		{"auditoria sem acento e em minúscula", gen.AutomationCondition{
			Field: gen.ConditionFieldResumoAuditoria, Operator: gen.Eq, Value: pStr("violacao")}, true},
	}
	for _, c := range casos {
		if got := avaliarCondicao(c.cond, comResumo); got != c.querido {
			t.Errorf("%s: %v, queria %v", c.nome, got, c.querido)
		}
	}

	// Conversa SEM resumo não casa com nada — nem com `ne`. Senão "sentimento
	// diferente de positivo" pegaria toda conversa que a IA ainda não resumiu.
	semResumo := contextoAutomacao{Agora: time.Now()}
	ne := gen.AutomationCondition{
		Field: gen.ConditionFieldResumoSentimento, Operator: gen.Ne, Value: pStr("positivo"),
	}
	if avaliarCondicao(ne, semResumo) {
		t.Error("conversa sem resumo casou com \"sentimento ne positivo\"; não devia")
	}
}

func TestCondicaoDeResponsavel(t *testing.T) {
	ctx := contextoAutomacao{ResponsavelID: 77, Agora: time.Now()}
	setenta7, outro := int64(77), int64(88)

	eq := gen.AutomationCondition{Field: gen.ConditionFieldResponsavel, Operator: gen.Eq, ResponsibleUserID: &setenta7}
	if !avaliarCondicao(eq, ctx) {
		t.Error("responsável 77 não casou com eq 77")
	}
	ne := gen.AutomationCondition{Field: gen.ConditionFieldResponsavel, Operator: gen.Ne, ResponsibleUserID: &outro}
	if !avaliarCondicao(ne, ctx) {
		t.Error("responsável 77 não casou com ne 88")
	}
	// Sem responsável conhecido (card não lido, CRM fora), nada casa: melhor não
	// disparar do que direcionar o lead errado.
	vazio := contextoAutomacao{Agora: time.Now()}
	if avaliarCondicao(eq, vazio) {
		t.Error("responsável desconhecido casou com eq; não devia")
	}
}
