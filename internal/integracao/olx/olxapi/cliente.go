// Package olxapi fala com a API da OLX. Não guarda tokens nem decide nada:
// recebe o token de quem chama e devolve o que a API respondeu, com os erros
// traduzidos para o que o serviço precisa distinguir.
package olxapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"golang.org/x/time/rate"
)

// Endereços de produção: a autorização do vendedor e a API.
const (
	BaseAutorizacaoPadrao = "https://auth.olx.com.br"
	BaseAPIPadrao         = "https://apps.olx.com.br"
)

// Escopos pedidos na autorização: o nome e o e-mail do vendedor, o chat e os
// leads (autoservice) e o status dos anúncios importados (autoupload).
const escopos = "basic_user_info chat autoservice autoupload"

// ErrTokenInvalido: a OLX recusou o token (401). Ela não documenta validade
// nem renovação — só reconectando.
var ErrTokenInvalido = errors.New("a OLX recusou o token de acesso desta conta")

// ErrNaoEncontrado: o cadastro não existe na OLX (já foi desfeito, ou nunca
// existiu).
var ErrNaoEncontrado = errors.New("o cadastro não existe na OLX")

// ErrLimite: a OLX pediu para esperar (429).
var ErrLimite = errors.New("limite de requisições da OLX")

// Erro é uma recusa da API com o corpo dela, para o log e para a tela. A OLX
// usa formatos diferentes no OAuth e na API; os dois caem aqui.
type Erro struct {
	Status    int
	Codigo    string `json:"error"`
	Descricao string `json:"error_description"`
	Motivo    string `json:"reason"`
	Mensagem  string `json:"message"`
}

func (e *Erro) Error() string {
	partes := []string{}
	for _, p := range []string{e.Codigo, e.Motivo, e.Descricao, e.Mensagem} {
		if p != "" {
			partes = append(partes, p)
		}
	}
	return fmt.Sprintf("a OLX respondeu %d: %s", e.Status, strings.Join(partes, " · "))
}

// App é o app que a conta cadastrou na OLX.
type App struct {
	ClientID string
	Segredo  string
}

// Usuario é o vendedor dono do token.
type Usuario struct {
	Nome  string `json:"user_name"`
	Email string `json:"user_email"`
}

// Cliente é seguro para uso concorrente.
type Cliente struct {
	auth, api string
	http      *http.Client
	// A OLX limita por integrador e não publica o número: o limite local só
	// evita rajadas (reconectar várias contas de uma vez); 429 é tratado.
	limite *rate.Limiter
}

// Opcao muda o cliente — nos testes, os endereços.
type Opcao func(*Cliente)

// ComBase aponta o cliente para outros endereços.
func ComBase(autorizacao, api string) Opcao {
	return func(c *Cliente) {
		c.auth, c.api = strings.TrimRight(autorizacao, "/"), strings.TrimRight(api, "/")
	}
}

// Novo monta o cliente.
func Novo(opcoes ...Opcao) *Cliente {
	c := &Cliente{
		auth: BaseAutorizacaoPadrao, api: BaseAPIPadrao,
		http:   &http.Client{Timeout: 15 * time.Second},
		limite: rate.NewLimiter(rate.Limit(5), 10),
	}
	for _, o := range opcoes {
		o(c)
	}
	return c
}

// URLDeAutorizacao é a tela da OLX em que o vendedor autoriza o app.
func (c *Cliente) URLDeAutorizacao(app App, retorno, estado string) string {
	q := url.Values{}
	q.Set("response_type", "code")
	q.Set("client_id", app.ClientID)
	q.Set("redirect_uri", retorno)
	q.Set("scope", escopos)
	q.Set("state", estado)
	return c.auth + "/oauth?" + q.Encode()
}

// TrocarCodigo troca o código da volta da autorização pelo access token.
func (c *Cliente) TrocarCodigo(ctx context.Context, app App, codigo, retorno string) (string, error) {
	f := url.Values{}
	f.Set("code", codigo)
	f.Set("client_id", app.ClientID)
	f.Set("client_secret", app.Segredo)
	f.Set("redirect_uri", retorno)
	f.Set("grant_type", "authorization_code")
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.auth+"/oauth/token", strings.NewReader(f.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	var t struct {
		AccessToken string `json:"access_token"`
		TokenType   string `json:"token_type"`
	}
	if err := c.fazer(req, &t); err != nil {
		return "", err
	}
	if t.AccessToken == "" {
		return "", errors.New("a OLX não devolveu o token de acesso")
	}
	return t.AccessToken, nil
}

// Usuario lê o nome e o e-mail do vendedor dono do token. Este endpoint quer
// o token no corpo, não no cabeçalho.
func (c *Cliente) Usuario(ctx context.Context, token string) (Usuario, error) {
	var u Usuario
	err := c.chamar(ctx, http.MethodPost, "/oauth_api/basic_user_info", "", map[string]string{"access_token": token}, &u)
	return u, err
}

// AtivarChat cadastra (ou troca) a URL que recebe as mensagens do chat do
// vendedor. É uma por vendedor.
func (c *Cliente) AtivarChat(ctx context.Context, token, destino string) error {
	return c.chamar(ctx, http.MethodPost, "/autoservice/v1/chat", token, map[string]string{"webhook": destino}, nil)
}

// DesativarChat tira a URL do chat. A OLX responde 400 quando não havia
// cadastro — para quem desfaz, é o mesmo que ter desfeito.
func (c *Cliente) DesativarChat(ctx context.Context, token string) error {
	err := c.chamar(ctx, http.MethodDelete, "/autoservice/v1/chat", token, nil, nil)
	var e *Erro
	if errors.As(err, &e) && e.Status == http.StatusBadRequest {
		return fmt.Errorf("%w: %w", ErrNaoEncontrado, e)
	}
	return err
}

// cadastro é a resposta dos cadastros de lead e de notificação.
type cadastro struct {
	ID string `json:"id"`
}

// CadastrarLeads cadastra a URL que recebe os leads do vendedor, com o token
// que a OLX devolve no Authorization de cada lead. Devolve o id do cadastro.
func (c *Cliente) CadastrarLeads(ctx context.Context, token, destino, chave string) (string, error) {
	var r cadastro
	if err := c.chamar(ctx, http.MethodPost, "/autoservice/v1/lead", token, map[string]string{"url": destino, "token": chave}, &r); err != nil {
		return "", err
	}
	if r.ID == "" {
		return "", errors.New("a OLX aceitou o cadastro dos leads mas não devolveu o id")
	}
	return r.ID, nil
}

// ConsultarLeads confere se o cadastro dos leads ainda existe na OLX
// (ErrNaoEncontrado quando não).
func (c *Cliente) ConsultarLeads(ctx context.Context, token, id string) error {
	return c.chamar(ctx, http.MethodGet, "/autoservice/v1/lead/"+url.PathEscape(id), token, nil, nil)
}

// RemoverLeads desfaz o cadastro dos leads.
func (c *Cliente) RemoverLeads(ctx context.Context, token, id string) error {
	return c.chamar(ctx, http.MethodDelete, "/autoservice/v1/lead/"+url.PathEscape(id), token, nil, nil)
}

// CadastrarAvisosDeAnuncio cadastra a URL que recebe as mudanças de status
// dos anúncios importados (AD_STATUS, em beta na OLX).
func (c *Cliente) CadastrarAvisosDeAnuncio(ctx context.Context, token, destino, chave string) (string, error) {
	var r cadastro
	if err := c.chamar(ctx, http.MethodPost, "/autoservice/v1/notification", token, map[string]string{
		"method": "POST", "url": destino, "media_type": "application/json", "token": chave,
	}, &r); err != nil {
		return "", err
	}
	if r.ID == "" {
		return "", errors.New("a OLX aceitou o cadastro dos avisos de anúncio mas não devolveu o id")
	}
	return r.ID, nil
}

// ConsultarAvisosDeAnuncio confere se o cadastro dos avisos ainda existe.
func (c *Cliente) ConsultarAvisosDeAnuncio(ctx context.Context, token, id string) error {
	return c.chamar(ctx, http.MethodGet, "/autoservice/v1/notification/"+url.PathEscape(id), token, nil, nil)
}

// RemoverAvisosDeAnuncio desfaz o cadastro dos avisos de anúncio.
func (c *Cliente) RemoverAvisosDeAnuncio(ctx context.Context, token, id string) error {
	return c.chamar(ctx, http.MethodDelete, "/autoservice/v1/notification/"+url.PathEscape(id), token, nil, nil)
}

// chamar faz uma chamada à API com corpo JSON (ou sem corpo) e o token no
// Authorization (quando há).
func (c *Cliente) chamar(ctx context.Context, metodo, caminho, token string, corpo, destino any) error {
	if err := c.limite.Wait(ctx); err != nil {
		return err
	}
	var leitor io.Reader
	if corpo != nil {
		b, err := json.Marshal(corpo)
		if err != nil {
			return err
		}
		leitor = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, metodo, c.api+caminho, leitor)
	if err != nil {
		return err
	}
	if corpo != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	return c.fazer(req, destino)
}

func (c *Cliente) fazer(req *http.Request, destino any) error {
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "KommoHub/2 (integracao-olx)")
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("falando com a OLX: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	corpo, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return fmt.Errorf("lendo a resposta da OLX: %w", err)
	}
	switch {
	case resp.StatusCode == http.StatusTooManyRequests:
		if s, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil && s > 0 {
			return fmt.Errorf("%w (espere %ds)", ErrLimite, s)
		}
		return ErrLimite
	case resp.StatusCode >= 400:
		e := &Erro{Status: resp.StatusCode}
		_ = json.Unmarshal(corpo, e)
		switch {
		case resp.StatusCode == http.StatusUnauthorized && req.URL.Path != "/oauth/token":
			return fmt.Errorf("%w: %w", ErrTokenInvalido, e)
		case resp.StatusCode == http.StatusNotFound:
			return fmt.Errorf("%w: %w", ErrNaoEncontrado, e)
		}
		return e
	}
	if destino == nil || len(bytes.TrimSpace(corpo)) == 0 {
		return nil
	}
	if err := json.Unmarshal(corpo, destino); err != nil {
		return fmt.Errorf("resposta ilegível da OLX: %w", err)
	}
	return nil
}
