// Package kommo implementa a porta account.KommoClient contra a API v4 do Kommo.
//
// Três decisões deste arquivo respondem a dor observada na v1 e explicam quase
// todo o código que segue:
//
// O balde de tokens é consultado antes de cada requisição, retentativa inclusa.
// O Kommo aceita algo perto de 7 req/s por conta, e a v1 tratava o 429 como
// erro genérico — o que fazia o worker retentar em rajada e prolongar o bloqueio
// em vez de sair dele.
//
// O status HTTP vira erro nomeado do domínio. Quem chama decide o que fazer por
// errors.Is, e não relendo mensagem de erro: 401 vira notificação para o cliente
// reconectar a conta, 5xx vira retentativa, 404 vira "sumiu do CRM".
//
// Só 429 e indisponibilidade são retentados. Retentar 401 ou um 4xx de validação
// não muda o resultado e ainda gasta o limite que as escritas do agente precisam.
package kommo

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"golang.org/x/time/rate"

	"github.com/agenciabs7/kommohub/internal/domain/account"
	"github.com/agenciabs7/kommohub/internal/platform/ratelimit"
)

const (
	// A importação inicial de campos de uma conta cheia passa de dez segundos com
	// facilidade. Trinta é folga suficiente sem deixar um worker preso.
	timeoutRequisicao = 30 * time.Second

	// Máximo que o Kommo aceita em qualquer coleção paginada.
	limitePagina = 250

	// A busca alimenta um seletor do painel: 50 cabe na tela sem obrigar o
	// usuário a paginar para achar o lead que ele acabou de citar.
	limiteBusca = 50

	// Trava contra um `_links.next` que nunca acaba. 200 páginas de 250 itens é
	// mais do que qualquer conta real tem de metadados.
	paginasMax = 200

	tentativasMax = 4
	esperaMax     = 5 * time.Second
	// Retry-After pode vir alto num incidente; acima disso é melhor devolver o
	// erro e deixar a fila reagendar o job do que segurar o worker.
	esperaMaxSugerida = 30 * time.Second
)

// Client fala com a API v4 do Kommo de uma conta.
type Client struct {
	subdominio string
	base       string
	token      string

	http    *http.Client
	limiter *ratelimit.Limiter
	// local é a rede quando NÃO há Redis — que é o caso de produção hoje. Sem
	// ele, ratelimit.Limiter.Wait devolve nil na hora e nada segura a vazão
	// contra o Kommo, que corta em torno de 7 req/s por conta. Um balde em
	// memória por cliente basta porque o cliente é criado por conta.
	local *rate.Limiter
	// A chave carrega o id da conta porque o limite do Kommo é por conta e não
	// por processo: dois workers atendendo a mesma conta dividem o mesmo balde.
	chaveLimite string
	log         *slog.Logger

	// Configuráveis só de dentro do pacote, para o teste não gastar segundos
	// reais esperando backoff.
	esperaBase time.Duration

	nomes cacheNomes
}

var _ account.KommoClient = (*Client)(nil)

// Opcao ajusta o cliente na criação. Existe para o override de base URL, usado
// em staging e na varredura de simulação (apontar para um Kommo de mentira).
type Opcao func(*Client)

// ComBase troca a URL base — normalmente derivada do subdomínio. Vazio não muda
// nada, então passar sempre é seguro.
func ComBase(url string) Opcao {
	return func(c *Client) {
		if u := strings.TrimRight(strings.TrimSpace(url), "/"); u != "" {
			c.base = u
		}
	}
}

// New monta o cliente de uma conta. O contaID entra na chave do rate limit.
func New(subdominio, token string, limiter *ratelimit.Limiter, contaID string, log *slog.Logger, opts ...Opcao) *Client {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}

	c := &Client{
		subdominio: subdominio,
		base:       fmt.Sprintf("https://%s.kommo.com/api/v4", subdominio),
		token:      token,
		http:       &http.Client{Timeout: timeoutRequisicao},
		limiter:    limiter,
		// Mesma taxa da regra distribuída (5/s com rajada de 10), para os dois
		// caminhos se comportarem igual.
		local:       rate.NewLimiter(rate.Limit(ratelimit.KommoPorConta.Rate), int(ratelimit.KommoPorConta.Burst)),
		chaveLimite: "kommo:" + contaID,
		log:         log.With("adapter", "kommo", "conta", contaID),
		esperaBase:  250 * time.Millisecond,
	}
	for _, o := range opts {
		o(c)
	}
	return c
}

// ---------------------------------------------------------------- transporte

// executar faz a requisição, mapeia o status para os erros do domínio e decodifica
// o corpo em destino. Um destino nil descarta a resposta.
// aguardarVaga segura a requisição até haver token no balde.
//
// Com Redis, o balde é distribuído (várias tasks dividem a mesma cota). Sem
// Redis — o caso de produção hoje —, Limiter.Wait devolve nil na hora e NADA
// segura a vazão contra o Kommo, que corta em torno de 7 req/s por conta. O
// balde em memória não coordena entre tasks, mas é muito melhor que nada: uma
// varredura de 160 conversas dispara centenas de requisições em rajada.
func (c *Client) aguardarVaga(ctx context.Context) error {
	if c.limiter != nil {
		if err := c.limiter.Wait(ctx, c.chaveLimite, ratelimit.KommoPorConta); err != nil {
			return fmt.Errorf("aguardando vaga no limite de requisições do Kommo: %w", err)
		}
		return nil
	}
	if c.local == nil {
		return nil
	}
	if err := c.local.Wait(ctx); err != nil {
		return fmt.Errorf("aguardando vaga no limite de requisições do Kommo: %w", err)
	}
	return nil
}

func (c *Client) executar(ctx context.Context, metodo, caminho string, corpo, destino any) error {
	var payload []byte
	if corpo != nil {
		var err error
		// Serializa uma vez só: o corpo precisa ser relido a cada retentativa, e
		// um io.Reader já consumido produziria um PATCH vazio na segunda volta.
		payload, err = json.Marshal(corpo)
		if err != nil {
			return fmt.Errorf("montando o corpo de %s %s: %w", metodo, caminho, err)
		}
	}

	var (
		ultimo   error
		sugerida time.Duration
	)

	for tentativa := 0; tentativa < tentativasMax; tentativa++ {
		if tentativa > 0 {
			if err := c.aguardar(ctx, c.backoff(tentativa, sugerida)); err != nil {
				return err
			}
		}

		if err := c.aguardarVaga(ctx); err != nil {
			return err
		}

		bruto, status, retry, err := c.enviar(ctx, metodo, caminho, payload)
		if err == nil {
			// 204 e corpo vazio são o jeito do Kommo dizer "nenhum resultado".
			// Sem esta saída, o unmarshal quebraria numa lista legitimamente vazia.
			if status == http.StatusNoContent || len(bytes.TrimSpace(bruto)) == 0 || destino == nil {
				return nil
			}
			if err := json.Unmarshal(bruto, destino); err != nil {
				return fmt.Errorf("o Kommo respondeu %s %s num formato que não sabemos ler: %w", metodo, caminho, err)
			}
			return nil
		}

		if !recuperavel(err) {
			return err
		}
		// Criação de lead NÃO retenta em indisponibilidade: um POST /leads/complex
		// que o Kommo PROCESSOU mas cuja resposta caiu no caminho (timeout, 5xx de
		// borda) já criou o card — reenviar cria a cópia gêmea de id vizinho que a
		// varredura mediu aos montes. 429 segue retentável: o limite barra ANTES de
		// processar. Melhor uma conversa nascer sem vínculo (a varredura reancora)
		// que dois cards no funil do cliente.
		if metodo == http.MethodPost && strings.HasPrefix(caminho, "/leads/complex") &&
			errors.Is(err, account.ErrIndisponivel) {
			return err
		}

		ultimo, sugerida = err, retry
		c.log.WarnContext(ctx, "chamada ao Kommo falhou, vai retentar",
			"metodo", metodo, "caminho", caminho, "tentativa", tentativa+1, "erro", err)
	}

	return fmt.Errorf("%s %s continuou falhando depois de %d tentativas: %w", metodo, caminho, tentativasMax, ultimo)
}

// enviar faz uma única viagem. Devolve o corpo cru, o status, o Retry-After
// sugerido pelo servidor e o erro já mapeado.
func (c *Client) enviar(ctx context.Context, metodo, caminho string, payload []byte) ([]byte, int, time.Duration, error) {
	var leitor io.Reader
	if payload != nil {
		leitor = bytes.NewReader(payload)
	}

	req, err := http.NewRequestWithContext(ctx, metodo, c.base+caminho, leitor)
	if err != nil {
		return nil, 0, 0, fmt.Errorf("montando a requisição %s %s: %w", metodo, caminho, err)
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Accept", "application/json")
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := c.http.Do(req)
	if err != nil {
		// Contexto cancelado é decisão nossa, não indisponibilidade do Kommo.
		// Marcar como recuperável faria o worker retentar durante o desligamento.
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, 0, 0, ctxErr
		}
		// %v e não %w de propósito: a cadeia expõe só a sentinela, como sempre
		// expôs. Com %w o erro de transporte também responderia a errors.Is — e
		// o timeout do cliente HTTP carrega context.DeadlineExceeded, que faria o
		// Kommo fora do ar parecer cancelamento nosso.
		return nil, 0, 0, fmt.Errorf("%w: %v", account.ErrIndisponivel, err) //nolint:errorlint // ver acima
	}
	defer func() { _ = resp.Body.Close() }()

	bruto, lerErr := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if lerErr != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, resp.StatusCode, 0, ctxErr
		}
		return nil, resp.StatusCode, 0, fmt.Errorf("%w: a resposta foi interrompida: %v", account.ErrIndisponivel, lerErr) //nolint:errorlint // só a sentinela na cadeia, como acima
	}

	retry := retryAfter(resp.Header.Get("Retry-After"))

	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return bruto, resp.StatusCode, retry, nil
	}
	return nil, resp.StatusCode, retry, erroDeStatus(metodo, caminho, resp.StatusCode, bruto)
}

func erroDeStatus(metodo, caminho string, status int, corpo []byte) error {
	switch {
	case status == http.StatusUnauthorized:
		return fmt.Errorf("%w: reconecte a conta em Configurações › Kommo para voltar a sincronizar", account.ErrTokenRecusado)

	case status == http.StatusForbidden:
		// 403 é permissão do usuário dono do token, não token inválido. Retentar
		// não resolve e reconectar também não — alguém precisa liberar no Kommo.
		return fmt.Errorf("%w para %s %s; libere o acesso de administrador para esse usuário no Kommo", account.ErrSemPermissaoKommo, metodo, caminho)

	case status == http.StatusNotFound:
		return fmt.Errorf("%w: %s %s", account.ErrNaoEncontrado, metodo, caminho)

	case status == http.StatusTooManyRequests:
		return fmt.Errorf("%w: %s %s", account.ErrLimiteExcedido, metodo, caminho)

	case status >= 500:
		return fmt.Errorf("%w: respondeu HTTP %d em %s %s", account.ErrIndisponivel, status, metodo, caminho)

	default:
		return fmt.Errorf("%w %s %s (HTTP %d): %s — confira os dados enviados antes de tentar de novo",
			account.ErrDadosRecusados, metodo, caminho, status, detalhe(corpo))
	}
}

func recuperavel(err error) bool {
	return errors.Is(err, account.ErrIndisponivel) || errors.Is(err, account.ErrLimiteExcedido)
}

// backoff cresce exponencialmente com jitter. Sem o jitter, os workers que
// tomaram 429 no mesmo instante voltam no mesmo instante e tomam de novo.
func (c *Client) backoff(tentativa int, sugerida time.Duration) time.Duration {
	if sugerida > 0 {
		return min(sugerida, esperaMaxSugerida)
	}

	espera := min(c.esperaBase<<uint(tentativa-1), esperaMax)
	metade := espera / 2
	if metade <= 0 {
		return espera
	}
	return metade + time.Duration(rand.Int64N(int64(metade)+1))
}

func (c *Client) aguardar(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return nil
	}
	t := time.NewTimer(d)
	defer t.Stop()

	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// retryAfter lê o cabeçalho nos dois formatos que a RFC permite: segundos ou data.
func retryAfter(v string) time.Duration {
	v = strings.TrimSpace(v)
	if v == "" {
		return 0
	}
	if segundos, err := strconv.Atoi(v); err == nil {
		if segundos <= 0 {
			return 0
		}
		return time.Duration(segundos) * time.Second
	}
	if quando, err := http.ParseTime(v); err == nil {
		if d := time.Until(quando); d > 0 {
			return d
		}
	}
	return 0
}

// detalhe recorta o corpo de erro para caber numa linha de log sem despejar a
// resposta inteira do Kommo dentro da mensagem que o usuário vai ler.
func detalhe(corpo []byte) string {
	texto := strings.Join(strings.Fields(string(corpo)), " ")
	if texto == "" {
		return "sem detalhes"
	}
	if len(texto) > 300 {
		return texto[:300] + "…"
	}
	return texto
}

// ---------------------------------------------------------------- HAL

type ligacao struct {
	Href string `json:"href"`
}

type ligacoes struct {
	Next *ligacao `json:"next"`
}

// colecao é o envelope HAL do Kommo. O `_embedded` fica cru porque a chave muda
// por endpoint (pipelines, statuses, custom_fields, tags, leads, contacts) e
// escrever um tipo por chave só multiplicaria o mesmo código.
type colecao struct {
	Pagina   int                        `json:"_page"`
	Links    ligacoes                   `json:"_links"`
	Embedded map[string]json.RawMessage `json:"_embedded"`
}

func (c colecao) itens(chave string, destino any) error {
	bruto, ok := c.Embedded[chave]
	if !ok || len(bruto) == 0 || string(bruto) == "null" {
		return nil
	}
	if err := json.Unmarshal(bruto, destino); err != nil {
		return fmt.Errorf("lendo a coleção %q devolvida pelo Kommo: %w", chave, err)
	}
	return nil
}

// temMais é a definição de "existe próxima página" no Kommo: a presença de
// `_links.next`. Contar itens contra o limite erra na página exatamente cheia.
func (c colecao) temMais() bool {
	return c.Links.Next != nil && c.Links.Next.Href != ""
}

// listarPagina busca uma única página de uma coleção HAL.
func listarPagina[T any](ctx context.Context, c *Client, caminho, chave string, q url.Values) ([]T, bool, error) {
	var resp colecao
	if err := c.executar(ctx, http.MethodGet, comQuery(caminho, q), nil, &resp); err != nil {
		return nil, false, err
	}

	var itens []T
	if err := resp.itens(chave, &itens); err != nil {
		return nil, false, err
	}
	return itens, resp.temMais(), nil
}

// listarTudo percorre a coleção do começo ao fim. Metadados (funis, campos, tags)
// são poucos e precisam vir inteiros; paginá-los para fora seria empurrar a
// montagem da lista para cada chamador.
func listarTudo[T any](ctx context.Context, c *Client, caminho, chave string, q url.Values) ([]T, error) {
	if q == nil {
		q = url.Values{}
	}
	q.Set("limit", strconv.Itoa(limitePagina))

	var todos []T
	for pagina := 1; pagina <= paginasMax; pagina++ {
		q.Set("page", strconv.Itoa(pagina))

		lote, temMais, err := listarPagina[T](ctx, c, caminho, chave, q)
		if err != nil {
			return nil, err
		}
		todos = append(todos, lote...)

		if !temMais {
			break
		}
	}
	return todos, nil
}

func comQuery(caminho string, q url.Values) string {
	if len(q) == 0 {
		return caminho
	}
	return caminho + "?" + q.Encode()
}

func ptr[T any](v T) *T { return &v }
