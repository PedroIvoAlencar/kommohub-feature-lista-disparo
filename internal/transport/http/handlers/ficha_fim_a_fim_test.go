package handlers

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
	"github.com/agenciabs7/kommohub/internal/domain/account"
)

// TOPO DA PIRÂMIDE — ficha do lead.
//
// Poucos testes, o caminho inteiro: o texto que o MODELO devolveu entra de um
// lado e o que o Kommo RECEBE sai do outro. Sem banco: o que o banco daria
// (campos, card alvo, etapas liberadas) entra como parâmetro.

// kommoFichaFake registra tudo que a ficha manda para o CRM.
type kommoFichaFake struct {
	account.KommoClient
	preenchidos map[int64]any
	atuais      map[int64][]string // o que o card JÁ tem
	notas       []string
	moveuPara   int64
	falharCampo int64 // se != 0, esse campo devolve erro
}

func (f *kommoFichaFake) CamposDoLead(context.Context, int64) (map[int64][]string, error) {
	return f.atuais, nil
}

func (f *kommoFichaFake) CriarNota(_ context.Context, _ int64, texto string) error {
	f.notas = append(f.notas, texto)
	return nil
}

func (f *kommoFichaFake) PreencherCampo(_ context.Context, _ int64, campoExternoID int64, valor any) error {
	if campoExternoID == f.falharCampo {
		return io.ErrUnexpectedEOF
	}
	if f.preenchidos == nil {
		f.preenchidos = map[int64]any{}
	}
	f.preenchidos[campoExternoID] = valor
	return nil
}

func (f *kommoFichaFake) MoverCard(_ context.Context, _, etapaExternaID int64) error {
	f.moveuPara = etapaExternaID
	return nil
}

// aplicarFichaNoTeste refaz o miolo de reavaliarFicha: interpreta a resposta do
// modelo, decide o plano e escreve. É o mesmo código de produção
// (jsonDaResposta, planoDePreenchimento) — só a leitura do banco é que entra
// pronta.
func aplicarFichaNoTeste(t *testing.T, s *Servidor, kc account.KommoClient, alvo int64,
	campos []dbv1.CustomField, respostaDoModelo string,
) (preenchidos, pulados int, etapaProposta string) {
	t.Helper()
	var ex extracaoFicha
	if err := json.Unmarshal([]byte(jsonDaResposta(respostaDoModelo)), &ex); err != nil {
		t.Fatalf("resposta do modelo ilegível: %v\n%s", err, respostaDoModelo)
	}
	plano, pulados := planoDePreenchimento(campos, ex.Campos, contextoFicha{
		Local:       saoPaulo(t),
		Transcricao: transcricaoDeTeste,
		Inicio:      time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
	})
	for _, p := range plano {
		if err := kc.PreencherCampo(context.Background(), alvo, p.ExternoID, p.Valor); err != nil {
			continue
		}
		preenchidos++
	}
	return preenchidos, pulados, ex.Etapa
}

func servidorDeTeste() *Servidor {
	return NovoServidor(Deps{Log: slog.New(slog.NewTextHandler(io.Discard, nil))})
}

// TestFichaDoModeloAoKommo: conversa real → JSON do modelo (com as cercas de
// markdown que ele insiste em pôr) → valores formatados no CRM.
func TestFichaDoModeloAoKommo(t *testing.T) {
	campos, ids := fichaDeTeste()
	s := servidorDeTeste()
	kc := &kommoFichaFake{}

	// Como o modelo responde de verdade: cercado de ```json e com data em BR.
	resposta := "```json\n{\"campos\":{" +
		"\"" + ids["data"].String() + "\":{\"valor\":\"15/03/2026 14:00\",\"trecho\":\"Pode ser dia 15/03/2026 as 14:00\"}," +
		"\"" + ids["sel"].String() + "\":{\"valor\":\"manutenção de notebook\",\"trecho\":\"preciso de manutencao no notebook\"}," +
		"\"" + ids["txt"].String() + "\":{\"valor\":\"Jardim das Margaridas\",\"trecho\":\"Moro no Jardim das Margaridas\"}" +
		"}}\n```"

	preenchidos, pulados, _ := aplicarFichaNoTeste(t, s, kc, 555, campos, resposta)

	if preenchidos != 3 || pulados != 0 {
		t.Fatalf("preenchidos=%d pulados=%d, queria 3 e 0", preenchidos, pulados)
	}
	// Data no formato que o Kommo exige (era daqui que vinha o 400).
	if kc.preenchidos[101] != "2026-03-15T14:00:00-03:00" {
		t.Errorf("data enviada = %v", kc.preenchidos[101])
	}
	// Seleção casada com o rótulo EXATO da opção, não o texto do modelo.
	if kc.preenchidos[102] != "Manutenção Notebook" {
		t.Errorf("opção enviada = %v", kc.preenchidos[102])
	}
	if kc.preenchidos[103] != "Jardim das Margaridas" {
		t.Errorf("texto enviado = %v", kc.preenchidos[103])
	}
}

// TestFichaNaoDerrubaTudoQuandoUmCampoFalha: um 400 num campo não pode custar os
// outros — o lote segue e o resultado conta certo.
func TestFichaNaoDerrubaTudoQuandoUmCampoFalha(t *testing.T) {
	campos, ids := fichaDeTeste()
	s := servidorDeTeste()
	kc := &kommoFichaFake{falharCampo: 102}

	resposta := `{"campos":{"` + ids["sel"].String() +
		`":{"valor":"Troca de Tela","trecho":"quero consertar tudo isso"},"` +
		ids["txt"].String() + `":{"valor":"Pituba","trecho":"Aqui na Pituba mesmo"}}}`

	preenchidos, _, _ := aplicarFichaNoTeste(t, s, kc, 555, campos, resposta)
	if preenchidos != 1 {
		t.Errorf("preenchidos = %d, queria 1 (o outro falhou)", preenchidos)
	}
	if kc.preenchidos[103] != "Pituba" {
		t.Error("o campo bom precisava ter sido gravado mesmo com o vizinho falhando")
	}
}

// TestFichaMoveSoParaEtapaLiberada fecha o caminho da etapa: o modelo propõe, e
// só o que o operador liberou move.
func TestFichaMoveSoParaEtapaLiberada(t *testing.T) {
	s := servidorDeTeste()
	ext := int64(64230323)
	liberada := etapaLiberada{ID: uuid.New(), Nome: "agendamento", ExternalID: &ext}
	conv := dbv1.Conversation{Stage: "Leads de entrada"}

	// Etapa liberada: move para o external_id certo.
	kc := &kommoFichaFake{}
	got := s.aplicarEtapaExtraida(context.Background(), conv, kc, 555,
		[]etapaLiberada{liberada}, liberada.ID.String(), nil)
	if got != `card movido para "agendamento"` {
		t.Fatalf("resultado = %q", got)
	}
	if kc.moveuPara != ext {
		t.Errorf("moveu para %d, queria %d", kc.moveuPara, ext)
	}

	// Etapa que o modelo inventou: não move.
	kc2 := &kommoFichaFake{}
	got = s.aplicarEtapaExtraida(context.Background(), conv, kc2, 555,
		[]etapaLiberada{liberada}, uuid.New().String(), nil)
	if kc2.moveuPara != 0 {
		t.Errorf("moveu para etapa não liberada (%d)", kc2.moveuPara)
	}
	if got != "etapa proposta não está liberada para a IA" {
		t.Errorf("resultado = %q", got)
	}

	// Card já está na etapa: não repete o movimento (era o loop de produção).
	kc3 := &kommoFichaFake{}
	jaLa := dbv1.Conversation{Stage: "agendamento"}
	if got := s.aplicarEtapaExtraida(context.Background(), jaLa, kc3, 555,
		[]etapaLiberada{liberada}, liberada.ID.String(), nil); got != "etapa mantida" {
		t.Errorf("resultado = %q, queria 'etapa mantida'", got)
	}
	if kc3.moveuPara != 0 {
		t.Error("moveu um card que já estava na etapa — é o que martelava o CRM")
	}
}

// --- a ficha vale para atendimento humano também (11/08) ---

// TestFichaNaoSobrescreveOQueJaEstaPreenchido é a resposta para "e se o humano
// preencher à mão?". Não há como perguntar ao Kommo quem escreveu, então a regra
// é por ESTADO: campo com valor é decisão de alguém, e a IA não desfaz decisão
// de ninguém — ela preenche o que está vazio.
func TestFichaNaoSobrescreveOQueJaEstaPreenchido(t *testing.T) {
	s := servidorDeTeste()
	plano := []campoPreenchido{
		{ExternoID: 101, Nome: "Data do Agendamento", Valor: "2026-03-15T12:00:00-03:00"},
		{ExternoID: 103, Nome: "Região/Bairro", Valor: "Pituba"},
	}

	// O card já tem a data (alguém preencheu); o bairro está vazio.
	kc := &kommoFichaFake{atuais: map[int64][]string{
		101: {"1773585000 (= 15/03/2026 15:00 UTC)"},
		103: {""},
	}}

	filtrado, preservados := s.planoRespeitandoOPreenchido(context.Background(), kc, 555, dbv1.Conversation{}, plano)
	if preservados != 1 {
		t.Errorf("preservados = %d, queria 1", preservados)
	}
	if len(filtrado) != 1 || filtrado[0].ExternoID != 103 {
		t.Fatalf("só o campo vazio devia ser escrito, veio %+v", filtrado)
	}
}

// TestFichaSegueQuandoNaoConsegueLerOCard: perder o preenchimento por uma falha
// de leitura seria pior que o risco de sobrescrever.
func TestFichaSegueQuandoNaoConsegueLerOCard(t *testing.T) {
	s := servidorDeTeste()
	plano := []campoPreenchido{{ExternoID: 103, Nome: "Região/Bairro", Valor: "Pituba"}}

	filtrado, preservados := s.planoRespeitandoOPreenchido(context.Background(), nil, 555, dbv1.Conversation{}, plano)
	if len(filtrado) != 1 || preservados != 0 {
		t.Errorf("sem CRM o plano segue inteiro: %+v (preservados=%d)", filtrado, preservados)
	}
}

// TestNotaDoResumoELegivel: a nota é lida por gente dentro do Kommo, que mostra
// texto puro — sem markdown, e na ordem de quem vai atender.
func TestNotaDoResumoELegivel(t *testing.T) {
	nota := notaDoResumo(resumoIA{
		Intent:     "Trocar a tela do notebook",
		Objections: []string{"Achou caro", ""},
		NextSteps:  []string{"Enviar orçamento", "Confirmar horário"},
		AuditNotes: []string{"Prometeu prazo sem confirmar"},
	})
	for _, trecho := range []string{
		"Resumo do atendimento (IA)", "Intenção: Trocar a tela do notebook",
		"Objeções:", "- Achou caro",
		"Próximos passos:", "- Enviar orçamento", "- Confirmar horário",
		"Pontos de atenção da auditoria:", "- Prometeu prazo sem confirmar",
	} {
		if !strings.Contains(nota, trecho) {
			t.Errorf("nota não tem %q:\n%s", trecho, nota)
		}
	}
	if strings.Contains(nota, "**") || strings.Contains(nota, "#") {
		t.Errorf("markdown na nota (o Kommo mostra texto puro):\n%s", nota)
	}
	// Item vazio do modelo não vira linha solta.
	if strings.Contains(nota, "- \n") {
		t.Errorf("item vazio virou linha:\n%s", nota)
	}
}

// TestNotaDoResumoMagro: resumo pobre não produz nota com títulos vazios.
func TestNotaDoResumoMagro(t *testing.T) {
	nota := notaDoResumo(resumoIA{Intent: "dúvida"})
	if strings.Contains(nota, "Objeções") || strings.Contains(nota, "Próximos passos") {
		t.Errorf("seção sem conteúdo entrou na nota:\n%s", nota)
	}
	if !strings.Contains(nota, "dúvida") {
		t.Errorf("perdeu a intenção:\n%s", nota)
	}
}

// --- correções da revisão pré-deploy (11/08) ---

// TestTemValorIgnoraArtefatoDeExibicao: a lista vem formatada para LEITURA, e
// um campo nulo no Kommo chegava como "<nil>". Lido como valor, congelaria o
// campo para sempre — a IA nunca mais o preencheria.
func TestTemValorIgnoraArtefatoDeExibicao(t *testing.T) {
	vazios := [][]string{
		nil, {}, {""}, {"   "}, {"<nil>"}, {"null"}, {"false"}, {"0"},
	}
	for _, v := range vazios {
		if temValor(v) {
			t.Errorf("temValor(%q) = true; isso é campo VAZIO", v)
		}
	}
	cheios := [][]string{
		{"Pituba"}, {"Notebook", "Placa de Vídeo"}, {"", "Google"},
		{"1773585000 (= 15/03/2026 15:00 UTC)"},
	}
	for _, v := range cheios {
		if !temValor(v) {
			t.Errorf("temValor(%q) = false; isso é campo PREENCHIDO", v)
		}
	}
}

// kommoFalhaLeitura recusa a leitura da ficha, como um 429 ou 403 fariam.
type kommoFalhaLeitura struct {
	account.KommoClient
	escreveu int
}

func (f *kommoFalhaLeitura) CamposDoLead(context.Context, int64) (map[int64][]string, error) {
	return nil, io.ErrUnexpectedEOF
}
func (f *kommoFalhaLeitura) PreencherCampo(context.Context, int64, int64, any) error {
	f.escreveu++
	return nil
}

// TestFichaFalhaFechadaQuandoNaoLeOCard: sem saber o que já está no card, não se
// escreve. Um 429 não pode virar licença para sobrescrever a ficha inteira — o
// dado do cliente não tem backup, e o próximo ciclo tenta de novo.
func TestFichaFalhaFechadaQuandoNaoLeOCard(t *testing.T) {
	s := servidorDeTeste()
	kc := &kommoFalhaLeitura{}
	plano := []campoPreenchido{
		{ExternoID: 101, Nome: "Data", Valor: "x"},
		{ExternoID: 103, Nome: "Bairro", Valor: "Pituba"},
	}

	filtrado, preservados := s.planoRespeitandoOPreenchido(context.Background(), kc, 555, dbv1.Conversation{}, plano)
	if len(filtrado) != 0 {
		t.Errorf("escreveria %d campo(s) sem conseguir ler o card", len(filtrado))
	}
	if preservados != 2 {
		t.Errorf("preservados = %d, queria 2 (tudo mantido)", preservados)
	}
	if kc.escreveu != 0 {
		t.Errorf("houve %d escrita(s) no CRM", kc.escreveu)
	}
}

// TestNotaNaoSaiSemSubstancia: resumo em que o modelo não extraiu nada viraria
// uma nota só com o cabeçalho no card do cliente.
func TestNotaNaoSaiSemSubstancia(t *testing.T) {
	if temSubstancia(resumoIA{}) {
		t.Error("resumo vazio não tem o que anotar")
	}
	if temSubstancia(resumoIA{Objections: []string{"", "  "}}) {
		t.Error("lista só com itens vazios não é substância")
	}
	if !temSubstancia(resumoIA{Intent: "trocar a tela"}) {
		t.Error("intenção é substância suficiente")
	}
	if !temSubstancia(resumoIA{NextSteps: []string{"enviar orçamento"}}) {
		t.Error("próximo passo é substância suficiente")
	}
}
