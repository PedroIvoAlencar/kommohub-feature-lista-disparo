package kommo

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"sync"
	"time"

	"github.com/agenciabs7/kommohub/internal/domain/account"
)

// Estruturas cruas do Kommo. Ficam aqui, não no domínio, porque são o formato de
// um fornecedor específico — é essa fronteira que mantém o CRM trocável.

type funilKommo struct {
	ID       int64  `json:"id"`
	Nome     string `json:"name"`
	Ordem    int    `json:"sort"`
	Embedded struct {
		Etapas []etapaKommo `json:"statuses"`
	} `json:"_embedded"`
}

type etapaKommo struct {
	ID      int64  `json:"id"`
	Nome    string `json:"name"`
	Ordem   int    `json:"sort"`
	Cor     string `json:"color"`
	FunilID int64  `json:"pipeline_id"`
}

type campoKommo struct {
	ID          int64  `json:"id"`
	Nome        string `json:"name"`
	Tipo        string `json:"type"`
	Ordem       int    `json:"sort"`
	Obrigatorio bool   `json:"is_required"`
}

type tagKommo struct {
	ID   int64  `json:"id"`
	Nome string `json:"name"`
}

// ---------------------------------------------------------------- teste de conexão

type contaKommo struct {
	Nome       string `json:"name"`
	Subdominio string `json:"subdomain"`
}

type totalKommo struct {
	Total int `json:"_total_items"`
}

// Testar valida o token e monta o retrato que o wizard mostra.
//
// São três chamadas porque o Kommo não junta esses números num lugar só:
// /account não conta usuários nem leads, e cada coleção só informa o próprio
// total. O custo é aceitável — isso roda uma vez por conexão, não por job.
func (c *Client) Testar(ctx context.Context) (account.Retrato, error) {
	var conta contaKommo
	if err := c.executar(ctx, http.MethodGet, "/account", nil, &conta); err != nil {
		return account.Retrato{}, fmt.Errorf("consultando os dados da conta no Kommo: %w", err)
	}

	retrato := account.Retrato{
		Nome:       conta.Nome,
		Subdominio: conta.Subdominio,
	}
	if retrato.Subdominio == "" {
		retrato.Subdominio = c.subdominio
	}

	// Uma página de tamanho 1 já traz o `_total_items`; pedir mais só gastaria
	// banda para jogar fora.
	minima := url.Values{"limit": []string{"1"}}

	var usuarios totalKommo
	if err := c.executar(ctx, http.MethodGet, comQuery("/users", minima), nil, &usuarios); err != nil {
		return account.Retrato{}, fmt.Errorf("contando os usuários da conta no Kommo: %w", err)
	}
	retrato.Usuarios = usuarios.Total

	var leads totalKommo
	if err := c.executar(ctx, http.MethodGet, comQuery("/leads", minima), nil, &leads); err != nil {
		// Uma conta sem nenhum lead responde 204, que já cai no zero. Erro aqui é
		// erro de verdade, mas não invalida a conexão: o token já provou servir.
		if !errors.Is(err, account.ErrNaoEncontrado) {
			return account.Retrato{}, fmt.Errorf("contando os leads da conta no Kommo: %w", err)
		}
	}
	retrato.Leads = leads.Total

	return retrato, nil
}

// ---------------------------------------------------------------- funis

func (c *Client) ListarFunis(ctx context.Context) ([]account.Funil, error) {
	brutos, err := c.funisCrus(ctx)
	if err != nil {
		return nil, err
	}

	funis := make([]account.Funil, 0, len(brutos))
	for _, f := range brutos {
		funis = append(funis, account.Funil{
			ExternoID: ptr(f.ID),
			Nome:      f.Nome,
			Ordem:     f.Ordem,
			SyncState: account.Sincronizado,
		})
	}
	return funis, nil
}

func (c *Client) funisCrus(ctx context.Context) ([]funilKommo, error) {
	funis, err := listarTudo[funilKommo](ctx, c, "/leads/pipelines", "pipelines", nil)
	if err != nil {
		return nil, fmt.Errorf("listando os funis do Kommo: %w", err)
	}
	return funis, nil
}

func (c *Client) CriarFunil(ctx context.Context, nome string) (int64, error) {
	corpo := []map[string]any{{"name": nome}}

	var resp respostaFunis
	if err := c.executar(ctx, http.MethodPost, "/leads/pipelines", corpo, &resp); err != nil {
		return 0, fmt.Errorf("criando o funil %q no Kommo: %w", nome, err)
	}

	id := resp.primeiroID()
	if id == 0 {
		return 0, fmt.Errorf("o Kommo aceitou a criação do funil %q mas não devolveu o id; confira no CRM antes de tentar de novo", nome)
	}

	c.invalidarNomes()
	return id, nil
}

func (c *Client) RenomearFunil(ctx context.Context, externoID int64, nome string) error {
	corpo := map[string]any{"name": nome}

	if err := c.executar(ctx, http.MethodPatch, "/leads/pipelines/"+itoa(externoID), corpo, nil); err != nil {
		return fmt.Errorf("renomeando o funil %d no Kommo: %w", externoID, err)
	}

	c.invalidarNomes()
	return nil
}

// DefinirFunilPrincipal marca o funil como o padrão da conta (is_main). O
// Kommo tira a marca de qualquer outro sozinho — só um funil é principal por
// vez, então não precisa desmarcar nada antes.
func (c *Client) DefinirFunilPrincipal(ctx context.Context, externoID int64) error {
	corpo := map[string]any{"is_main": true}

	if err := c.executar(ctx, http.MethodPatch, "/leads/pipelines/"+itoa(externoID), corpo, nil); err != nil {
		return fmt.Errorf("marcando o funil %d como principal no Kommo: %w", externoID, err)
	}

	c.invalidarNomes()
	return nil
}

func (c *Client) ApagarFunil(ctx context.Context, externoID int64) error {
	if err := c.executar(ctx, http.MethodDelete, "/leads/pipelines/"+itoa(externoID), nil, nil); err != nil {
		return fmt.Errorf("apagando o funil %d no Kommo: %w", externoID, err)
	}

	c.invalidarNomes()
	return nil
}

// respostaFunis cobre as duas formas que o Kommo usa para responder uma criação:
// envelope HAL quando o pedido vai em lote, objeto solto quando vai sozinho.
type respostaFunis struct {
	ID       int64 `json:"id"`
	Embedded struct {
		Funis []funilKommo `json:"pipelines"`
	} `json:"_embedded"`
}

func (r respostaFunis) primeiroID() int64 {
	if len(r.Embedded.Funis) > 0 {
		return r.Embedded.Funis[0].ID
	}
	return r.ID
}

// ---------------------------------------------------------------- etapas

func (c *Client) ListarEtapas(ctx context.Context, funilExternoID int64) ([]account.Etapa, error) {
	caminho := fmt.Sprintf("/leads/pipelines/%d/statuses", funilExternoID)

	brutas, err := listarTudo[etapaKommo](ctx, c, caminho, "statuses", nil)
	if err != nil {
		return nil, fmt.Errorf("listando as etapas do funil %d no Kommo: %w", funilExternoID, err)
	}

	etapas := make([]account.Etapa, 0, len(brutas))
	for _, e := range brutas {
		etapas = append(etapas, account.Etapa{
			ExternoID: ptr(e.ID),
			Nome:      e.Nome,
			Cor:       e.Cor,
			Ordem:     e.Ordem,
			SyncState: account.Sincronizado,
		})
	}
	return etapas, nil
}

func (c *Client) CriarEtapa(ctx context.Context, funilExternoID int64, nome string, ordem int) (int64, error) {
	caminho := fmt.Sprintf("/leads/pipelines/%d/statuses", funilExternoID)
	corpo := []map[string]any{{"name": nome, "sort": ordem}}

	var resp respostaEtapas
	if err := c.executar(ctx, http.MethodPost, caminho, corpo, &resp); err != nil {
		return 0, fmt.Errorf("criando a etapa %q no funil %d do Kommo: %w", nome, funilExternoID, err)
	}

	id := resp.primeiroID()
	if id == 0 {
		return 0, fmt.Errorf("o Kommo aceitou a criação da etapa %q mas não devolveu o id; confira no CRM antes de tentar de novo", nome)
	}

	c.invalidarNomes()
	return id, nil
}

func (c *Client) AtualizarEtapa(ctx context.Context, externoID int64, nome string, ordem int) error {
	funilID, err := c.funilDaEtapa(ctx, externoID)
	if err != nil {
		return err
	}

	caminho := fmt.Sprintf("/leads/pipelines/%d/statuses/%d", funilID, externoID)
	corpo := map[string]any{"name": nome, "sort": ordem}

	if err := c.executar(ctx, http.MethodPatch, caminho, corpo, nil); err != nil {
		return fmt.Errorf("atualizando a etapa %d no Kommo: %w", externoID, err)
	}

	c.invalidarNomes()
	return nil
}

func (c *Client) ApagarEtapa(ctx context.Context, externoID int64) error {
	funilID, err := c.funilDaEtapa(ctx, externoID)
	if err != nil {
		return err
	}

	caminho := fmt.Sprintf("/leads/pipelines/%d/statuses/%d", funilID, externoID)
	if err := c.executar(ctx, http.MethodDelete, caminho, nil, nil); err != nil {
		return fmt.Errorf("apagando a etapa %d no Kommo: %w", externoID, err)
	}

	c.invalidarNomes()
	return nil
}

// funilDaEtapa descobre a que funil uma etapa pertence.
//
// Existe porque as rotas de etapa do Kommo exigem o id do funil no caminho, e a
// porta do domínio entrega só o id da etapa. A listagem de funis já traz as
// etapas embutidas, então é uma chamada só — e ela alimenta o mesmo cache que a
// busca usa para resolver nomes.
func (c *Client) funilDaEtapa(ctx context.Context, etapaExternaID int64) (int64, error) {
	indice, err := c.indiceDeNomes(ctx)
	if err != nil {
		return 0, err
	}

	funilID, ok := indice.funilDaEtapa[etapaExternaID]
	if !ok {
		return 0, fmt.Errorf("%w: a etapa %d não está em nenhum funil do Kommo", account.ErrNaoEncontrado, etapaExternaID)
	}
	return funilID, nil
}

type respostaEtapas struct {
	ID       int64 `json:"id"`
	Embedded struct {
		Etapas []etapaKommo `json:"statuses"`
	} `json:"_embedded"`
}

func (r respostaEtapas) primeiroID() int64 {
	if len(r.Embedded.Etapas) > 0 {
		return r.Embedded.Etapas[0].ID
	}
	return r.ID
}

// ---------------------------------------------------------------- campos

func (c *Client) ListarCampos(ctx context.Context, entidade account.Entidade) ([]account.Campo, error) {
	segmento, err := caminhoEntidade(entidade)
	if err != nil {
		return nil, err
	}

	brutos, err := listarTudo[campoKommo](ctx, c, "/"+segmento+"/custom_fields", "custom_fields", nil)
	if err != nil {
		return nil, fmt.Errorf("listando os campos de %s no Kommo: %w", segmento, err)
	}

	campos := make([]account.Campo, 0, len(brutos))
	for _, campo := range brutos {
		tipo, ok := tipoDoKommo(campo.Tipo)
		if !ok {
			// Campo de arquivo, endereço inteligente e afins não têm representação
			// aqui. Ignorar é melhor que inventar um tipo: um campo com tipo errado
			// seria oferecido à IA para preencher e a escrita falharia no CRM.
			c.log.WarnContext(ctx, "campo do Kommo ignorado por tipo sem equivalente",
				"campo", campo.Nome, "tipo_kommo", campo.Tipo, "entidade", entidade)
			continue
		}

		campos = append(campos, account.Campo{
			ExternoID:   ptr(campo.ID),
			Entidade:    entidade,
			Nome:        campo.Nome,
			Tipo:        tipo,
			Obrigatorio: campo.Obrigatorio,
			SyncState:   account.Sincronizado,
		})
	}
	return campos, nil
}

func (c *Client) CriarCampo(ctx context.Context, entidade account.Entidade, nome string, tipo account.TipoCampo) (int64, error) {
	segmento, err := caminhoEntidade(entidade)
	if err != nil {
		return 0, err
	}
	tipoKommo, err := tipoParaKommo(tipo)
	if err != nil {
		return 0, err
	}

	corpo := []map[string]any{{"name": nome, "type": tipoKommo}}

	var resp respostaCampos
	if err := c.executar(ctx, http.MethodPost, "/"+segmento+"/custom_fields", corpo, &resp); err != nil {
		return 0, fmt.Errorf("criando o campo %q de %s no Kommo: %w", nome, segmento, err)
	}

	id := resp.primeiroID()
	if id == 0 {
		return 0, fmt.Errorf("o Kommo aceitou a criação do campo %q mas não devolveu o id; confira no CRM antes de tentar de novo", nome)
	}
	return id, nil
}

func (c *Client) AtualizarCampo(ctx context.Context, externoID int64, nome string, obrigatorio bool) error {
	segmento, err := c.entidadeDoCampo(ctx, externoID)
	if err != nil {
		return err
	}

	caminho := fmt.Sprintf("/%s/custom_fields/%d", segmento, externoID)
	corpo := map[string]any{"name": nome, "is_required": obrigatorio}

	if err := c.executar(ctx, http.MethodPatch, caminho, corpo, nil); err != nil {
		return fmt.Errorf("atualizando o campo %d no Kommo: %w", externoID, err)
	}
	return nil
}

func (c *Client) ApagarCampo(ctx context.Context, externoID int64) error {
	segmento, err := c.entidadeDoCampo(ctx, externoID)
	if err != nil {
		return err
	}

	caminho := fmt.Sprintf("/%s/custom_fields/%d", segmento, externoID)
	if err := c.executar(ctx, http.MethodDelete, caminho, nil, nil); err != nil {
		return fmt.Errorf("apagando o campo %d no Kommo: %w", externoID, err)
	}
	return nil
}

// entidadeDoCampo descobre se um campo é de lead, contato ou empresa.
//
// As rotas de campo do Kommo são separadas por entidade e a porta do domínio
// entrega só o id. Um GET por entidade resolve, e o 404 é justamente a resposta
// que diz "não é aqui" — por isso ele não pode subir como erro nas primeiras
// tentativas.
func (c *Client) entidadeDoCampo(ctx context.Context, externoID int64) (string, error) {
	for _, entidade := range entidadesConhecidas {
		segmento, err := caminhoEntidade(entidade)
		if err != nil {
			return "", err
		}

		caminho := fmt.Sprintf("/%s/custom_fields/%d", segmento, externoID)
		err = c.executar(ctx, http.MethodGet, caminho, nil, nil)
		switch {
		case err == nil:
			return segmento, nil
		case errors.Is(err, account.ErrNaoEncontrado):
			continue
		default:
			return "", err
		}
	}

	return "", fmt.Errorf("%w: o campo %d não existe em leads, contatos nem empresas do Kommo", account.ErrNaoEncontrado, externoID)
}

type respostaCampos struct {
	ID       int64 `json:"id"`
	Embedded struct {
		Campos []campoKommo `json:"custom_fields"`
	} `json:"_embedded"`
}

func (r respostaCampos) primeiroID() int64 {
	if len(r.Embedded.Campos) > 0 {
		return r.Embedded.Campos[0].ID
	}
	return r.ID
}

// ---------------------------------------------------------------- tags

func (c *Client) ListarTags(ctx context.Context, entidade account.Entidade) ([]account.Tag, error) {
	segmento, err := caminhoEntidade(entidade)
	if err != nil {
		return nil, err
	}

	brutas, err := listarTudo[tagKommo](ctx, c, "/"+segmento+"/tags", "tags", nil)
	if err != nil {
		return nil, fmt.Errorf("listando as tags de %s no Kommo: %w", segmento, err)
	}

	tags := make([]account.Tag, 0, len(brutas))
	for _, t := range brutas {
		tags = append(tags, account.Tag{
			ExternoID: ptr(t.ID),
			Entidade:  entidade,
			Nome:      t.Nome,
		})
	}
	return tags, nil
}

// ---------------------------------------------------------------- cache de nomes

// O Kommo devolve lead com pipeline_id e status_id; account.Lead pede os nomes,
// porque é isso que o usuário lê no painel. Resolver isso a cada página de busca
// custaria uma chamada extra por digitação no seletor — daí o cache curto.
//
// A validade é baixa de propósito: renomear um funil no CRM precisa aparecer aqui
// em minutos, não em horas. Toda escrita nossa em funil ou etapa invalida na hora.
const validadeNomes = 5 * time.Minute

type indiceNomes struct {
	funis        map[int64]string
	etapas       map[int64]string
	funilDaEtapa map[int64]int64
}

type cacheNomes struct {
	mu       sync.Mutex
	indice   *indiceNomes
	expiraEm time.Time
}

func (c *Client) indiceDeNomes(ctx context.Context) (*indiceNomes, error) {
	// A trava fica presa durante a chamada de propósito: sem isso, dez buscas
	// simultâneas na mesma conta disparam dez listagens de funil idênticas.
	c.nomes.mu.Lock()
	defer c.nomes.mu.Unlock()

	if c.nomes.indice != nil && time.Now().Before(c.nomes.expiraEm) {
		return c.nomes.indice, nil
	}

	funis, err := c.funisCrus(ctx)
	if err != nil {
		return nil, err
	}

	indice := &indiceNomes{
		funis:        make(map[int64]string, len(funis)),
		etapas:       map[int64]string{},
		funilDaEtapa: map[int64]int64{},
	}
	for _, f := range funis {
		indice.funis[f.ID] = f.Nome
		for _, e := range f.Embedded.Etapas {
			indice.etapas[e.ID] = e.Nome
			indice.funilDaEtapa[e.ID] = f.ID
		}
	}

	c.nomes.indice = indice
	c.nomes.expiraEm = time.Now().Add(validadeNomes)
	return indice, nil
}

func (c *Client) invalidarNomes() {
	c.nomes.mu.Lock()
	defer c.nomes.mu.Unlock()
	c.nomes.indice = nil
}

func itoa(v int64) string { return strconv.FormatInt(v, 10) }

// ListarUsuarios lê a equipe do CRM para os seletores de responsável.
//
// Uma página de 250 cobre qualquer equipe real com folga; se um dia não cobrir,
// o corte aparece como usuário faltando na lista, e não como direcionamento
// errado — a regra grava o id que foi escolhido, não a posição na lista.
func (c *Client) ListarUsuarios(ctx context.Context) ([]account.Usuario, error) {
	var resp struct {
		Embedded struct {
			Usuarios []struct {
				ID    int64  `json:"id"`
				Nome  string `json:"name"`
				Email string `json:"email"`
			} `json:"users"`
		} `json:"_embedded"`
	}
	q := url.Values{"limit": []string{"250"}}
	if err := c.executar(ctx, http.MethodGet, comQuery("/users", q), nil, &resp); err != nil {
		// Conta sem usuário nenhum é impossível na prática, mas o 204 do Kommo
		// para coleção vazia não é erro: devolve lista vazia.
		if errors.Is(err, account.ErrNaoEncontrado) {
			return nil, nil
		}
		return nil, fmt.Errorf("listando os usuários da conta no Kommo: %w", err)
	}
	out := make([]account.Usuario, 0, len(resp.Embedded.Usuarios))
	for _, u := range resp.Embedded.Usuarios {
		out = append(out, account.Usuario{ExternoID: u.ID, Nome: u.Nome, Email: u.Email})
	}
	return out, nil
}
