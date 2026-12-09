package mercadolivre

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"golang.org/x/text/unicode/norm"

	"github.com/agenciabs7/kommohub/internal/integracao/mercadolivre/banco"
	"github.com/agenciabs7/kommohub/internal/integracao/mercadolivre/ml"
	"github.com/agenciabs7/kommohub/internal/integracao/protocolo"
)

// O catálogo: os anúncios ativos do vendedor, guardados aqui para a IA
// consultar (pelo MCP de mcp.go) sem uma ida ao Mercado Livre por pergunta.
//
// Ele só é mantido para quem usa. O núcleo pede o endereço do catálogo quando
// o interruptor está ligado (e a cada poucos minutos enquanto a IA atende);
// esse pedido marca o uso, e o laço do catálogo faz a varredura completa de
// quem está em uso e nunca foi conferido ou passou de um dia. Entre uma e
// outra, o tópico items mantém preço e estoque em dia.

const (
	intervaloDoCatalogo = time.Minute
	// usoDoCatalogo: catálogo que o núcleo não pede há uma semana deixa de ser
	// atualizado — a conta desligou o interruptor ou parou de atender.
	usoDoCatalogo = 7 * 24 * time.Hour
	// tetoDoCatalogo protege de um vendedor com centenas de milhares de
	// anúncios: a IA de atendimento não precisa de tudo, e a varredura não pode
	// tomar o limite de requisições do app inteiro.
	tetoDoCatalogo = 20000
	loteDoMultiget = 20
	// camposDoAnuncio é o que o catálogo usa de cada anúncio: pedir só isso
	// encurta a resposta do multiget.
	camposDoAnuncio = "id,title,price,currency_id,available_quantity,sold_quantity,condition,status," +
		"permalink,thumbnail,secure_thumbnail,seller_id,attributes"
)

// anuncioCompletoML é o anúncio como a API devolve, com o que o catálogo usa.
type anuncioCompletoML struct {
	ID                string   `json:"id"`
	Title             string   `json:"title"`
	Price             *float64 `json:"price"`
	CurrencyID        string   `json:"currency_id"`
	AvailableQuantity *int64   `json:"available_quantity"`
	SoldQuantity      *int64   `json:"sold_quantity"`
	Condition         string   `json:"condition"`
	Status            string   `json:"status"`
	Permalink         string   `json:"permalink"`
	Thumbnail         string   `json:"thumbnail"`
	SecureThumbnail   string   `json:"secure_thumbnail"`
	SellerID          int64    `json:"seller_id"`
	Attributes        []struct {
		Name      string `json:"name"`
		ValueName string `json:"value_name"`
	} `json:"attributes"`
}

// caracteristica é um atributo do anúncio como o catálogo guarda.
type caracteristica struct {
	Nome  string `json:"nome"`
	Valor string `json:"valor"`
}

func (a anuncioCompletoML) caracteristicas() []caracteristica {
	out := make([]caracteristica, 0, len(a.Attributes))
	for _, at := range a.Attributes {
		nome, valor := strings.TrimSpace(at.Name), strings.TrimSpace(at.ValueName)
		if nome == "" || valor == "" {
			continue
		}
		out = append(out, caracteristica{Nome: nome, Valor: valor})
		if len(out) == 40 {
			break
		}
	}
	return out
}

func (a anuncioCompletoML) miniatura() string {
	if a.SecureThumbnail != "" {
		return a.SecureThumbnail
	}
	return a.Thumbnail
}

// condicaoEmPortugues é a condição como o catálogo guarda e a IA lê.
func condicaoEmPortugues(c string) string {
	switch c {
	case "new":
		return "novo"
	case "used":
		return "usado"
	case "not_specified", "":
		return ""
	}
	return c
}

// ---------------------------------------------------------------- busca

// palavrasVazias não ajudam a achar anúncio: "colchão de casal" e "colchão
// casal" são a mesma busca.
var palavrasVazias = map[string]bool{
	"a": true, "o": true, "as": true, "os": true, "um": true, "uma": true, "de": true, "da": true, "do": true,
	"das": true, "dos": true, "e": true, "em": true, "no": true, "na": true, "nos": true, "nas": true,
	"com": true, "para": true, "pra": true, "por": true, "que": true, "tem": true, "quero": true,
}

// palavras devolve o texto sem acento, em minúsculas e no singular, palavra a
// palavra. É o que vale tanto para guardar quanto para buscar: o que importa
// é os dois lados passarem pela mesma regra.
func palavras(texto string) []string {
	var b strings.Builder
	for _, r := range norm.NFD.String(strings.ToLower(texto)) {
		switch {
		case unicode.Is(unicode.Mn, r):
			// o acento separado pela decomposição
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(r)
		default:
			b.WriteRune(' ')
		}
	}
	campos := strings.Fields(b.String())
	out := make([]string, 0, len(campos))
	for _, p := range campos {
		out = append(out, singular(p))
	}
	return out
}

// singular desfaz o plural do português o bastante para "colchões" achar
// "colchão" e "luzes" achar "luz" — sem acento, já que palavras tira antes.
func singular(p string) string {
	if len(p) <= 3 {
		return p
	}
	for _, r := range []struct{ fim, troca string }{
		{"oes", "ao"}, {"aes", "ao"}, {"ais", "al"}, {"eis", "el"}, {"ois", "ol"},
		{"ns", "m"}, {"res", "r"}, {"zes", "z"}, {"ses", "s"},
	} {
		if strings.HasSuffix(p, r.fim) {
			return strings.TrimSuffix(p, r.fim) + r.troca
		}
	}
	return strings.TrimSuffix(p, "s")
}

// textoDeBusca é o que se busca num anúncio: o título e as características.
func textoDeBusca(a anuncioCompletoML, cs []caracteristica) string {
	partes := []string{a.Title, condicaoEmPortugues(a.Condition)}
	for _, c := range cs {
		partes = append(partes, c.Valor)
	}
	return " " + strings.Join(palavras(strings.Join(partes, " ")), " ") + " "
}

// termosDaConsulta são as palavras da consulta que contam, sem repetição — e
// no máximo termosDaBusca: cada palavra é uma comparação por anúncio, e a IA
// que cola a pergunta inteira na consulta não pode virar uma varredura cara.
func termosDaConsulta(consulta string) []string {
	var out []string
	for _, p := range palavras(consulta) {
		if palavrasVazias[p] || slices.Contains(out, p) {
			continue
		}
		out = append(out, p)
		if len(out) == termosDaBusca {
			break
		}
	}
	return out
}

const termosDaBusca = 12

// ---------------------------------------------------------------- o endereço

// tokenDoCatalogo é o que autoriza a consulta ao MCP do catálogo: deriva do
// segredo do núcleo, da conta e dos vendedores — o endereço de uma conta não
// abre o catálogo de outra, nem o de um vendedor que ela não ligou.
func (s *Servico) tokenDoCatalogo(conta uuid.UUID, vendedores string) string {
	m := hmac.New(sha256.New, []byte(s.cfg.SegredoNucleo))
	m.Write([]byte("catalogo:" + conta.String() + ":" + vendedores))
	return hex.EncodeToString(m.Sum(nil))
}

// listaDeVendedores é a forma canônica dos vendedores no endereço: ordenados,
// sem repetição, separados por vírgula.
func listaDeVendedores(ids []int64) string {
	slices.Sort(ids)
	ids = slices.Compact(ids)
	partes := make([]string, len(ids))
	for i, id := range ids {
		partes[i] = strconv.FormatInt(id, 10)
	}
	return strings.Join(partes, ",")
}

// lerVendedores é o inverso de listaDeVendedores.
func lerVendedores(lista string) ([]int64, bool) {
	var out []int64
	for _, p := range strings.Split(lista, ",") {
		id, err := strconv.ParseInt(p, 10, 64)
		if err != nil || id <= 0 {
			return nil, false
		}
		out = append(out, id)
	}
	return out, len(out) > 0
}

// enderecoDoCatalogo é a rota interna em que o núcleo pede o endereço MCP do
// catálogo de algumas contas conectadas. O pedido marca o uso: é por ele que
// o serviço sabe que o catálogo precisa existir.
func (s *Servico) enderecoDoCatalogo(w http.ResponseWriter, r *http.Request) {
	conta, ok := contaDaRota(w, r)
	if !ok {
		return
	}
	var p protocolo.PedidoDeCatalogo
	if err := protocolo.LerJSON(r, &p); err != nil {
		protocolo.EscreverErro(w, http.StatusBadRequest, protocolo.ErroInvalido, "Pedido de catálogo ilegível.")
		return
	}
	var pedidos []int64
	for _, e := range p.ContasExternas {
		if id, err := strconv.ParseInt(e, 10, 64); err == nil && id > 0 {
			pedidos = append(pedidos, id)
		}
	}
	usadas, err := s.q().UsarCatalogo(r.Context(), banco.UsarCatalogoParams{AccountID: conta, Vendedores: pedidos})
	if err != nil {
		s.erroInterno(w, r, "marcando o catálogo em uso", err)
		return
	}
	if len(usadas) == 0 {
		protocolo.EscreverErro(w, http.StatusNotFound, protocolo.ErroNaoEncontrado,
			"Nenhuma das contas do Mercado Livre pedidas está conectada. Conecte de novo em Integrações.")
		return
	}
	ids := make([]int64, 0, len(usadas))
	for _, u := range usadas {
		ids = append(ids, u.SellerID)
	}
	vendedores := listaDeVendedores(ids)
	select {
	case s.acordarCatalogo <- struct{}{}:
	default:
	}
	protocolo.EscreverJSON(w, http.StatusOK, protocolo.URLDoCatalogo{
		URL:   "/mcp/" + conta.String() + "/" + vendedores,
		Token: s.tokenDoCatalogo(conta, vendedores),
	})
}

// ---------------------------------------------------------------- a varredura

// sincronizarCatalogos faz a varredura de cada catálogo em uso que precisa,
// um por vez, até não sobrar nenhum.
func (s *Servico) sincronizarCatalogos(ctx context.Context) {
	for ctx.Err() == nil {
		c, err := s.q().TomarCatalogoParaSincronizar(ctx)
		if err != nil {
			return // nenhum a fazer (ou banco fora: o laço tenta de novo)
		}
		inicio := time.Now()
		n, err := s.sincronizarCatalogo(ctx, c)
		if err != nil {
			s.log.WarnContext(ctx, "varredura do catálogo falhou", "conta", c.AccountID, "vendedor", c.SellerID, "err", err)
			_ = s.q().FalharCatalogo(context.WithoutCancel(ctx), banco.FalharCatalogoParams{ID: c.ID, Erro: motivoDaFalhaDoCatalogo(err)})
			continue
		}
		s.log.InfoContext(ctx, "catálogo conferido", "conta", c.AccountID, "vendedor", c.SellerID, "anuncios", n,
			"duracao", time.Since(inicio).Round(time.Millisecond))
	}
}

// motivoDaFalhaDoCatalogo é a falha em texto para a tela da integração.
func motivoDaFalhaDoCatalogo(err error) string {
	switch {
	case errors.Is(err, ErrConexaoInativa), errors.Is(err, ml.ErrAutorizacaoRevogada), errors.Is(err, ml.ErrTokenInvalido):
		return "O Mercado Livre não aceitou o acesso a esta conta. Conecte de novo em Integrações."
	case errors.Is(err, ml.ErrLimite):
		return "O Mercado Livre pediu para esperar (limite de requisições). Os anúncios entram na próxima tentativa."
	}
	return "Não consegui ler os anúncios no Mercado Livre agora. Tento de novo em alguns minutos."
}

// sincronizarCatalogo lê todos os anúncios ativos do vendedor e põe o
// catálogo igual: o que entrou ou mudou é gravado, o que não apareceu sai.
func (s *Servico) sincronizarCatalogo(ctx context.Context, c banco.Conexao) (int, error) {
	token, err := s.tokenDaConexao(ctx, c.ID)
	if err != nil {
		return 0, err
	}
	// O que a varredura vir fica com visto_em de agora; o banco é o relógio de
	// RemoverItensNaoVistos, então a referência sai dele também.
	var inicio time.Time
	if err := s.pool.QueryRow(ctx, `SELECT now()`).Scan(&inicio); err != nil {
		return 0, err
	}
	ids, err := s.idsDosAnuncios(ctx, token, c.SellerID)
	if err != nil {
		return 0, err
	}
	gravados := 0
	for lote := range slices.Chunk(ids, loteDoMultiget) {
		anuncios, err := s.anunciosML(ctx, token, lote)
		if err != nil {
			return gravados, err
		}
		for _, a := range anuncios {
			if a.SellerID != 0 && a.SellerID != c.SellerID {
				continue
			}
			if err := s.guardarNoCatalogo(ctx, c.ID, a, pgTempo(inicio)); err != nil {
				return gravados, err
			}
			gravados++
		}
	}
	if _, err := s.q().RemoverItensNaoVistos(ctx, banco.RemoverItensNaoVistosParams{ConexaoID: c.ID, Antes: pgTempo(inicio)}); err != nil {
		return gravados, err
	}
	return gravados, s.q().ConcluirCatalogo(ctx, c.ID)
}

// idsDosAnuncios lista os anúncios ativos do vendedor pela busca em modo
// varredura (scan), a única que passa de mil resultados.
func (s *Servico) idsDosAnuncios(ctx context.Context, token string, vendedor int64) ([]string, error) {
	var ids []string
	scroll := ""
	for len(ids) < tetoDoCatalogo {
		caminho := "/users/" + strconv.FormatInt(vendedor, 10) + "/items/search?search_type=scan&status=active&limit=100"
		if scroll != "" {
			caminho += "&scroll_id=" + url.QueryEscape(scroll)
		}
		var pagina struct {
			Results  []string `json:"results"`
			ScrollID string   `json:"scroll_id"`
		}
		if err := s.ml.Obter(ctx, token, caminho, &pagina); err != nil {
			return nil, err
		}
		if len(pagina.Results) == 0 {
			break
		}
		ids = append(ids, pagina.Results...)
		if pagina.ScrollID == "" {
			break
		}
		scroll = pagina.ScrollID
	}
	if len(ids) > tetoDoCatalogo {
		ids = ids[:tetoDoCatalogo]
	}
	return ids, nil
}

// anunciosML lê um lote de anúncios de uma vez (multiget, até 20).
func (s *Servico) anunciosML(ctx context.Context, token string, ids []string) ([]anuncioCompletoML, error) {
	var resposta []struct {
		Code int               `json:"code"`
		Body anuncioCompletoML `json:"body"`
	}
	caminho := "/items?ids=" + url.QueryEscape(strings.Join(ids, ",")) + "&attributes=" + camposDoAnuncio
	if err := s.ml.Obter(ctx, token, caminho, &resposta); err != nil {
		return nil, err
	}
	out := make([]anuncioCompletoML, 0, len(resposta))
	for _, r := range resposta {
		if r.Code == http.StatusOK && r.Body.ID != "" {
			out = append(out, r.Body)
		}
	}
	return out, nil
}

// guardarNoCatalogo grava o anúncio no catálogo do vendedor — e no cache que
// a pergunta usa, que assim também fica com o preço de agora.
func (s *Servico) guardarNoCatalogo(ctx context.Context, conexao uuid.UUID, a anuncioCompletoML, visto pgtype.Timestamptz) error {
	cs := a.caracteristicas()
	atributos, _ := json.Marshal(cs)
	if err := s.q().GuardarItemDoCatalogo(ctx, banco.GuardarItemDoCatalogoParams{
		ConexaoID: conexao, ItemID: a.ID, Titulo: a.Title, Preco: a.Price, Moeda: a.CurrencyID,
		Estoque: a.AvailableQuantity, Vendidos: a.SoldQuantity, Condicao: condicaoEmPortugues(a.Condition),
		Status: a.Status, Link: a.Permalink, Miniatura: a.miniatura(), Atributos: atributos,
		Busca: textoDeBusca(a, cs), VistoEm: visto,
	}); err != nil {
		return err
	}
	_ = s.q().GuardarAnuncio(ctx, banco.GuardarAnuncioParams{
		ItemID: a.ID, Titulo: a.Title, Preco: a.Price, Moeda: a.CurrencyID, Estoque: a.AvailableQuantity,
		Link: a.Permalink, Miniatura: a.miniatura(),
	})
	return nil
}

// ---------------------------------------------------------------- o tópico items

// catalogoEmUso: o núcleo pediu o catálogo deste vendedor na última semana.
func catalogoEmUso(c banco.Conexao, agora time.Time) bool {
	return c.CatalogoUsadoEm.Valid && agora.Sub(c.CatalogoUsadoEm.Time) < usoDoCatalogo
}

// idDoAnuncio lê o id no recurso da notificação ("/items/MLB4012345678").
func idDoAnuncio(recurso string) (string, bool) {
	id, ok := strings.CutPrefix(recurso, "/items/")
	return id, ok && id != "" && !strings.Contains(id, "/")
}

// tratarAnuncio é o tratador do tópico items: o anúncio que mudou é relido e
// o catálogo fica com o preço e o estoque de agora.
func (s *Servico) tratarAnuncio(ctx context.Context, n banco.Notificacao, c banco.Conexao) (string, string, error) {
	id, ok := idDoAnuncio(n.Recurso)
	if !ok {
		return "descartada", "recurso de anúncio ilegível: " + n.Recurso, nil
	}
	if !catalogoEmUso(c, s.agora()) {
		return "descartada", "o catálogo desta conta não está em uso", nil
	}
	token, err := s.tokenDaConexao(ctx, c.ID)
	if errors.Is(err, ErrConexaoInativa) {
		return "descartada", "a conexão do vendedor não está ativa", nil
	}
	if err != nil {
		return "", "", err
	}
	var a anuncioCompletoML
	err = s.ml.Obter(ctx, token, "/items/"+url.PathEscape(id)+"?attributes="+camposDoAnuncio, &a)
	if errors.Is(err, ml.ErrNaoEncontrado) {
		if err := s.q().RemoverItemDoCatalogo(ctx, banco.RemoverItemDoCatalogoParams{ConexaoID: c.ID, ItemID: id}); err != nil {
			return "", "", err
		}
		return "processada", "", nil
	}
	if err != nil {
		return "", "", err
	}
	if a.SellerID != 0 && a.SellerID != c.SellerID {
		return "descartada", "o anúncio é de outro vendedor", nil
	}
	if a.ID == "" {
		a.ID = id
	}
	if err := s.guardarNoCatalogo(ctx, c.ID, a, pgtype.Timestamptz{}); err != nil {
		return "", "", err
	}
	return "processada", "", nil
}
