package handlers

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/agenciabs7/kommohub/api/gen"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
)

// BASE DA PIRÂMIDE — ficha do lead.
//
// São as funções puras que decidem o que vai para o CRM. Cada 400 que a
// reavaliação tomou em produção nasceu aqui, então é aqui que a rede é mais
// fechada: tipo do campo, formato de data, casamento de opção.

// saoPaulo é o fuso de trabalho das contas; datas sem hora são interpretadas
// nele, não em UTC.
func saoPaulo(t *testing.T) *time.Location {
	t.Helper()
	tz, err := time.LoadLocation("America/Sao_Paulo")
	if err != nil {
		t.Skipf("fuso indisponível neste ambiente: %v", err)
	}
	return tz
}

// TestTipoCanonicoCampo é a regressão da lacuna 13: em produção o field_type
// está gravado como RÓTULO em português ("Data", "Seleção"). Enquanto o código
// comparava com "date"/"select", todo campo caía em "texto" e ia cru para o
// Kommo — data tomava 400 InvalidDateFormat e opção nunca preenchia.
func TestTipoCanonicoCampo(t *testing.T) {
	casos := map[string]string{
		// o vocabulário canônico continua valendo
		"date": "date", "datetime": "datetime", "select": "select",
		"multiselect": "multiselect", "number": "number", "text": "text",
		// o que está DE FATO no banco de produção
		"Data": "date", "Seleção": "select", "Texto": "text",
		"Data e hora": "datetime", "Número": "number",
		// variações de caixa, acento e espaço
		"  data  ": "date", "SELEÇÃO": "select", "selecao": "select",
		"data/hora": "datetime", "numero": "number",
		// desconhecido é texto: nunca formata o que não entende
		"": "text", "coisa nova": "text",
	}
	for bruto, quer := range casos {
		if got := tipoCanonicoCampo(bruto); got != quer {
			t.Errorf("tipoCanonicoCampo(%q) = %q, queria %q", bruto, got, quer)
		}
	}
}

// TestFieldTypeDoContratoUsaMesmaNormalizacao garante que a tela e a gravação
// enxergam o MESMO tipo — divergir fazia o painel rotular "texto" um campo de
// data enquanto o PATCH tentava formatar como data.
func TestFieldTypeDoContratoUsaMesmaNormalizacao(t *testing.T) {
	casos := map[string]gen.FieldType{
		"Data":        gen.FieldTypeDate,
		"Data e hora": gen.FieldTypeDatetime,
		"Seleção":     gen.FieldTypeSelect,
		"Número":      gen.FieldTypeNumber,
		"Texto":       gen.FieldTypeText,
	}
	for bruto, quer := range casos {
		if got := fieldTypeDoContrato(bruto); got != quer {
			t.Errorf("fieldTypeDoContrato(%q) = %q, queria %q", bruto, got, quer)
		}
	}
}

func TestRotuloTipoOrientaOModelo(t *testing.T) {
	// O rótulo entra no prompt: se disser "texto" para um campo de data, o modelo
	// devolve texto livre e o valor é descartado depois.
	if got := rotuloTipo("Data"); got != "data AAAA-MM-DD" {
		t.Errorf("rotuloTipo(Data) = %q", got)
	}
	if got := rotuloTipo("Seleção"); got != "opção" {
		t.Errorf("rotuloTipo(Seleção) = %q", got)
	}
}

func TestParseDataAceitaOsFormatosDoModelo(t *testing.T) {
	tz := saoPaulo(t)
	casos := []struct {
		entrada  string
		querOK   bool
		comHora  bool
		ano, dia int
		hora     int
	}{
		{"2026-03-15", true, false, 2026, 15, 0},
		{"15/03/2026", true, false, 2026, 15, 0},
		{"15/3/2026", true, false, 2026, 15, 0},
		{"2026-03-15 14:30", true, true, 2026, 15, 14},
		{"2026-03-15T14:30:00", true, true, 2026, 15, 14},
		{"15/03/2026 14:30", true, true, 2026, 15, 14},
		{"amanhã de tarde", false, false, 0, 0, 0},
		{"", false, false, 0, 0, 0},
	}
	for _, c := range casos {
		got, comHora, ok := parseData(c.entrada, tz)
		if ok != c.querOK {
			t.Errorf("parseData(%q) ok=%v, queria %v", c.entrada, ok, c.querOK)
			continue
		}
		if !ok {
			continue
		}
		if comHora != c.comHora {
			t.Errorf("parseData(%q) comHora=%v, queria %v", c.entrada, comHora, c.comHora)
		}
		if got.Year() != c.ano || got.Day() != c.dia {
			t.Errorf("parseData(%q) = %s, queria dia %d/%d", c.entrada, got, c.dia, c.ano)
		}
		if c.comHora && got.Hour() != c.hora {
			t.Errorf("parseData(%q) hora=%d, queria %d", c.entrada, got.Hour(), c.hora)
		}
	}
}

// TestParseDataPrefereFormatoComHora trava a ordem dos formatos: se o formato
// só-data fosse tentado antes, "2026-03-15 14:30" casaria pela metade e a hora
// do agendamento se perderia silenciosamente.
func TestParseDataPrefereFormatoComHora(t *testing.T) {
	tz := saoPaulo(t)
	got, comHora, ok := parseData("2026-03-15 14:30", tz)
	if !ok || !comHora {
		t.Fatalf("não leu a hora: ok=%v comHora=%v", ok, comHora)
	}
	if got.Hour() != 14 || got.Minute() != 30 {
		t.Errorf("hora lida = %02d:%02d, queria 14:30", got.Hour(), got.Minute())
	}
}

// TestDataISOTemFusoEDiaCerto: o Kommo exige Y-m-d\TH:i:sP. Data sem hora vira
// meio-dia local de propósito — meia-noite em fuso negativo vira o dia anterior
// quando o CRM converte, e o agendamento aparece um dia antes.
func TestDataISOTemFusoEDiaCerto(t *testing.T) {
	tz := saoPaulo(t)

	iso, ok := dataISO("2026-03-15", tz)
	if !ok {
		t.Fatal("não formatou data simples")
	}
	if iso != "2026-03-15T12:00:00-03:00" {
		t.Errorf("iso = %q, queria 2026-03-15T12:00:00-03:00", iso)
	}
	// O formato precisa ser reconhecível pelo padrão que o Kommo cobra.
	if _, err := time.Parse("2006-01-02T15:04:05-07:00", iso); err != nil {
		t.Errorf("Kommo recusaria %q: %v", iso, err)
	}

	comHora, ok := dataISO("15/03/2026 14:00", tz)
	if !ok || comHora != "2026-03-15T14:00:00-03:00" {
		t.Errorf("comHora = %q (ok=%v), queria 2026-03-15T14:00:00-03:00", comHora, ok)
	}

	if _, ok := dataISO("semana que vem", tz); ok {
		t.Error("data ilegível não pode virar valor: o campo tem de ser pulado")
	}
}

func TestCasarOpcao(t *testing.T) {
	enums := json.RawMessage(`["Notebook","Desktop","Impressora"]`)
	casos := []struct {
		valor    string
		querOK   bool
		esperado string
	}{
		{"Notebook", true, "Notebook"},             // exato
		{"notebook", true, "Notebook"},             // caixa diferente devolve o rótulo real
		{"  desktop  ", true, "Desktop"},           // espaços
		{"notebook gamer 15pol", true, "Notebook"}, // contido, e único
		{"geladeira", false, ""},                   // não existe: pula
		{"", false, ""},
	}
	for _, c := range casos {
		got, ok := casarOpcao(enums, c.valor)
		if ok != c.querOK {
			t.Errorf("casarOpcao(%q) ok=%v, queria %v (got=%q)", c.valor, ok, c.querOK, got)
			continue
		}
		if ok && got != c.esperado {
			t.Errorf("casarOpcao(%q) = %q, queria %q", c.valor, got, c.esperado)
		}
	}
}

// TestCasarOpcaoNaoChutaQuandoAmbiguo: gravar a opção errada é pior que não
// gravar — quem lê o CRM confia no que está lá.
func TestCasarOpcaoNaoChutaQuandoAmbiguo(t *testing.T) {
	// Ambiguidade de verdade: o texto cita as DUAS opções, e nenhuma é mais
	// específica que a outra. Seleção única não escolhe por conta própria.
	enums := json.RawMessage(`["Notebook","Desktop"]`)
	if got, ok := casarOpcao(enums, "tenho um notebook e um desktop, qual vocês veem?"); ok {
		t.Errorf("casou %q com duas opções igualmente válidas — devia pular", got)
	}
	// Opção curta não casa por acaso dentro de outra palavra.
	curtas := json.RawMessage(`["Sim","Não"]`)
	if got, ok := casarOpcao(curtas, "assim que possível"); ok {
		t.Errorf("casou %q dentro de outra palavra", got)
	}
}

// TestCasarOpcaoResolvePrefixoComum: quando uma opção é o prefixo da outra
// ("Notebook" vs "Notebook Gamer"), o que decide é a palavra que as DISTINGUE.
// Antes as duas casavam e o campo era descartado por "ambiguidade" — perdendo um
// valor que a conversa dava de graça.
func TestCasarOpcaoResolvePrefixoComum(t *testing.T) {
	enums := json.RawMessage(`["Notebook","Notebook Gamer"]`)
	got, ok := casarOpcao(enums, "quero um notebook gamer novo")
	if !ok || got != "Notebook Gamer" {
		t.Errorf("casarOpcao = %q (ok=%v), queria Notebook Gamer", got, ok)
	}
	// Sem a palavra distintiva, volta a ser o genérico.
	if got, ok := casarOpcao(enums, "tenho um notebook comum"); !ok || got != "Notebook" {
		t.Errorf("casarOpcao = %q (ok=%v), queria Notebook", got, ok)
	}
}

func TestOpcoesDeCampoAceitaOsDoisFormatosDoV1(t *testing.T) {
	strs := opcoesDeCampo(json.RawMessage(`["A","B"]`))
	if len(strs) != 2 || strs[0].Value != "A" {
		t.Errorf("array de strings virou %+v", strs)
	}
	objs := opcoesDeCampo(json.RawMessage(`[{"id":1,"value":"A"},{"id":2,"value":"B"}]`))
	if len(objs) != 2 || objs[1].Value != "B" {
		t.Errorf("array de objetos virou %+v", objs)
	}
	if got := opcoesDeCampo(nil); got != nil {
		t.Errorf("enums vazio devia ser nil, veio %+v", got)
	}
}

// TestFormatarValorCampoComTipoEmPortugues é o teste que teria pegado o bug em
// produção: os tipos vêm como rótulo, e o valor precisa sair formatado.
func TestFormatarValorCampoComTipoEmPortugues(t *testing.T) {
	tz := saoPaulo(t)
	enums := json.RawMessage(`["Notebook","Desktop"]`)

	data := dbv1.CustomField{FieldType: "Data"}
	v, ok := formatarValorCampo(data, "15/03/2026", tz)
	if !ok {
		t.Fatal("campo 'Data' não formatou — é o bug de produção")
	}
	if _, éTexto := v.(string); !éTexto {
		t.Errorf("valor de data = %T, o Kommo espera string ISO", v)
	}
	if v != "2026-03-15T12:00:00-03:00" {
		t.Errorf("valor = %v", v)
	}

	sel := dbv1.CustomField{FieldType: "Seleção", Enums: enums}
	if v, ok := formatarValorCampo(sel, "notebook", tz); !ok || v != "Notebook" {
		t.Errorf("campo 'Seleção' = %v (ok=%v), queria Notebook", v, ok)
	}

	txt := dbv1.CustomField{FieldType: "Texto"}
	if v, ok := formatarValorCampo(txt, "Jardim das Margaridas", tz); !ok || v != "Jardim das Margaridas" {
		t.Errorf("campo 'Texto' = %v (ok=%v)", v, ok)
	}
}

func TestFormatarValorCampoPulaOQueNaoDaParaGravar(t *testing.T) {
	tz := saoPaulo(t)
	casos := []dbv1.CustomField{
		{FieldType: "Data"}, // com valor ilegível
		{FieldType: "Seleção", Enums: json.RawMessage(`["Notebook"]`)}, // opção inexistente
	}
	valores := []string{"quando der", "geladeira"}
	for i, campo := range casos {
		if v, ok := formatarValorCampo(campo, valores[i], tz); ok {
			t.Errorf("campo %q aceitou %q → %v; devia pular para não tomar 400",
				campo.FieldType, valores[i], v)
		}
	}
}
