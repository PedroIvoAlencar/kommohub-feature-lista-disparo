package kommo

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/agenciabs7/kommohub/internal/domain/account"
)

// TestCriarTarefaVaiComoLista trava os dois detalhes da API que não avisam
// quando estão errados: a criação é coleção, e o prazo é epoch em SEGUNDOS.
// Milissegundos aqui não daria erro — criaria a tarefa no ano 56000.
func TestCriarTarefaVaiComoLista(t *testing.T) {
	cliente, grav, _ := novoAmbiente(t, roteador(t, map[string]http.HandlerFunc{
		"/api/v4/tasks": json200(`{"_embedded":{"tasks":[{"id":9911}]}}`),
	}))

	prazo := time.Date(2026, 8, 13, 14, 0, 0, 0, time.UTC)
	id, err := cliente.CriarTarefa(context.Background(), novaTarefaDeTeste(prazo, 2, 77))
	if err != nil {
		t.Fatalf("erro inesperado: %v", err)
	}
	if id != 9911 {
		t.Errorf("id=%d, queria 9911", id)
	}

	var enviado []map[string]any
	decodificar(t, grav.em(t, 0).Corpo, &enviado)
	if len(enviado) != 1 {
		t.Fatalf("o corpo tem de ser uma LISTA de um item, veio %d", len(enviado))
	}
	item := enviado[0]
	if item["entity_type"] != "leads" {
		t.Errorf("entity_type=%v", item["entity_type"])
	}
	if v, _ := item["complete_till"].(float64); int64(v) != prazo.Unix() {
		t.Errorf("complete_till=%v, queria %d (epoch em segundos)", item["complete_till"], prazo.Unix())
	}
	if v, _ := item["task_type_id"].(float64); int64(v) != 2 {
		t.Errorf("task_type_id=%v", item["task_type_id"])
	}
	if v, _ := item["responsible_user_id"].(float64); int64(v) != 77 {
		t.Errorf("responsible_user_id=%v", item["responsible_user_id"])
	}
}

// TestCriarTarefaOmiteOpcionaisZerados: mandar task_type_id=0 faria o Kommo
// recusar; o combinado é que zero significa "usa o padrão da conta".
func TestCriarTarefaOmiteOpcionaisZerados(t *testing.T) {
	cliente, grav, _ := novoAmbiente(t, roteador(t, map[string]http.HandlerFunc{
		"/api/v4/tasks": json200(`{"_embedded":{"tasks":[{"id":1}]}}`),
	}))

	if _, err := cliente.CriarTarefa(context.Background(),
		novaTarefaDeTeste(time.Now().Add(time.Hour), 0, 0)); err != nil {
		t.Fatalf("erro inesperado: %v", err)
	}

	var enviado []map[string]any
	decodificar(t, grav.em(t, 0).Corpo, &enviado)
	for _, chave := range []string{"task_type_id", "responsible_user_id"} {
		if _, tem := enviado[0][chave]; tem {
			t.Errorf("%s foi enviado zerado; devia ficar de fora", chave)
		}
	}
}

// TestConcluirTarefaExigeResultado: o Kommo recusa concluir sem texto de
// resultado, com um 400 genérico. Barrar antes dá ao operador a frase certa.
func TestConcluirTarefaExigeResultado(t *testing.T) {
	cliente, grav, _ := novoAmbiente(t, roteador(t, map[string]http.HandlerFunc{
		"/api/v4/tasks/55": json200(`{}`),
	}))

	err := cliente.ConcluirTarefa(context.Background(), 55, "   ")
	if err == nil {
		t.Fatal("resultado vazio devia ser recusado antes de sair daqui")
	}
	if !strings.Contains(err.Error(), "resultado") {
		t.Errorf("a mensagem devia dizer o que fazer, veio: %v", err)
	}
	if len(grav.itens) != 0 {
		t.Errorf("não podia ter chamado o Kommo: %d requisição(ões)", len(grav.itens))
	}

	if err := cliente.ConcluirTarefa(context.Background(), 55, "cliente atendido"); err != nil {
		t.Fatalf("erro inesperado: %v", err)
	}
	var corpo map[string]any
	decodificar(t, grav.em(t, 0).Corpo, &corpo)
	if corpo["is_completed"] != true {
		t.Errorf("is_completed=%v", corpo["is_completed"])
	}
	res, _ := corpo["result"].(map[string]any)
	if res["text"] != "cliente atendido" {
		t.Errorf("result.text=%v", res["text"])
	}
}

// TestTarefasDoLeadFiltraNoServidor: peneirar aqui obrigaria a paginar todas as
// tarefas fechadas de um card antigo, gastando o orçamento de req/s da conta.
func TestTarefasDoLeadFiltraNoServidor(t *testing.T) {
	cliente, grav, _ := novoAmbiente(t, roteador(t, map[string]http.HandlerFunc{
		"/api/v4/tasks": json200(`{"_embedded":{"tasks":[
			{"id":1,"text":"Ligar","task_type_id":1,"complete_till":1786500000,"is_completed":false,"responsible_user_id":9}
		]}}`),
	}))

	tarefas, err := cliente.TarefasDoLead(context.Background(), 4242, true)
	if err != nil {
		t.Fatalf("erro inesperado: %v", err)
	}
	if len(tarefas) != 1 || tarefas[0].ExternoID != 1 || tarefas[0].Texto != "Ligar" {
		t.Fatalf("tarefas inesperadas: %+v", tarefas)
	}
	if !tarefas[0].Prazo.Equal(time.Unix(1786500000, 0).UTC()) {
		t.Errorf("prazo=%v", tarefas[0].Prazo)
	}

	q := grav.em(t, 0).Query
	if q.Get("filter[entity_id]") != "4242" || q.Get("filter[entity_type]") != "leads" {
		t.Errorf("filtro de entidade errado: %v", q)
	}
	if q.Get("filter[is_completed]") != "0" {
		t.Errorf("abertas devia filtrar is_completed=0, veio %q", q.Get("filter[is_completed]"))
	}
}

func novaTarefaDeTeste(prazo time.Time, tipo, responsavel int64) account.NovaTarefa {
	return account.NovaTarefa{
		LeadExternoID: 4242,
		Texto:         "Ligar para o cliente",
		Prazo:         prazo,
		TipoID:        tipo,
		Responsavel:   responsavel,
	}
}

// --- remoção de tag ---
//
// O Kommo trata `_embedded.tags` como substituição. Um engano aqui apaga a
// classificação que o time montou à mão, e não há desfazer — por isso os três
// testes abaixo cercam justamente o que sobra depois da escrita.

// TestRemoverTagPreservaAsOutras: a única tag que some é a pedida, e o resto
// volta por ID (nome reenviado poderia criar tag nova se alguém renomeou).
func TestRemoverTagPreservaAsOutras(t *testing.T) {
	cliente, grav, _ := novoAmbiente(t, roteador(t, map[string]http.HandlerFunc{
		"/api/v4/leads/700": func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodGet {
				json200(`{"id":700,"_embedded":{"tags":[
					{"id":11,"name":"VIP"},{"id":22,"name":"Reprovado"},{"id":33,"name":"Indicação"}
				]}}`)(w, r)
				return
			}
			json200(`{}`)(w, r)
		},
	}))

	if err := cliente.RemoverTag(context.Background(), 700, "Reprovado"); err != nil {
		t.Fatalf("erro inesperado: %v", err)
	}

	var corpo struct {
		Embedded struct {
			Tags []map[string]any `json:"tags"`
		} `json:"_embedded"`
	}
	decodificar(t, grav.em(t, 1).Corpo, &corpo)
	if len(corpo.Embedded.Tags) != 2 {
		t.Fatalf("deviam sobrar 2 tags, sobraram %d: %v", len(corpo.Embedded.Tags), corpo.Embedded.Tags)
	}
	for _, tag := range corpo.Embedded.Tags {
		if _, tem := tag["id"]; !tem {
			t.Errorf("tag reenviada sem id: %v — pelo nome o Kommo pode criar outra", tag)
		}
		if v, _ := tag["id"].(float64); int64(v) == 22 {
			t.Error("a tag removida voltou no corpo")
		}
	}
}

// TestRemoverTagAusenteNaoEscreve: o estado desejado já vale. Escrever à toa
// gastaria chamada e, pior, reenviaria a lista inteira sem necessidade.
func TestRemoverTagAusenteNaoEscreve(t *testing.T) {
	cliente, grav, _ := novoAmbiente(t, roteador(t, map[string]http.HandlerFunc{
		"/api/v4/leads/700": json200(`{"id":700,"_embedded":{"tags":[{"id":11,"name":"VIP"}]}}`),
	}))

	if err := cliente.RemoverTag(context.Background(), 700, "Reprovado"); err != nil {
		t.Fatalf("tag ausente não é erro: %v", err)
	}
	if len(grav.itens) != 1 {
		t.Errorf("devia ter só a leitura, houve %d requisição(ões)", len(grav.itens))
	}
}

// TestRemoverTagIgnoraCaixa: o Kommo não deixa coexistir "VIP" e "vip", então
// comparar com caixa faria a remoção falhar em silêncio.
func TestRemoverTagIgnoraCaixa(t *testing.T) {
	cliente, grav, _ := novoAmbiente(t, roteador(t, map[string]http.HandlerFunc{
		"/api/v4/leads/700": func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodGet {
				json200(`{"id":700,"_embedded":{"tags":[{"id":11,"name":"VIP"},{"id":22,"name":"Novo"}]}}`)(w, r)
				return
			}
			json200(`{}`)(w, r)
		},
	}))

	if err := cliente.RemoverTag(context.Background(), 700, "vip"); err != nil {
		t.Fatalf("erro inesperado: %v", err)
	}
	var corpo struct {
		Embedded struct {
			Tags []map[string]any `json:"tags"`
		} `json:"_embedded"`
	}
	decodificar(t, grav.em(t, 1).Corpo, &corpo)
	if len(corpo.Embedded.Tags) != 1 {
		t.Fatalf("devia sobrar só a Novo, sobraram %d", len(corpo.Embedded.Tags))
	}
	if v, _ := corpo.Embedded.Tags[0]["id"].(float64); int64(v) != 22 {
		t.Errorf("sobrou a tag errada: %v", corpo.Embedded.Tags[0])
	}
}

// TestRemoverTagNaoLimpaTudoSeALeituraFalhar: o pior desfecho possível é o
// PATCH sair com lista vazia e zerar as tags do card.
func TestRemoverTagNaoLimpaTudoSeALeituraFalhar(t *testing.T) {
	cliente, grav, _ := novoAmbiente(t, roteador(t, map[string]http.HandlerFunc{
		"/api/v4/leads/700": func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusBadRequest)
		},
	}))

	if err := cliente.RemoverTag(context.Background(), 700, "VIP"); err == nil {
		t.Fatal("leitura falha tem de virar erro, não escrita às cegas")
	}
	for _, r := range grav.itens {
		if r.Metodo == http.MethodPatch {
			t.Fatalf("escreveu sem saber as tags atuais: %s", r.Corpo)
		}
	}
}
