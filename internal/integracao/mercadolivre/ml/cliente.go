// Package ml fala com a API do Mercado Livre. Não guarda tokens nem decide
// nada: recebe o token de quem chama e devolve o que a API respondeu, com os
// erros traduzidos para o que o serviço precisa distinguir.
package ml

import (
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

// Endereços de produção. A autorização do vendedor é no site do Brasil; a API
// é a mesma para todos os sites.
const (
	BaseAPIPadrao         = "https://api.mercadolibre.com"
	BaseAutorizacaoPadrao = "https://auth.mercadolivre.com.br"
)

// ErrAutorizacaoRevogada: o Mercado Livre não aceita mais o refresh token (ou
// o código) — o vendedor revogou, trocou a senha, ou o token rodou e o novo se
// perdeu. Só reconectando.
var ErrAutorizacaoRevogada = errors.New("o Mercado Livre não aceitou mais a autorização desta conta")

// ErrTokenInvalido: o access token foi recusado (401). Renovar costuma
// resolver.
var ErrTokenInvalido = errors.New("o Mercado Livre recusou o token de acesso")

// ErrNaoEncontrado: o recurso não existe (ou não é deste vendedor).
var ErrNaoEncontrado = errors.New("o recurso não existe no Mercado Livre")

// ErrLimite: o Mercado Livre pediu para esperar (429).
var ErrLimite = errors.New("limite de requisições do Mercado Livre")

// Erro é uma recusa da API com o corpo dela, para o log e para a tela.
type Erro struct {
	Status   int
	Codigo   string `json:"error"`
	Mensagem string `json:"message"`
}

func (e *Erro) Error() string {
	return fmt.Sprintf("Mercado Livre respondeu %d: %s %s", e.Status, e.Codigo, e.Mensagem)
}

// Cliente é seguro para uso concorrente.
type Cliente struct {
	api, auth string
	http      *http.Client
	// O Mercado Livre limita por app (cerca de 500 por minuto para leitura e
	// 500 para escrita). Uma instalação tem um processo por integração, então
	// o limite local é suficiente; 429 mesmo assim é tratado como espera.
	leitura, escrita *rate.Limiter
}

// Opcao muda o cliente — nos testes, para apontar para um servidor falso.
type Opcao func(*Cliente)

// ComBase aponta a API e a tela de autorização para outro endereço.
func ComBase(api, autorizacao string) Opcao {
	return func(c *Cliente) {
		c.api = strings.TrimRight(api, "/")
		c.auth = strings.TrimRight(autorizacao, "/")
	}
}

// Novo monta o cliente de produção.
func Novo(opcoes ...Opcao) *Cliente {
	c := &Cliente{
		api: BaseAPIPadrao, auth: BaseAutorizacaoPadrao,
		http:    &http.Client{Timeout: 20 * time.Second},
		leitura: rate.NewLimiter(rate.Limit(8), 20),
		escrita: rate.NewLimiter(rate.Limit(8), 20),
	}
	for _, o := range opcoes {
		o(c)
	}
	return c
}

// App são as credenciais do app da conta no DevCenter.
type App struct {
	ClientID string
	Segredo  string
}

// Tokens é o que a autorização e a renovação devolvem.
type Tokens struct {
	Access   string
	Refresh  string
	ExpiraEm time.Time
	UserID   int64
}

// URLDeAutorizacao é a tela em que o vendedor autoriza o app. O desafio é o
// do PKCE (S256): quem não tem o verificador não troca o código.
func (c *Cliente) URLDeAutorizacao(app App, retorno, estado, desafio string) string {
	q := url.Values{}
	q.Set("response_type", "code")
	q.Set("client_id", app.ClientID)
	q.Set("redirect_uri", retorno)
	q.Set("state", estado)
	q.Set("code_challenge", desafio)
	q.Set("code_challenge_method", "S256")
	return c.auth + "/authorization?" + q.Encode()
}

type respostaDeToken struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	ExpiresIn    int64  `json:"expires_in"`
	UserID       int64  `json:"user_id"`
}

// TrocarCodigo troca o código da volta da autorização pelos tokens.
func (c *Cliente) TrocarCodigo(ctx context.Context, app App, codigo, verificador, retorno string) (Tokens, error) {
	f := url.Values{}
	f.Set("grant_type", "authorization_code")
	f.Set("client_id", app.ClientID)
	f.Set("client_secret", app.Segredo)
	f.Set("code", codigo)
	f.Set("redirect_uri", retorno)
	f.Set("code_verifier", verificador)
	return c.pedirToken(ctx, f)
}

// Renovar troca o refresh token por um par novo. O refresh token velho deixa
// de valer: quem chama TEM de gravar o novo antes de qualquer outra coisa.
func (c *Cliente) Renovar(ctx context.Context, app App, refresh string) (Tokens, error) {
	f := url.Values{}
	f.Set("grant_type", "refresh_token")
	f.Set("client_id", app.ClientID)
	f.Set("client_secret", app.Segredo)
	f.Set("refresh_token", refresh)
	return c.pedirToken(ctx, f)
}

func (c *Cliente) pedirToken(ctx context.Context, f url.Values) (Tokens, error) {
	if err := c.escrita.Wait(ctx); err != nil {
		return Tokens{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.api+"/oauth/token", strings.NewReader(f.Encode()))
	if err != nil {
		return Tokens{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	var r respostaDeToken
	if err := c.fazer(req, &r); err != nil {
		var e *Erro
		// invalid_grant (código ou refresh que não valem mais) e
		// invalid_client (segredo trocado no DevCenter) só se resolvem
		// reconectando.
		if errors.As(err, &e) && (e.Codigo == "invalid_grant" || e.Codigo == "invalid_client" || e.Status == http.StatusUnauthorized) {
			return Tokens{}, fmt.Errorf("%w (%s)", ErrAutorizacaoRevogada, e.Codigo)
		}
		return Tokens{}, err
	}
	if r.AccessToken == "" {
		return Tokens{}, errors.New("o Mercado Livre não devolveu o token de acesso")
	}
	validade := time.Duration(r.ExpiresIn) * time.Second
	if validade <= 0 {
		validade = time.Hour // sem prazo informado, renova cedo
	}
	return Tokens{Access: r.AccessToken, Refresh: r.RefreshToken, ExpiraEm: time.Now().Add(validade), UserID: r.UserID}, nil
}

// Usuario é a conta do vendedor.
type Usuario struct {
	ID        int64  `json:"id"`
	Nickname  string `json:"nickname"`
	FirstName string `json:"first_name"`
	LastName  string `json:"last_name"`
}

// Nome é o nome de exibição do vendedor.
func (u Usuario) Nome() string {
	return strings.TrimSpace(u.FirstName + " " + u.LastName)
}

// Eu lê a conta dona do token.
func (c *Cliente) Eu(ctx context.Context, token string) (Usuario, error) {
	var u Usuario
	err := c.Obter(ctx, token, "/users/me", &u)
	return u, err
}

// Obter faz um GET autenticado e decodifica a resposta.
func (c *Cliente) Obter(ctx context.Context, token, caminho string, destino any) error {
	if err := c.leitura.Wait(ctx); err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.api+caminho, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")
	return c.fazer(req, destino)
}

// Enviar faz um POST autenticado com corpo JSON.
func (c *Cliente) Enviar(ctx context.Context, token, caminho string, corpo, destino any) error {
	if err := c.escrita.Wait(ctx); err != nil {
		return err
	}
	b, err := json.Marshal(corpo)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.api+caminho, strings.NewReader(string(b)))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	return c.fazer(req, destino)
}

func (c *Cliente) fazer(req *http.Request, destino any) error {
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("falando com o Mercado Livre: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	corpo, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return fmt.Errorf("lendo a resposta do Mercado Livre: %w", err)
	}
	switch {
	case resp.StatusCode == http.StatusTooManyRequests:
		espera := resp.Header.Get("Retry-After")
		if s, err := strconv.Atoi(espera); err == nil && s > 0 {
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
	if destino == nil || len(corpo) == 0 {
		return nil
	}
	if err := json.Unmarshal(corpo, destino); err != nil {
		return fmt.Errorf("resposta ilegível do Mercado Livre: %w", err)
	}
	return nil
}
