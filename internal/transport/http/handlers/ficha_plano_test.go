package handlers

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
)

// MEIO DA PIRÂMIDE — ficha do lead.
//
// Aqui a regra inteira roda junta (vários campos, vários tipos, o que o modelo
// devolveu), mas ainda sem rede: planoDePreenchimento decide, e o teste confere
// o que SERIA escrito no CRM. É a camada que responde "por que esse campo não
// preencheu?" sem precisar de banco nem de Kommo.

// transcricaoDeTeste é a "conversa" contra a qual as provas são conferidas. Os
// trechos citados nos testes existem aqui — é o que os torna válidos.
const transcricaoDeTeste = `Boa tarde, preciso de manutencao no notebook.
Pode ser dia 15/03/2026 as 14:00?
Moro no Jardim das Margaridas, eu moro no Centro tambem tenho ponto na Pituba.
Aqui na Pituba mesmo. Vou levar semana que vem. Quero consertar tudo isso.
Esse e algum valor citado.`

// ctxDeTeste é o contexto padrão: fuso de São Paulo, a transcrição acima e uma
// conversa iniciada em 2026 — datas anteriores a isso são implausíveis.
func ctxDeTeste(t *testing.T) contextoFicha {
	t.Helper()
	return contextoFicha{
		Local:       saoPaulo(t),
		Transcricao: transcricaoDeTeste,
		Inicio:      time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
	}
}

// fichaDeTeste monta um conjunto de campos parecido com o de produção: uma data,
// uma seleção, um texto — e um campo ainda não sincronizado.
func fichaDeTeste() (campos []dbv1.CustomField, ids map[string]uuid.UUID) {
	ext := func(i int64) *int64 { return &i }
	dataID, selID, txtID, semExtID := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	campos = []dbv1.CustomField{
		{ID: dataID, ExternalID: ext(101), Name: "Data do Agendamento", FieldType: "Data"},
		{ID: selID, ExternalID: ext(102), Name: "Serviço de Interesse", FieldType: "Seleção",
			Enums: json.RawMessage(`["Manutenção Notebook","Troca de Tela"]`)},
		{ID: txtID, ExternalID: ext(103), Name: "Região/Bairro", FieldType: "Texto"},
		{ID: semExtID, ExternalID: nil, Name: "Campo Novo", FieldType: "Texto"},
	}
	ids = map[string]uuid.UUID{"data": dataID, "sel": selID, "txt": txtID, "semExt": semExtID}
	return campos, ids
}

func TestPlanoDePreenchimentoFormataCadaTipo(t *testing.T) {
	campos, ids := fichaDeTeste()

	plano, pulados := planoDePreenchimento(campos, map[string]valorExtraido{
		ids["data"].String(): {Valor: "15/03/2026 14:00", Trecho: "pode ser dia 15/03/2026 as 14:00"},
		ids["sel"].String():  {Valor: "manutenção notebook", Trecho: "preciso de manutencao no notebook"},
		ids["txt"].String():  {Valor: "Jardim das Margaridas", Trecho: "moro no Jardim das Margaridas"},
	}, ctxDeTeste(t))

	if pulados != 0 {
		t.Errorf("pulados = %d, queria 0", pulados)
	}
	if len(plano) != 3 {
		t.Fatalf("plano com %d itens: %+v", len(plano), plano)
	}
	porExterno := map[int64]any{}
	for _, p := range plano {
		porExterno[p.ExternoID] = p.Valor
	}
	if porExterno[101] != "2026-03-15T14:00:00-03:00" {
		t.Errorf("data = %v", porExterno[101])
	}
	if porExterno[102] != "Manutenção Notebook" {
		t.Errorf("seleção = %v (devia ser o rótulo exato da opção)", porExterno[102])
	}
	if porExterno[103] != "Jardim das Margaridas" {
		t.Errorf("texto = %v", porExterno[103])
	}
}

// TestPlanoNaoApagaOQueOModeloNaoAchou: silêncio do modelo não é ordem de
// limpar. O time preenche campo à mão, e uma extração que não achou o valor não
// pode zerar o que já estava no card.
func TestPlanoNaoApagaOQueOModeloNaoAchou(t *testing.T) {
	campos, ids := fichaDeTeste()

	plano, _ := planoDePreenchimento(campos, map[string]valorExtraido{
		ids["txt"].String():  {Valor: "Centro", Trecho: "eu moro no Centro"},
		ids["data"].String(): {Valor: "   "}, // veio em branco
		// a seleção nem apareceu na resposta
	}, ctxDeTeste(t))

	if len(plano) != 1 || plano[0].ExternoID != 103 {
		t.Fatalf("só o texto devia entrar, veio %+v", plano)
	}
}

func TestPlanoPulaOQueOKommoRecusaria(t *testing.T) {
	campos, ids := fichaDeTeste()

	plano, pulados := planoDePreenchimento(campos, map[string]valorExtraido{
		ids["data"].String(): {Valor: "semana que vem", Trecho: "vou levar semana que vem"},  // não é data
		ids["sel"].String():  {Valor: "consertar tudo", Trecho: "quero consertar tudo isso"}, // não é opção
		ids["txt"].String():  {Valor: "Pituba", Trecho: "aqui na Pituba mesmo"},
	}, ctxDeTeste(t))

	if pulados != 2 {
		t.Errorf("pulados = %d, queria 2 (data ilegível e opção inexistente)", pulados)
	}
	if len(plano) != 1 || plano[0].ExternoID != 103 {
		t.Fatalf("só o texto era gravável, veio %+v", plano)
	}
}

// TestPlanoIncluiCampoLocal: campo sem external_id é do CRM NATIVO — entra no
// plano com ExternoID zero e o destino da escrita vira a ficha local
// (custom_field_values), nunca um PATCH com id nulo no Kommo.
func TestPlanoIncluiCampoLocal(t *testing.T) {
	campos, ids := fichaDeTeste()

	plano, pulados := planoDePreenchimento(campos, map[string]valorExtraido{
		ids["semExt"].String(): {Valor: "algum valor", Trecho: "esse e algum valor citado"},
	}, ctxDeTeste(t))

	if pulados != 0 || len(plano) != 1 {
		t.Fatalf("campo local devia entrar no plano, veio plano=%+v pulados=%d", plano, pulados)
	}
	if plano[0].ExternoID != 0 || plano[0].Campo.ID != ids["semExt"] || plano[0].Bruto == "" {
		t.Errorf("plano do campo local mal montado: %+v", plano[0])
	}
}

// TestPromptDeExtracaoEnsinaOModelo: o prompt é a única chance de o modelo
// devolver algo gravável. Precisa levar id, nome, tipo, opções e a instrução do
// operador — foi a ausência disso que fez a IA nunca chamar preencher_campo.
func TestPromptDeExtracaoEnsinaOModelo(t *testing.T) {
	campos, ids := fichaDeTeste()
	campos[1].AiFillInstruction = "o que o lead quer consertar"

	p := promptDeExtracao(campos, nil, false, "")

	for _, trecho := range []string{
		ids["data"].String(), "Data do Agendamento", "data AAAA-MM-DD",
		ids["sel"].String(), "Serviço de Interesse", "opção",
		"Manutenção Notebook", "Troca de Tela", // as opções literais
		"o que o lead quer consertar", // a instrução do operador
		"nunca invente",               // a trava contra alucinação
	} {
		if !strings.Contains(p, trecho) {
			t.Errorf("prompt não menciona %q", trecho)
		}
	}
	// Sem etapa liberada, o prompt não pode sequer falar em mover.
	if strings.Contains(p, "etapa_id") {
		t.Error("prompt sem etapas ofereceu etapa_id ao modelo")
	}
}

func TestPromptDeExtracaoSoOfereceEtapaLiberada(t *testing.T) {
	campos, _ := fichaDeTeste()
	liberada := etapaLiberada{ID: uuid.New(), Nome: "agendamento", Nota: "quando confirmar dia e hora"}

	comEtapa := promptDeExtracao(campos, []etapaLiberada{liberada}, true, "")
	if !strings.Contains(comEtapa, liberada.ID.String()) ||
		!strings.Contains(comEtapa, "quando confirmar dia e hora") {
		t.Error("etapa liberada e seu critério precisam ir ao prompt")
	}

	// comEtapa=true mas NENHUMA liberada: tem de proibir explicitamente.
	semNenhuma := promptDeExtracao(campos, nil, true, "")
	if !strings.Contains(semNenhuma, "NÃO proponha etapa_id") {
		t.Errorf("sem etapa liberada o prompt devia proibir o movimento:\n%s", semNenhuma)
	}
}

// --- as três travas contra revisão imprecisa (11/08) ---

// TestPlanoExigeProvaDoModelo: valor sem citação que exista na conversa é
// invenção. Foi assim que "Google" virou origem numa conversa que nunca cita
// Google, e uma data de 2023 apareceu num atendimento de 2026.
func TestPlanoExigeProvaDoModelo(t *testing.T) {
	campos, ids := fichaDeTeste()

	plano, pulados := planoDePreenchimento(campos, map[string]valorExtraido{
		// citação inventada: não está na transcrição
		ids["txt"].String(): {Valor: "Google", Trecho: "encontrei voces pelo google"},
	}, ctxDeTeste(t))

	if len(plano) != 0 {
		t.Errorf("gravou valor sem prova: %+v", plano)
	}
	if pulados != 1 {
		t.Errorf("pulados = %d, queria 1", pulados)
	}
}

func TestPlanoAceitaProvaComPontuacaoDiferente(t *testing.T) {
	campos, ids := fichaDeTeste()

	// O modelo copia sem pontuação/acento; isso não pode invalidar a prova.
	plano, _ := planoDePreenchimento(campos, map[string]valorExtraido{
		ids["txt"].String(): {Valor: "Centro", Trecho: "EU MORO NO CENTRO"},
	}, ctxDeTeste(t))

	if len(plano) != 1 {
		t.Fatalf("prova válida foi rejeitada: %+v", plano)
	}
}

// TestPlanoBarraCitacaoCurtaDemais: "sim" casa em qualquer conversa e não prova
// nada.
func TestPlanoBarraCitacaoCurtaDemais(t *testing.T) {
	campos, ids := fichaDeTeste()
	plano, _ := planoDePreenchimento(campos, map[string]valorExtraido{
		ids["txt"].String(): {Valor: "Centro", Trecho: "sim"},
	}, ctxDeTeste(t))
	if len(plano) != 0 {
		t.Errorf("citação curta passou como prova: %+v", plano)
	}
}

// TestPlanoBarraDataAnteriorAConversa: ninguém agenda para antes de falar com a
// loja. É a trava determinística contra a data alucinada.
func TestPlanoBarraDataAnteriorAConversa(t *testing.T) {
	campos, ids := fichaDeTeste()
	ctx := ctxDeTeste(t)
	ctx.Transcricao += "\nfica para 02/10/2023 entao"

	plano, pulados := planoDePreenchimento(campos, map[string]valorExtraido{
		ids["data"].String(): {Valor: "2023-10-02", Trecho: "fica para 02/10/2023 entao"},
	}, ctx)

	if len(plano) != 0 {
		t.Errorf("gravou data anterior ao início da conversa: %+v", plano)
	}
	if pulados != 1 {
		t.Errorf("pulados = %d, queria 1", pulados)
	}
}

func TestDataPlausivel(t *testing.T) {
	inicio := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	casos := []struct {
		data time.Time
		quer bool
		por  string
	}{
		{time.Date(2026, 3, 15, 0, 0, 0, 0, time.UTC), true, "depois do início"},
		{time.Date(2026, 2, 28, 12, 0, 0, 0, time.UTC), true, "véspera entra pela folga de fuso"},
		{time.Date(2023, 10, 2, 0, 0, 0, 0, time.UTC), false, "anos antes: invenção"},
		{time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC), false, "longe demais: ano digitado errado"},
	}
	for _, c := range casos {
		if got := dataPlausivel(c.data, inicio); got != c.quer {
			t.Errorf("dataPlausivel(%s) = %v, queria %v (%s)", c.data.Format("2006-01-02"), got, c.quer, c.por)
		}
	}
	// Sem referência de início, não há o que julgar.
	if !dataPlausivel(time.Date(1999, 1, 1, 0, 0, 0, 0, time.UTC), time.Time{}) {
		t.Error("sem início da conversa a data não pode ser barrada")
	}
}

// TestMultisselecaoGravaTodasAsOpcoes: campo de múltipla escolha aceita várias, e
// o normal é o lead querer mais de uma. Tratá-lo como seleção única gravava no
// máximo um valor e, na ambiguidade, nenhum.
func TestMultisselecaoGravaTodasAsOpcoes(t *testing.T) {
	multi := dbv1.CustomField{
		FieldType: "Multisseleção",
		Enums:     json.RawMessage(`["Notebook","Placa de Vídeo","Impressora"]`),
	}
	v, ok := formatarValorCampo(multi, "quero ver notebook e placa de vídeo", nil)
	if !ok {
		t.Fatal("não casou nenhuma opção")
	}
	lista, éLista := v.([]string)
	if !éLista {
		t.Fatalf("valor = %T, multisseleção precisa virar lista", v)
	}
	if len(lista) != 2 || lista[0] != "Notebook" || lista[1] != "Placa de Vídeo" {
		t.Errorf("opções = %v, queria [Notebook, Placa de Vídeo]", lista)
	}

	// Caso real da Minas: catálogo em que TODA opção começa com "Manutenção".
	// O prefixo comum não distingue nada — "manutenção iMac" arrastava junto
	// "Manutenção de TV" só porque as duas têm a palavra "Manutenção".
	comPrefixo := dbv1.CustomField{
		FieldType: "Multisseleção",
		Enums:     json.RawMessage(`["Manutenção Notebook","Manutenção iMac","Manutenção de TV","Manutenção Diversas"]`),
	}
	v2, ok := formatarValorCampo(comPrefixo, "Manutenção iMac", nil)
	if !ok {
		t.Fatal("não casou a opção certa")
	}
	so, _ := v2.([]string)
	if len(so) != 1 || so[0] != "Manutenção iMac" {
		t.Errorf("opções = %v, queria só [Manutenção iMac]", so)
	}

	// Seleção ÚNICA continua conservadora quando a ambiguidade é real (o texto
	// cita duas opções distintas, nenhuma mais específica).
	unica := dbv1.CustomField{
		FieldType: "Seleção",
		Enums:     json.RawMessage(`["Notebook","Desktop"]`),
	}
	if got, ok := formatarValorCampo(unica, "tenho um notebook e um desktop", nil); ok {
		t.Errorf("seleção única gravou %v com duas opções possíveis", got)
	}
}

// TestLinhaDeHojeOrientaDataRelativa: o modelo não tem relógio. Sem dizer o dia,
// "amanhã às 16h" virava data inventada — foi assim que um agendamento de 2026
// foi gravado como 20/06/2024 16:00: hora certa, data do nada.
func TestLinhaDeHojeOrientaDataRelativa(t *testing.T) {
	tz := saoPaulo(t)
	quarta := time.Date(2026, 8, 12, 9, 30, 0, 0, time.UTC) // 06:30 em SP
	linha := linhaDeHoje(quarta, tz)

	if !strings.Contains(linha, "12/08/2026") {
		t.Errorf("não informou a data local: %s", linha)
	}
	if !strings.Contains(linha, "quarta-feira") {
		t.Errorf("não informou o dia da semana: %s", linha)
	}
	for _, termo := range []string{"amanhã", "ano corrente"} {
		if !strings.Contains(linha, termo) {
			t.Errorf("não instrui sobre %q: %s", termo, linha)
		}
	}

	// A data vai no prompt de extração quando informada.
	campos, _ := fichaDeTeste()
	if p := promptDeExtracao(campos, nil, false, linha); !strings.Contains(p, "12/08/2026") {
		t.Error("o prompt de extração precisa levar o dia de hoje")
	}
}
