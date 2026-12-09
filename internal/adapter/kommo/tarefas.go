package kommo

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/agenciabs7/kommohub/internal/domain/account"
)

// Tarefas do Kommo (/api/v4/tasks).
//
// Três detalhes da API moldam este arquivo, e os três já custaram tempo em
// integrações parecidas:
//
//  1. A criação é uma LISTA, como as notas — mandar um objeto solto devolve 400
//     sem dizer o porquê.
//  2. `complete_till` é epoch em SEGUNDOS, não milissegundos. Errar a unidade
//     não dá erro: cria a tarefa com prazo no ano 56000.
//  3. Concluir exige `result.text` junto de `is_completed`. Sem o texto o Kommo
//     recusa, e a mensagem não diz que o que falta é o resultado.

type tarefaKommo struct {
	ID             int64  `json:"id"`
	Texto          string `json:"text"`
	TipoID         int64  `json:"task_type_id"`
	PrazoAte       int64  `json:"complete_till"`
	Concluida      bool   `json:"is_completed"`
	Responsavel    int64  `json:"responsible_user_id"`
	EntidadeID     int64  `json:"entity_id"`
	EntidadeTipo   string `json:"entity_type"`
	CriadoEm       int64  `json:"created_at"`
	AtualizadoEm   int64  `json:"updated_at"`
	ResultadoTexto struct {
		Texto string `json:"text"`
	} `json:"result"`
}

func (t tarefaKommo) paraDominio() account.Tarefa {
	return account.Tarefa{
		ExternoID:   t.ID,
		Texto:       t.Texto,
		TipoID:      t.TipoID,
		Prazo:       time.Unix(t.PrazoAte, 0).UTC(),
		Criada:      instante(t.CriadoEm),
		Concluida:   t.Concluida,
		Responsavel: t.Responsavel,
	}
}

// TarefasDoLead lista as tarefas do card. `apenasAbertas` filtra no SERVIDOR
// (filter[is_completed]=0) em vez de trazer tudo e peneirar aqui: um card
// antigo acumula dezenas de tarefas fechadas, e paginar isso à toa gasta o
// orçamento de ~7 req/s da conta.
func (c *Client) TarefasDoLead(ctx context.Context, leadExternoID int64, apenasAbertas bool) ([]account.Tarefa, error) {
	if leadExternoID == 0 {
		return nil, fmt.Errorf("informe o card para listar as tarefas")
	}
	q := url.Values{}
	q.Set("filter[entity_type]", "leads")
	q.Set("filter[entity_id]", itoa(leadExternoID))
	if apenasAbertas {
		q.Set("filter[is_completed]", "0")
	}

	brutas, err := listarTudo[tarefaKommo](ctx, c, "/tasks", "tasks", q)
	if err != nil {
		return nil, fmt.Errorf("listando as tarefas do card %d no Kommo: %w", leadExternoID, err)
	}
	tarefas := make([]account.Tarefa, 0, len(brutas))
	for _, t := range brutas {
		tarefas = append(tarefas, t.paraDominio())
	}
	return tarefas, nil
}

// CriarTarefa abre uma tarefa no card e devolve o id no CRM.
func (c *Client) CriarTarefa(ctx context.Context, t account.NovaTarefa) (int64, error) {
	texto := strings.TrimSpace(t.Texto)
	if texto == "" {
		return 0, fmt.Errorf("escreva o que a tarefa pede antes de criá-la no Kommo")
	}
	if t.LeadExternoID == 0 {
		return 0, fmt.Errorf("informe o card em que a tarefa será criada")
	}
	if t.Prazo.IsZero() {
		return 0, fmt.Errorf("informe o prazo da tarefa a criar no card %d", t.LeadExternoID)
	}

	item := map[string]any{
		"text":          texto,
		"entity_type":   "leads",
		"entity_id":     t.LeadExternoID,
		"complete_till": t.Prazo.Unix(),
	}
	if t.TipoID > 0 {
		item["task_type_id"] = t.TipoID
	}
	if t.Responsavel > 0 {
		item["responsible_user_id"] = t.Responsavel
	}

	var resp struct {
		Embedded struct {
			Tarefas []struct {
				ID int64 `json:"id"`
			} `json:"tasks"`
		} `json:"_embedded"`
	}
	// Lista de um item: a API de criação é sempre coleção.
	if err := c.executar(ctx, http.MethodPost, "/tasks", []map[string]any{item}, &resp); err != nil {
		return 0, fmt.Errorf("criando a tarefa no card %d no Kommo: %w", t.LeadExternoID, err)
	}
	if len(resp.Embedded.Tarefas) == 0 {
		return 0, fmt.Errorf("o Kommo aceitou a tarefa do card %d mas não devolveu o id", t.LeadExternoID)
	}
	return resp.Embedded.Tarefas[0].ID, nil
}

// ConcluirTarefa fecha a tarefa com o resultado escrito.
func (c *Client) ConcluirTarefa(ctx context.Context, tarefaExternoID int64, resultado string) error {
	resultado = strings.TrimSpace(resultado)
	if resultado == "" {
		// Barra aqui em vez de deixar o Kommo recusar: a recusa dele é um 400
		// genérico que não diz que o que falta é o resultado.
		return fmt.Errorf("escreva o resultado para concluir a tarefa %d — o Kommo exige", tarefaExternoID)
	}
	corpo := map[string]any{
		"is_completed": true,
		"result":       map[string]any{"text": resultado},
	}
	if err := c.executar(ctx, http.MethodPatch, "/tasks/"+itoa(tarefaExternoID), corpo, nil); err != nil {
		return fmt.Errorf("concluindo a tarefa %d no Kommo: %w", tarefaExternoID, err)
	}
	return nil
}
