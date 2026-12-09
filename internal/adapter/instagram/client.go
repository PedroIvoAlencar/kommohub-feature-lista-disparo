// Package instagram fala com a API oficial do Instagram ("Instagram API with
// Instagram Login"): o OAuth do app da Meta do próprio cliente, o envio pelo
// Direct e a leitura dos webhooks.
//
// Três hosts, porque a Meta os separa: www.instagram.com (a tela em que o
// cliente autoriza), api.instagram.com (a troca do código) e
// graph.instagram.com (todo o resto). ComBase aponta os três para um servidor
// só — é assim que os testes falam com um Instagram falso sem tocar em nada
// aqui dentro.
package instagram

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/agenciabs7/kommohub/internal/domain/conversation"
)

// versao é a da Graph API nos exemplos da documentação que o código segue.
const versao = "v25.0"

var _ conversation.InstagramProvider = (*Cliente)(nil)

// Cliente é o adapter da porta InstagramProvider.
type Cliente struct {
	http        *http.Client
	midia       *http.Client
	autorizacao string
	oauth       string
	graph       string
	log         *slog.Logger
}

// Opcao ajusta o cliente.
type Opcao func(*Cliente)

// ComBase aponta os três hosts da Meta para um endereço só (testes).
func ComBase(base string) Opcao {
	base = strings.TrimRight(base, "/")
	return func(c *Cliente) {
		c.autorizacao = base + "/oauth/authorize"
		c.oauth = base + "/oauth/access_token"
		c.graph = base
	}
}

func New(log *slog.Logger, opcoes ...Opcao) *Cliente {
	c := &Cliente{
		http: &http.Client{Timeout: 20 * time.Second},
		// O envio de anexo espera a Meta BAIXAR o arquivo antes de responder:
		// vídeo de 16 MB passa dos 20 s de uma chamada comum.
		midia:       &http.Client{Timeout: 60 * time.Second},
		autorizacao: "https://www.instagram.com/oauth/authorize",
		oauth:       "https://api.instagram.com/oauth/access_token",
		graph:       "https://graph.instagram.com",
		log:         log,
	}
	for _, o := range opcoes {
		o(c)
	}
	return c
}

// erroDaMeta é o corpo de erro da Graph API.
type erroDaMeta struct {
	Erro struct {
		Mensagem  string `json:"message"`
		Tipo      string `json:"type"`
		Codigo    int    `json:"code"`
		Subcodigo int    `json:"error_subcode"`
	} `json:"error"`
}

// Códigos da Graph API que o resto do código trata de jeitos diferentes.
const (
	codigoTokenInvalido = 190
	// codigoPermissao com o subcódigo da janela: a mensagem saiu fora das 24
	// horas (ou dos 7 dias da resposta humana).
	codigoPermissao       = 10
	subcodigoForaDaJanela = 2534022
)

// codigosDeLimite são os de "desacelere" da Graph API.
var codigosDeLimite = map[int]bool{4: true, 17: true, 32: true, 613: true}

// traduzirErro vira o erro da Meta num erro do domínio, com a frase dela junto
// — é ela que diz ao operador o que aconteceu de fato.
func traduzirErro(status int, corpo []byte) error {
	var e erroDaMeta
	_ = json.Unmarshal(corpo, &e)
	msg := strings.TrimSpace(e.Erro.Mensagem)
	if msg == "" {
		msg = fmt.Sprintf("HTTP %d", status)
	}
	switch {
	case e.Erro.Codigo == codigoTokenInvalido:
		return fmt.Errorf("%w: o token do Instagram não vale mais — reconecte a conta (%s)", conversation.ErrCanalDesconectado, msg)
	case e.Erro.Codigo == codigoPermissao && e.Erro.Subcodigo == subcodigoForaDaJanela:
		return fmt.Errorf("%w: %s", conversation.ErrForaDaJanela, msg)
	case codigosDeLimite[e.Erro.Codigo] || status == http.StatusTooManyRequests:
		return fmt.Errorf("%w: %s", conversation.ErrLimiteDeEnvio, msg)
	}
	return fmt.Errorf("instagram: %s", msg)
}

// chamar faz a requisição e decodifica a resposta em destino.
func (c *Cliente) chamar(ctx context.Context, metodo, endereco, token string, corpo any, destino any) error {
	return c.chamarCom(ctx, c.http, metodo, endereco, token, corpo, destino)
}

func (c *Cliente) chamarCom(ctx context.Context, cli *http.Client, metodo, endereco, token string, corpo any, destino any) error {
	var leitor io.Reader
	contentType := ""
	switch v := corpo.(type) {
	case nil:
	case url.Values:
		leitor = strings.NewReader(v.Encode())
		contentType = "application/x-www-form-urlencoded"
	default:
		b, err := json.Marshal(v)
		if err != nil {
			return err
		}
		leitor = bytes.NewReader(b)
		contentType = "application/json"
	}
	req, err := http.NewRequestWithContext(ctx, metodo, endereco, leitor)
	if err != nil {
		return err
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := cli.Do(req)
	if err != nil {
		return fmt.Errorf("instagram: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return fmt.Errorf("instagram: lendo a resposta: %w", err)
	}
	if resp.StatusCode >= 300 {
		return traduzirErro(resp.StatusCode, b)
	}
	if destino == nil {
		return nil
	}
	if err := json.Unmarshal(b, destino); err != nil {
		return fmt.Errorf("instagram: resposta inesperada: %w", err)
	}
	return nil
}

func (c *Cliente) urlGraph(caminho string, consulta url.Values) string {
	u := c.graph + "/" + versao + caminho
	if len(consulta) > 0 {
		u += "?" + consulta.Encode()
	}
	return u
}

// errSemID: a Meta aceitou mas não devolveu o id — sem ele não há como casar o
// eco nem deduplicar.
var errSemID = errors.New("instagram: a Meta não devolveu o id da mensagem")
