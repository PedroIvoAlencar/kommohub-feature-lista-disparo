package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/agenciabs7/kommohub/internal/domain/agent"
)

// GeradorHermes fala com a administração do LiteLLM do Hermes para criar e
// apagar as chaves virtuais das contas. Usa a chave de administrador da
// instalação (HERMES_CHAVE_ADMIN), que nunca sai do servidor: quem chama os
// modelos é a chave de cada conta, criada aqui com o tipo "llm_api" — ela só
// conversa com os modelos, não administra nada.
type GeradorHermes struct {
	base  string
	chave string
	http  *http.Client
}

var _ agent.GeradorDeChaves = (*GeradorHermes)(nil)

// NovoGeradorHermes devolve o gerador, ou nil (interface nula, não ponteiro
// nulo) quando falta o endereço ou a chave de administrador — é a ausência
// dele que faz o painel pedir a chave à mão.
func NovoGeradorHermes(baseURL, chaveAdmin string) agent.GeradorDeChaves {
	baseURL, chaveAdmin = strings.TrimSpace(baseURL), strings.TrimSpace(chaveAdmin)
	if baseURL == "" || chaveAdmin == "" {
		return nil
	}
	// As rotas de administração ficam na raiz do LiteLLM, não sob /v1.
	base := strings.TrimSuffix(strings.TrimRight(baseURL, "/"), "/v1")
	return &GeradorHermes{base: base, chave: chaveAdmin, http: &http.Client{Timeout: 20 * time.Second}}
}

// ErrAdminHermesRecusado: o LiteLLM recusou a chave de administrador.
var ErrAdminHermesRecusado = errors.New("o Hermes recusou a chave de administrador da instalação (HERMES_CHAVE_ADMIN)")

func (g *GeradorHermes) GerarChave(ctx context.Context, apelido string, metadados map[string]string) (string, error) {
	var resp struct {
		Key string `json:"key"`
	}
	corpo := map[string]any{"key_alias": apelido, "key_type": "llm_api", "metadata": metadados}
	if err := g.post(ctx, "/key/generate", corpo, &resp); err != nil {
		return "", err
	}
	if resp.Key == "" {
		return "", errors.New("o Hermes criou a chave mas não a devolveu")
	}
	return resp.Key, nil
}

func (g *GeradorHermes) ApagarChave(ctx context.Context, apelido string) error {
	err := g.post(ctx, "/key/delete", map[string]any{"key_aliases": []string{apelido}}, nil)
	var e *erroDoHermes
	// Apelido sem chave volta como 404 (ou 400, conforme a versão): já está
	// como quem chamou queria.
	if errors.As(err, &e) && (e.status == http.StatusNotFound || e.status == http.StatusBadRequest) {
		return nil
	}
	return err
}

type erroDoHermes struct {
	status int
	corpo  string
}

func (e *erroDoHermes) Error() string {
	return fmt.Sprintf("a administração do Hermes respondeu HTTP %d: %s", e.status, e.corpo)
}

func (g *GeradorHermes) post(ctx context.Context, caminho string, corpo, destino any) error {
	b, err := json.Marshal(corpo)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, g.base+caminho, bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+g.chave)
	req.Header.Set("Content-Type", "application/json")
	resp, err := g.http.Do(req)
	if err != nil {
		return fmt.Errorf("falando com a administração do Hermes: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	dados, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	switch {
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return ErrAdminHermesRecusado
	case resp.StatusCode >= 300:
		resumo := strings.TrimSpace(string(dados))
		if len(resumo) > 200 {
			resumo = resumo[:200]
		}
		return &erroDoHermes{status: resp.StatusCode, corpo: resumo}
	}
	if destino == nil {
		return nil
	}
	return json.Unmarshal(dados, destino)
}
