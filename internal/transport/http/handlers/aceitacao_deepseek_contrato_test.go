package handlers

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
	"github.com/agenciabs7/kommohub/internal/domain/credencial"
)

// A DeepSeek pelo contrato, com a pilha HTTP de produção: gravar, ler, testar
// e remover a chave; escolher o modelo; ver o catálogo.

func TestChaveDaDeepSeekPeloContrato_Aceitacao(t *testing.T) {
	s := novaSuite(t, comHTTP(), comDeepSeek())
	base := "/accounts/" + s.ContaID.String() + "/settings/deepseek"

	status, corpo := s.fazerJSON(http.MethodPut, base, map[string]any{"key": "sk-ds-nova-chave-abcd"})
	if status != http.StatusOK {
		t.Fatalf("PUT: status %d — %s", status, corpo)
	}
	var resp struct {
		Configured bool    `json:"configured"`
		Source     *string `json:"source"`
		Hint       *string `json:"hint"`
	}
	if err := json.Unmarshal(corpo, &resp); err != nil {
		t.Fatal(err)
	}
	if !resp.Configured || resp.Source == nil || *resp.Source != "account" || resp.Hint == nil || !strings.HasSuffix(*resp.Hint, "abcd") {
		t.Errorf("resposta do PUT = %s", corpo)
	}
	if strings.Contains(string(corpo), "sk-ds-nova-chave") {
		t.Error("o segredo voltou ao navegador — só a dica pode voltar")
	}

	status, corpo = s.fazerJSON(http.MethodGet, "/accounts/"+s.ContaID.String()+"/settings", nil)
	if status != http.StatusOK {
		t.Fatalf("GET settings: status %d", status)
	}
	var st struct {
		DeepseekConfigured *bool   `json:"deepseek_configured"`
		DeepseekSource     *string `json:"deepseek_source"`
	}
	_ = json.Unmarshal(corpo, &st)
	if st.DeepseekConfigured == nil || !*st.DeepseekConfigured || st.DeepseekSource == nil || *st.DeepseekSource != "account" {
		t.Errorf("settings não refletem a chave: %s", corpo)
	}

	// O Testar fala com o servidor da DeepSeek, com a chave gravada.
	status, corpo = s.fazerJSON(http.MethodPost, base+"/test", nil)
	var teste struct {
		Ok              bool `json:"ok"`
		ModelsAvailable *int `json:"models_available"`
	}
	if err := json.Unmarshal(corpo, &teste); status != http.StatusOK || err != nil || !teste.Ok || teste.ModelsAvailable == nil || *teste.ModelsAvailable != 2 {
		t.Fatalf("teste: status %d, %s", status, corpo)
	}
	if tok := s.DeepSeek.UmaEm(t, "/models").Token; tok != "Bearer sk-ds-nova-chave-abcd" {
		t.Errorf("o teste saiu com %q", tok)
	}

	// Vazia remove; sem chave da plataforma na suíte, fica não-configurada.
	status, corpo = s.fazerJSON(http.MethodPut, base, map[string]any{"key": ""})
	if err := json.Unmarshal(corpo, &resp); status != http.StatusOK || err != nil || resp.Configured {
		t.Errorf("remoção: status %d, %s", status, corpo)
	}
}

// Trocar para a DeepSeek sem chave é 409 — e só a TROCA: salvar o prompt de
// uma conta que já está na DeepSeek não pode ser barrado.
func TestTrocarParaDeepSeekSemChave_Aceitacao(t *testing.T) {
	s := novaSuite(t, comHTTP(), comDeepSeek())
	mustExec(t, s.DB, `INSERT INTO ai_agents (account_id, model, system_prompt) VALUES ($1,'gpt-4o-mini','Atenda.')`, s.ContaID)
	rota := "/accounts/" + s.ContaID.String() + "/agent"
	modeloGravado := func() string {
		var m string
		_ = s.DB.QueryRow(context.Background(), `SELECT model FROM ai_agents WHERE account_id=$1`, s.ContaID).Scan(&m)
		return m
	}

	status, corpo := s.fazerJSON(http.MethodPatch, rota, map[string]any{"model": "deepseek-flash", "system_prompt": "Atenda."})
	if status != http.StatusConflict || !strings.Contains(string(corpo), "deepseek_key_missing") {
		t.Fatalf("troca sem chave: status %d — %s", status, corpo)
	}
	if !strings.Contains(string(corpo), "chave da DeepSeek") {
		t.Errorf("a mensagem não diz o que fazer: %s", corpo)
	}
	if m := modeloGravado(); m != "gpt-4o-mini" {
		t.Errorf("o modelo foi gravado mesmo com o 409: %q", m)
	}

	s.Creds.valores[credencial.TipoDeepSeekKey] = "ds-da-conta"
	status, corpo = s.fazerJSON(http.MethodPatch, rota, map[string]any{"model": "deepseek-flash"})
	if status != http.StatusOK || !strings.Contains(string(corpo), `"model_provider":"deepseek"`) {
		t.Fatalf("troca com chave: status %d — %s", status, corpo)
	}

	// A chave sumiu depois (removida, expirou): salvar o prompt continua possível.
	delete(s.Creds.valores, credencial.TipoDeepSeekKey)
	status, corpo = s.fazerJSON(http.MethodPatch, rota, map[string]any{"model": "deepseek-flash", "system_prompt": "Atenda bem."})
	if status != http.StatusOK {
		t.Errorf("salvar o prompt sem trocar de modelo foi barrado: status %d — %s", status, corpo)
	}
}

func TestCatalogoDeModelosTemADeepSeek_Aceitacao(t *testing.T) {
	s := novaSuite(t, comHTTP())
	status, corpo := s.fazerJSON(http.MethodGet, "/accounts/"+s.ContaID.String()+"/agent/models", nil)
	if status != http.StatusOK {
		t.Fatalf("status %d — %s", status, corpo)
	}
	var resp struct {
		Models []struct {
			ID       string  `json:"id"`
			Provider *string `json:"provider"`
		} `json:"models"`
	}
	if err := json.Unmarshal(corpo, &resp); err != nil {
		t.Fatal(err)
	}
	provedores := map[string]string{}
	for _, m := range resp.Models {
		if m.Provider == nil {
			t.Errorf("modelo %s sem provider", m.ID)
			continue
		}
		provedores[m.ID] = *m.Provider
	}
	for id, quer := range map[string]string{"gpt-4o-mini": "openai", "o3": "openai", "deepseek-flash": "deepseek", "deepseek-v4-pro": "deepseek"} {
		if provedores[id] != quer {
			t.Errorf("%s: provider = %q, queria %q", id, provedores[id], quer)
		}
	}
}

// Replicar um agente da DeepSeek para uma conta sem chave da DeepSeek copia o
// resto e mantém o modelo do destino — e diz isso.
func TestReplicacaoNaoLevaDeepSeekParaQuemNaoTemChave(t *testing.T) {
	s := novaSuite(t)
	ctx := context.Background()
	molde := &moldeConfig{}
	molde.agente = &dbv1.AiAgent{Model: "deepseek-v4-pro", SystemPrompt: "Atenda."}
	mustExec(t, s.DB, `INSERT INTO ai_agents (account_id, model) VALUES ($1,'gpt-4.1-mini')`, s.ContaID)

	cfg, nota := s.Srv.moldeParaODestino(ctx, s.ContaID, molde)
	if cfg.agente.Model != "gpt-4.1-mini" || !strings.Contains(nota, "deepseek-v4-pro") {
		t.Errorf("modelo no destino = %q, nota = %q", cfg.agente.Model, nota)
	}
	if molde.agente.Model != "deepseek-v4-pro" {
		t.Error("o molde compartilhado entre destinos foi alterado")
	}

	s.Creds.valores[credencial.TipoDeepSeekKey] = "ds-do-destino"
	if cfg, nota := s.Srv.moldeParaODestino(ctx, s.ContaID, molde); cfg.agente.Model != "deepseek-v4-pro" || nota != "" {
		t.Errorf("com chave, o destino devia receber o modelo do molde: %q (%q)", cfg.agente.Model, nota)
	}
}
