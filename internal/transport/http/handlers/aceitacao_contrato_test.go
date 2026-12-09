package handlers

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
)

// Os testes deste arquivo falam com a API pelo MESMO caminho do painel:
// httptest → router de produção → middleware de autenticação → binding do
// contrato → handler. É a única camada que vê o formato do erro, a validação
// do binding e a serialização de volta — tudo que um teste chamando o método
// do Servidor direto pula.

// TestRegraDeTempoSemCondicaoEhRecusadaComExplicacao_Aceitacao trava a guarda
// do incidente de 25/08, no ponto onde ela fala com um humano.
//
// Uma regra de tempo com ação de envio e nenhuma condição atinge TODOS os
// leads da conta a cada janela — foi o que arrastou 496 cards. A guarda existe
// (validarAntiDuplicata), mas a resposta é o produto: um 400 seco ensinaria
// nada, e quem monta a regra tentaria de novo até "passar". O corpo precisa
// contar o porquê.
func TestRegraDeTempoSemCondicaoEhRecusadaComExplicacao_Aceitacao(t *testing.T) {
	s := novaSuite(t, comHTTP())

	status, corpo := s.fazerJSON(http.MethodPost, "/accounts/"+s.ContaID.String()+"/automations", map[string]any{
		"name":           "reengaja geral",
		"trigger_type":   "sem_resposta",
		"trigger_config": map[string]any{"trigger_type": "sem_resposta", "espera": map[string]any{"valor": 1, "unidade": "hora"}},
		"conditions":     []any{},
		"actions":        []any{map[string]any{"type": "enviar_mensagem", "text": "oi de novo"}},
	})

	if status != http.StatusBadRequest {
		t.Fatalf("status = %d, queria 400; corpo: %s", status, corpo)
	}
	if !strings.Contains(string(corpo), "496 cards") {
		t.Errorf("a recusa não conta o incidente que a justifica: %s", corpo)
	}

	// E a regra NÃO pode ter sido gravada pela metade.
	var n int
	if err := s.DB.QueryRow(t.Context(), `SELECT count(*) FROM automation_rules WHERE account_id=$1`, s.ContaID).Scan(&n); err != nil {
		t.Fatalf("contando regras: %v", err)
	}
	if n != 0 {
		t.Errorf("regras gravadas = %d, queria 0 — a recusa não pode deixar rastro", n)
	}
}

// TestPrazoComUnidadeSobreviveAoIdaEVolta_Aceitacao cobre a regressão do prazo
// com unidade, no único nível que a vê inteira.
//
// O operador escreve "3 dias"; o servidor grava a Duracao E espelha hours: 72
// no trigger_desc, porque o acervo da v1 — e o próprio v1, enquanto contas não
// migradas existirem — só conhece o campo numérico. Quebrar o espelho não
// falha nada aqui: quebra a MESMA regra lida pelo outro leitor, meses depois.
func TestPrazoComUnidadeSobreviveAoIdaEVolta_Aceitacao(t *testing.T) {
	s := novaSuite(t, comHTTP())
	base := "/accounts/" + s.ContaID.String() + "/automations"

	status, corpo := s.fazerJSON(http.MethodPost, base, map[string]any{
		"name":           "reengaja 3 dias",
		"trigger_type":   "sem_resposta",
		"trigger_config": map[string]any{"trigger_type": "sem_resposta", "espera": map[string]any{"valor": 3, "unidade": "dia"}},
		"conditions": []any{map[string]any{
			"field": "horas", "operator": "gte", "value": "3", "unidade": "dia",
		}},
		"actions": []any{map[string]any{"type": "toggle_agente", "enabled": false}},
	})
	if status != http.StatusCreated && status != http.StatusOK {
		t.Fatalf("criar a regra: status = %d; corpo: %s", status, corpo)
	}

	// A volta pelo contrato: o GET devolve o prazo NA UNIDADE que o operador
	// escreveu — devolver 72 horas para quem escreveu 3 dias é o mesmo dado e a
	// pior das telas.
	status, lista := s.fazerJSON(http.MethodGet, base, nil)
	if status != http.StatusOK {
		t.Fatalf("listar: status = %d; corpo: %s", status, lista)
	}
	var pagina struct {
		Items []struct {
			ID            uuid.UUID `json:"id"`
			TriggerConfig struct {
				Espera struct {
					Valor   int    `json:"valor"`
					Unidade string `json:"unidade"`
				} `json:"espera"`
			} `json:"trigger_config"`
		} `json:"items"`
	}
	if err := json.Unmarshal(lista, &pagina); err != nil {
		t.Fatalf("lendo a lista: %v — corpo: %s", err, lista)
	}
	if len(pagina.Items) != 1 {
		t.Fatalf("regras = %d, queria 1", len(pagina.Items))
	}
	if e := pagina.Items[0].TriggerConfig.Espera; e.Valor != 3 || e.Unidade != "dia" {
		t.Errorf("espera voltou como %d %s, queria 3 dia", e.Valor, e.Unidade)
	}

	// E o espelho legado, no dado gravado: hours precisa valer 72.
	var desc string
	if err := s.DB.QueryRow(t.Context(), `SELECT trigger_desc FROM automation_rules WHERE account_id=$1`, s.ContaID).Scan(&desc); err != nil {
		t.Fatalf("lendo trigger_desc: %v", err)
	}
	var legado struct {
		Hours int `json:"hours"`
	}
	if err := json.Unmarshal([]byte(desc), &legado); err != nil {
		t.Fatalf("trigger_desc não é JSON: %v — %s", err, desc)
	}
	if legado.Hours != 72 {
		t.Errorf("hours = %d, queria 72 — o leitor da v1 leria o prazo errado", legado.Hours)
	}
}

// TestReplicacaoComMoldeVazioNaoDestroiODestino_Aceitacao é a metade que o
// teste de integração não cobre: a RESPOSTA que chega à tela.
//
// A integração já prova que o destino é preservado. Mas o incidente teve duas
// partes, e a segunda foi o relatório — "1 blocos copiados" dizia a mesma
// frase para 172 campos e para nenhum, e por isso catorze execuções passaram
// sem ninguém notar. A tela só distingue se a resposta distinguir.
func TestReplicacaoComMoldeVazioNaoDestroiODestino_Aceitacao(t *testing.T) {
	s := novaSuite(t, comHTTP())
	ctx := t.Context()

	// O destino tem configuração de verdade; o molde (a conta da suíte) é vazio.
	destino := uuid.New()
	mustExec(t, s.DB, `INSERT INTO accounts (id, name, subdomain) VALUES ($1,'Destino Com Campos','')`, destino)
	mustExec(t, s.DB, `INSERT INTO account_members (account_id, user_id, role) VALUES ($1,$2,'admin')`, destino, s.UsuarioID)
	for _, nome := range []string{"Origem", "Procedimento", "Convênio"} {
		mustExec(t, s.DB, `INSERT INTO custom_fields (account_id, entity, name, field_type) VALUES ($1,'lead',$2,'text')`, destino, nome)
	}
	t.Cleanup(func() {
		_, _ = s.DB.Exec(ctx, `DELETE FROM custom_fields WHERE account_id=$1`, destino)
		_, _ = s.DB.Exec(ctx, `DELETE FROM account_members WHERE account_id=$1`, destino)
		_, _ = s.DB.Exec(ctx, `DELETE FROM accounts WHERE id=$1`, destino)
	})

	status, corpo := s.fazerJSON(http.MethodPost, "/accounts/"+s.ContaID.String()+"/replicate", map[string]any{
		"parts": []string{"campos"}, "targets": []string{destino.String()}, "overwrite": true,
	})
	if status != http.StatusOK {
		t.Fatalf("replicar: status = %d; corpo: %s", status, corpo)
	}

	var resp struct {
		Results []struct {
			Ok       bool `json:"ok"`
			Detalhes []struct {
				Part          string  `json:"part"`
				Items         int     `json:"items"`
				SkippedReason *string `json:"skipped_reason"`
			} `json:"detalhes"`
		} `json:"results"`
	}
	if err := json.Unmarshal(corpo, &resp); err != nil {
		t.Fatalf("lendo a resposta: %v — %s", err, corpo)
	}
	if len(resp.Results) != 1 || len(resp.Results[0].Detalhes) != 1 {
		t.Fatalf("resposta sem o detalhe por bloco: %s", corpo)
	}
	d := resp.Results[0].Detalhes[0]
	if d.Items != 0 || d.SkippedReason == nil || *d.SkippedReason == "" {
		t.Errorf("o bloco pulado precisa chegar à tela como 0 itens + motivo; veio %+v", d)
	}

	// E o destino continua inteiro — a metade que já era coberta, reafirmada
	// aqui porque este caminho passa pelo handler, não pelo aplicarPartes direto.
	var campos int
	if err := s.DB.QueryRow(ctx, `SELECT count(*) FROM custom_fields WHERE account_id=$1`, destino).Scan(&campos); err != nil {
		t.Fatalf("contando campos do destino: %v", err)
	}
	if campos != 3 {
		t.Errorf("o destino ficou com %d campos; molde vazio não pode apagar os 3", campos)
	}
}
