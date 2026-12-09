package handlers

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/agenciabs7/kommohub/api/gen"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
)

// Os valores que o banco realmente tem. Se uma migration acrescentar um, este
// teste reprova até alguém decidir como o painel mostra o caso novo — que é
// melhor que a API emitir silenciosamente algo que o cliente não sabe ler.
//
// As duas listas vêm de schemas DIFERENTES, e confundi-los é o que deixava este
// arquivo vermelho:
//
//   - kommo_status é declarado nas migrations (o schema alvo). Produção não tem
//     coluna nenhuma com esse nome; o valor é derivado em código.
//   - whatsapp_status existe como ENUM nas migrations, mas o código roda contra
//     o schema de PRODUÇÃO, onde o único status é whatsapp_instances.status, com
//     CHECK (connected|disconnected|waiting). "waiting_qr" e "error" nunca foram
//     valores possíveis na coluna que statusWhatsApp traduz.
//
// Conferir a tradução de produção contra o enum do schema alvo pedia ao mapa que
// traduzisse valores que a coluna rejeita — e o teste irmão, que proíbe tradução
// morta, reprovaria a "correção".
var (
	enumKommoNoBanco    = []string{"not_configured", "connected", "expired", "error"}
	enumWhatsAppNoBanco = []string{"disconnected", "waiting", "connected"}
)

func TestTodoStatusKommoDoBancoTemTraducao(t *testing.T) {
	for _, v := range enumKommoNoBanco {
		if _, ok := statusKommo[v]; !ok {
			t.Errorf("o banco tem kommo_status=%q e o mapa não traduz — a API responderia 'not_configured' por engano", v)
		}
	}
	if len(statusKommo) != len(enumKommoNoBanco) {
		t.Errorf("o mapa tem %d entradas para %d valores do banco — sobra tradução morta",
			len(statusKommo), len(enumKommoNoBanco))
	}
}

func TestTodoStatusWhatsAppDoBancoTemTraducao(t *testing.T) {
	for _, v := range enumWhatsAppNoBanco {
		if _, ok := statusWhatsApp[v]; !ok {
			t.Errorf("o banco tem whatsapp_status=%q e o mapa não traduz", v)
		}
	}
}

// A tradução precisa cobrir todos os valores do CONTRATO também: um valor que
// o contrato declara e nada produz é uma tela que nunca aparece.
func TestTraducaoAlcancaTodoOContrato(t *testing.T) {
	alcancados := map[gen.KommoStatus]bool{}
	for _, v := range statusKommo {
		alcancados[v] = true
	}

	for _, esperado := range []gen.KommoStatus{
		gen.KommoStatusNotConfigured,
		gen.KommoStatusOk,
		gen.KommoStatusInvalid,
		gen.KommoStatusUnreachable,
	} {
		if !alcancados[esperado] {
			t.Errorf("nenhum valor do banco produz kommo_status=%q — o painel tem um estado inalcançável", esperado)
		}
	}
}

func TestDesconhecidoNaoViraValorInvalido(t *testing.T) {
	if got := StatusKommoDoContrato("um_valor_que_nao_existe"); got != gen.KommoStatusNotConfigured {
		t.Errorf("StatusKommoDoContrato de valor desconhecido = %q", got)
	}
	if got := StatusWhatsAppDoContrato(""); got != gen.Disconnected {
		t.Errorf("StatusWhatsAppDoContrato de vazio = %q", got)
	}
}

// Guarda contra o mapa envelhecer em silêncio: lê os valores direto do arquivo
// de schema. Se alguém acrescentar um label e esquecer do mapa, aqui reprova —
// sem precisar de banco no ar.
//
// Cada enum é conferido contra o schema que REALMENTE o produz (ver o comentário
// das listas no topo). Apontar os dois para as migrations foi o que deixou este
// arquivo vermelho por dias, pedindo tradução para um valor que a coluna rejeita.
//
// Lê o arquivo em vez de chamar grep: os dois t.Skip que o grep exigia ("não
// consegui ler", "formato inesperado") eram pulo silencioso — um guarda que se
// desliga sozinho quando falha não é guarda.
func TestEnumsDoTesteBatemComOSchema(t *testing.T) {
	// kommo_status só existe no schema ALVO; produção deriva o valor em código.
	conferirEnumDaMigration(t, "kommo_status", enumKommoNoBanco)
	// whatsapp_status: o mapa traduz a coluna de PRODUÇÃO, não o enum alvo.
	conferirCheckDeProducao(t, "whatsapp_instances_status_check", enumWhatsAppNoBanco)
}

func conferirEnumDaMigration(t *testing.T, tipo string, esperados []string) {
	t.Helper()
	bruto, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "migrations", "00001_extensions_and_enums.sql"))
	if err != nil {
		t.Fatalf("lendo as migrations: %v", err)
	}
	bloco := trechoApos(string(bruto), "CREATE TYPE "+tipo+" AS ENUM (")
	if bloco == "" {
		t.Fatalf("não achei CREATE TYPE %s nas migrations", tipo)
	}
	conferirLabels(t, tipo, bloco, esperados)
}

func conferirCheckDeProducao(t *testing.T, nomeDaCheck string, esperados []string) {
	t.Helper()
	bruto, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "schema", "producao", "001_schema_v1.sql"))
	if err != nil {
		t.Fatalf("lendo o schema de produção: %v", err)
	}
	bloco := trechoApos(string(bruto), "CONSTRAINT "+nomeDaCheck+" CHECK (")
	if bloco == "" {
		t.Fatalf("não achei a CHECK %s no schema de produção", nomeDaCheck)
	}
	conferirLabels(t, nomeDaCheck, bloco, esperados)
}

// trechoApos devolve o que vem depois do marcador até o fecha-parênteses da
// linha — o suficiente para ler os labels entre aspas simples.
func trechoApos(texto, marcador string) string {
	i := strings.Index(texto, marcador)
	if i < 0 {
		return ""
	}
	resto := texto[i+len(marcador):]
	if fim := strings.Index(resto, ";"); fim >= 0 {
		return resto[:fim]
	}
	return resto
}

func conferirLabels(t *testing.T, o, bloco string, esperados []string) {
	t.Helper()
	for _, v := range esperados {
		if !strings.Contains(bloco, "'"+v+"'") {
			t.Errorf("%s: o schema não tem mais o valor %q — atualize o mapa de tradução", o, v)
		}
	}
	if n := strings.Count(bloco, "'") / 2; n != len(esperados) {
		t.Errorf("%s: o schema declara %d valores e o teste conhece %d — há valor novo sem tradução",
			o, n, len(esperados))
	}
}

// A tabela conversations do v1 guarda o status em português ("ia"), mas o
// contrato e o cliente TypeScript esperam inglês ("ai"). Sem tradução, a tela
// quebra ao procurar o estilo do badge — foi o que aconteceu contra produção.
func TestStatusConversaTraduzIaParaAi(t *testing.T) {
	if got := StatusConversaDoContrato("ia"); got != gen.ConversationStatusAi {
		t.Fatalf("status 'ia' virou %q, esperava 'ai'", got)
	}
	// Os demais passam sem tradução.
	for banco, esperado := range map[string]gen.ConversationStatus{
		"handoff": gen.ConversationStatusHandoff,
		"human":   gen.ConversationStatusHuman,
		"paused":  gen.ConversationStatusPaused,
		"closed":  gen.ConversationStatusClosed,
	} {
		if got := StatusConversaDoContrato(banco); got != esperado {
			t.Errorf("status %q virou %q, esperava %q", banco, got, esperado)
		}
	}
	// Valor desconhecido não pode virar algo que o cliente não sabe renderizar.
	if got := StatusConversaDoContrato("valor_novo"); got != gen.ConversationStatusAi {
		t.Errorf("status desconhecido virou %q", got)
	}
}

// A ida e a volta precisam ser inversas: o que o filtro traduz para o banco, a
// resposta traduz de volta para o contrato. Senão filtrar por "ai" e ler o
// resultado dariam status diferentes.
func TestStatusConversaIdaEVolta(t *testing.T) {
	for _, doContrato := range []gen.ConversationStatus{
		gen.ConversationStatusAi, gen.ConversationStatusHandoff,
		gen.ConversationStatusHuman, gen.ConversationStatusPaused, gen.ConversationStatusClosed,
	} {
		noBanco := StatusConversaParaBanco(string(doContrato))
		devolta := StatusConversaDoContrato(noBanco)
		if devolta != doContrato {
			t.Errorf("%q → banco %q → %q, esperava voltar a %q", doContrato, noBanco, devolta, doContrato)
		}
	}
}

// A resposta da AÇÃO precisa devolver o status derivado das flags — é ela que a
// tela usa para se atualizar na hora. Devolver a coluna crua fazia a conversa
// aparecer como "IA" logo depois de o operador pausar, e a pausa parecia não ter
// funcionado (ela funcionava: o motor lê `paused`).
func TestStatusDaAcaoSegueAsFlags(t *testing.T) {
	casos := []struct {
		nome    string
		linha   dbv1.Conversation
		querido gen.ConversationStatus
	}{
		{"pausada vence o status gravado",
			dbv1.Conversation{Status: "ia", Paused: true}, gen.ConversationStatusPaused},
		{"humano vence a pausa",
			dbv1.Conversation{Status: "ia", Paused: true, Human: true}, gen.ConversationStatusHuman},
		{"sem flag, vale o status gravado",
			dbv1.Conversation{Status: "handoff"}, gen.ConversationStatusHandoff},
		{"nem flag nem status é IA",
			dbv1.Conversation{}, gen.ConversationStatusAi},
	}
	for _, c := range casos {
		if got := paraConversaV1(c.linha).Status; got != c.querido {
			t.Errorf("%s: %v, queria %v", c.nome, got, c.querido)
		}
		// E o booleano continua indo junto: a thread lê os dois.
		if paraConversaV1(c.linha).Paused != c.linha.Paused {
			t.Errorf("%s: o campo paused não foi repassado", c.nome)
		}
	}
}

// A ferramenta ligada que não chega ao modelo precisa dizer POR QUÊ. Antes disso
// o descarte era um `continue` mudo, e de fora ficava igual a "a IA decidiu não
// usar a ferramenta" — foi o que escondeu, por semanas, uma conta inteira com
// preencher_campo ligado e nenhum campo marcado para IA.
func TestMotivoDeFerramentaIndisponivel(t *testing.T) {
	casos := []struct {
		nome       string
		ferramenta string
		temKommo   bool
		campos     int
		etapas     int
		produtos   int
		querMotivo bool
	}{
		{"preencher_campo sem campo com IA", "preencher_campo", true, 0, 1, 1, true},
		{"preencher_campo com campo", "preencher_campo", true, 3, 1, 1, false},
		{"mover_card sem etapa liberada", "mover_card", true, 3, 0, 1, true},
		{"mover_card com etapa", "mover_card", true, 3, 2, 1, false},
		{"ferramenta de card sem Kommo", "adicionar_tag", false, 3, 2, 1, true},
		{"ferramenta que não é de card passa sem Kommo", "passar_para_humano", false, 0, 0, 0, false},
		{"enviar_produto sem catálogo", "enviar_produto", true, 3, 2, 0, true},
		{"enviar_produto com catálogo", "enviar_produto", true, 3, 2, 4, false},
	}
	for _, c := range casos {
		motivo := motivoIndisponivel(c.ferramenta, c.temKommo, false, c.campos, c.etapas, c.produtos, false)
		if (motivo != "") != c.querMotivo {
			t.Errorf("%s: motivo=%q, queria motivo=%v", c.nome, motivo, c.querMotivo)
		}
		// A mensagem é lida por quem opera o painel: tem de dizer o que fazer.
		if motivo != "" && !strings.ContainsAny(motivo, ".") {
			t.Errorf("%s: motivo sem frase completa: %q", c.nome, motivo)
		}
	}
}

// As duas ferramentas novas precisam existir nas TRÊS pontas: catálogo (o
// painel), esquema (o que o modelo recebe) e despacho (o que executa). Faltar
// uma delas não quebra compilação — a ferramenta só some em silêncio, que é
// exatamente o modo de falhar que passamos o dia caçando.
func TestFerramentasDeCRMEstaoInteiras(t *testing.T) {
	catalogo := map[string]bool{}
	for _, f := range catalogoDeFerramentas() {
		catalogo[f.Name] = true
	}
	for _, nome := range []string{"criar_nota", "criar_tarefa", "remover_tag"} {
		if !catalogo[nome] {
			t.Errorf("%s: fora do catálogo — o painel não mostra", nome)
		}
		if esquemaDaFerramenta(nome) == nil {
			t.Errorf("%s: sem esquema — ferramentasHabilitadas descarta antes de oferecer", nome)
		}
		if !ferramentaDeCard(nome) {
			t.Errorf("%s: não é tratada como ferramenta de card — seria oferecida a conta sem Kommo", nome)
		}
		// E, sem Kommo, o motivo precisa dizer isso em vez de sumir calado.
		if motivoIndisponivel(nome, false, false, 3, 3, 3, false) == "" {
			t.Errorf("%s: sem Kommo deveria ter motivo", nome)
		}
	}

	// buscar_produtos não é de card, mas tem as mesmas três pontas — e a
	// exigência própria: catálogo MCP conectado.
	if !catalogo["buscar_produtos"] {
		t.Error("buscar_produtos: fora do catálogo — o painel não mostra")
	}
	if esquemaDaFerramenta("buscar_produtos") == nil {
		t.Error("buscar_produtos: sem esquema — seria descartada antes de chegar ao modelo")
	}
	if motivoIndisponivel("buscar_produtos", true, false, 3, 3, 3, false) == "" {
		t.Error("buscar_produtos: sem catálogo MCP deveria ter motivo")
	}
	if motivoIndisponivel("buscar_produtos", true, true, 3, 3, 3, false) != "" {
		t.Error("buscar_produtos: com catálogo MCP não deveria ter impedimento")
	}
}

// Os nomes que vieram do v1 precisam RESOLVER para a implementação certa.
//
// Na dakza havia quatro ferramentas assim — visíveis no painel, ligadas, com
// descrição escrita à mão — e nenhuma chegava ao modelo: o esquema era
// procurado pelo nome literal, não achava, e ferramentasHabilitadas descartava
// em silêncio.
func TestApelidosDeFerramentaDoV1(t *testing.T) {
	casos := map[string]string{
		"transferir_para_humano": "passar_para_humano",
		"registrar_nota":         "criar_nota",
		"adicionar_nota":         "criar_nota",
		"abrir_tarefa":           "criar_tarefa",
	}
	for antigo, canonico := range casos {
		if got := nomeCanonicoDaFerramenta(antigo); got != canonico {
			t.Errorf("%s resolveu para %q, queria %q", antigo, got, canonico)
		}
		// O que importa de verdade: com o apelido, ela ganha esquema — sem
		// esquema a ferramenta é descartada antes de ser oferecida.
		if esquemaDaFerramenta(antigo) == nil {
			t.Errorf("%s continua sem esquema; seria descartada em silêncio", antigo)
		}
	}
	// Nome que não existe mesmo continua sem esquema — o descarte ali é correto.
	if esquemaDaFerramenta("ferramenta_que_nunca_existiu") != nil {
		t.Error("nome desconhecido ganhou esquema")
	}
	// E encerrar_conversa, que não é de card, funciona sem Kommo.
	if ferramentaDeCard("encerrar_conversa") {
		t.Error("encerrar_conversa não escreve no card; exigir Kommo a esconderia de conta solo")
	}
	if esquemaDaFerramenta("encerrar_conversa") == nil {
		t.Error("encerrar_conversa sem esquema")
	}
}

// enviar_produto tem a mesma exigência das outras: sem catálogo ativo ela não é
// oferecida, e o painel precisa dizer isso. Sem esse aviso, a IA prometeria ao
// lead uma foto que nunca chega.
func TestFerramentaDeProdutoEstaInteira(t *testing.T) {
	catalogo := map[string]bool{}
	for _, f := range catalogoDeFerramentas() {
		catalogo[f.Name] = true
	}
	if !catalogo["enviar_produto"] {
		t.Error("enviar_produto fora do catálogo — o painel não mostra")
	}
	if esquemaDaFerramenta("enviar_produto") == nil {
		t.Error("enviar_produto sem esquema — seria descartada antes de ser oferecida")
	}
	// Não escreve no card do Kommo: conta solo também mostra produto.
	if ferramentaDeCard("enviar_produto") {
		t.Error("enviar_produto exigindo Kommo esconderia a ferramenta de conta solo")
	}
}
