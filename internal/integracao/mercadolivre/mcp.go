package mercadolivre

import (
	"context"
	"crypto/hmac"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/agenciabs7/kommohub/internal/integracao/mercadolivre/banco"
	"github.com/agenciabs7/kommohub/internal/integracao/protocolo"
)

// O catálogo visto pela IA: um servidor MCP (JSON-RPC sobre HTTP) com duas
// ferramentas, buscar_produtos e detalhes_do_produto — os nomes que o cliente
// MCP do núcleo reconhece como busca e detalhe. Mora na porta interna, fora
// da assinatura do protocolo: quem chama é o cliente MCP genérico do núcleo,
// com o token que o endereço do catálogo trouxe.

const (
	resultadosDaBusca = 8
	tetoDaDescricao   = 1500
	versaoDoMCP       = "2025-03-26"
)

var ferramentasDoCatalogo = []map[string]any{
	{
		"name": "buscar_produtos",
		"description": "Busca nos anúncios ativos da loja no Mercado Livre e traz título, preço, quantidade disponível, " +
			"condição, código e link de cada um.",
		"inputSchema": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"consulta": map[string]any{"type": "string",
					"description": "O que o cliente procura, em poucas palavras: produto, marca, modelo, tamanho."},
				"preco_min": map[string]any{"type": "number", "description": "Preço mínimo, na moeda do anúncio."},
				"preco_max": map[string]any{"type": "number", "description": "Preço máximo, na moeda do anúncio."},
				"so_com_estoque": map[string]any{"type": "boolean",
					"description": "Só anúncios com unidades disponíveis agora."},
				"condicao": map[string]any{"type": "string", "enum": []string{"novo", "usado"},
					"description": "Produto novo ou usado."},
			},
			"required": []string{"consulta"},
		},
	},
	{
		"name": "detalhes_do_produto",
		"description": "Traz um anúncio da loja no Mercado Livre por inteiro e com os valores de agora: preço, " +
			"quantidade disponível, características e descrição. Use o código (MLB…) que veio na busca.",
		"inputSchema": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"id": map[string]any{"type": "string", "description": "O código do anúncio (MLB…) que veio na busca."},
			},
			"required": []string{"id"},
		},
	},
}

type pedidoRPC struct {
	ID     json.RawMessage `json:"id"`
	Metodo string          `json:"method"`
	Params json.RawMessage `json:"params"`
}

type erroRPC struct {
	Codigo   int    `json:"code"`
	Mensagem string `json:"message"`
}

// catalogoMCP atende o MCP do catálogo de uma conta.
func (s *Servico) catalogoMCP(w http.ResponseWriter, r *http.Request) {
	conta, err := uuid.Parse(r.PathValue("conta"))
	if err != nil {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	lista := r.PathValue("vendedores")
	vendedores, ok := lerVendedores(lista)
	token, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || !hmac.Equal([]byte(token), []byte(s.tokenDoCatalogo(conta, lista))) {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	corpo, err := io.ReadAll(io.LimitReader(r.Body, 64<<10))
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	var p pedidoRPC
	if err := json.Unmarshal(corpo, &p); err != nil {
		responderRPC(w, nil, nil, &erroRPC{Codigo: -32700, Mensagem: "JSON inválido"})
		return
	}
	if len(p.ID) == 0 {
		// Notificação (notifications/initialized): não tem resposta.
		w.WriteHeader(http.StatusAccepted)
		return
	}
	switch p.Metodo {
	case "initialize":
		responderRPC(w, p.ID, map[string]any{
			"protocolVersion": versaoDoMCP,
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      map[string]any{"name": "kommohub-mercadolivre", "version": "1"},
		}, nil)
	case "ping":
		responderRPC(w, p.ID, map[string]any{}, nil)
	case "tools/list":
		responderRPC(w, p.ID, map[string]any{"tools": ferramentasDoCatalogo}, nil)
	case "tools/call":
		var chamada struct {
			Nome       string          `json:"name"`
			Argumentos json.RawMessage `json:"arguments"`
		}
		_ = json.Unmarshal(p.Params, &chamada)
		texto, falhou := s.ferramentaDoCatalogo(r.Context(), conta, vendedores, chamada.Nome, chamada.Argumentos)
		responderRPC(w, p.ID, map[string]any{
			"content": []map[string]any{{"type": "text", "text": texto}},
			"isError": falhou,
		}, nil)
	default:
		responderRPC(w, p.ID, nil, &erroRPC{Codigo: -32601, Mensagem: "método não atendido: " + p.Metodo})
	}
}

func responderRPC(w http.ResponseWriter, id json.RawMessage, resultado any, e *erroRPC) {
	corpo := map[string]any{"jsonrpc": "2.0", "id": id}
	if e != nil {
		corpo["error"] = e
	} else {
		corpo["result"] = resultado
	}
	protocolo.EscreverJSON(w, http.StatusOK, corpo)
}

// ferramentaDoCatalogo roda uma ferramenta e devolve o texto para a IA — e se
// foi um erro (ferramenta desconhecida, anúncio que não é desta loja).
func (s *Servico) ferramentaDoCatalogo(ctx context.Context, conta uuid.UUID, vendedores []int64, nome string, args json.RawMessage) (string, bool) {
	conexoes, err := s.q().ConexoesDoCatalogo(ctx, banco.ConexoesDoCatalogoParams{AccountID: conta, Vendedores: vendedores})
	if err != nil {
		s.log.WarnContext(ctx, "catálogo sem as conexões", "conta", conta, "err", err)
		return "O catálogo do Mercado Livre não respondeu agora. Responda com o que souber e ofereça confirmar depois.", true
	}
	if len(conexoes) == 0 {
		return "A conta do Mercado Livre deste catálogo não está mais conectada. Não afirme preço nem estoque.", true
	}
	switch nome {
	case "buscar_produtos":
		return s.buscarProdutos(ctx, conexoes, args)
	case "detalhes_do_produto":
		return s.detalharProduto(ctx, conexoes, args)
	}
	return "Ferramenta desconhecida: " + nome + ".", true
}

func idsDasConexoes(cs []banco.Conexao) []uuid.UUID {
	out := make([]uuid.UUID, len(cs))
	for i, c := range cs {
		out[i] = c.ID
	}
	return out
}

func (s *Servico) buscarProdutos(ctx context.Context, conexoes []banco.Conexao, bruto json.RawMessage) (string, bool) {
	var a struct {
		Consulta     string   `json:"consulta"`
		PrecoMin     *float64 `json:"preco_min"`
		PrecoMax     *float64 `json:"preco_max"`
		SoComEstoque bool     `json:"so_com_estoque"`
		Condicao     string   `json:"condicao"`
	}
	_ = json.Unmarshal(bruto, &a)
	termos := termosDaConsulta(a.Consulta)
	params := banco.BuscarNoCatalogoParams{
		Minimo: int64(len(termos)), Limite: resultadosDaBusca, Termos: termos, Conexoes: idsDasConexoes(conexoes),
		PrecoMin: a.PrecoMin, PrecoMax: a.PrecoMax, SoComEstoque: a.SoComEstoque, Condicao: a.Condicao,
	}
	achados, err := s.q().BuscarNoCatalogo(ctx, params)
	parcial := false
	if err == nil && len(achados) == 0 && len(termos) > 1 {
		// Nenhum anúncio tem todas as palavras: os que têm parte delas ainda
		// podem ser o que o cliente procura ("colchão king Ortobom" sem Ortobom).
		params.Minimo = 1
		achados, err = s.q().BuscarNoCatalogo(ctx, params)
		parcial = true
	}
	if err != nil {
		s.log.WarnContext(ctx, "busca no catálogo falhou", "err", err)
		return "A busca no catálogo do Mercado Livre falhou agora. Responda com o que souber e ofereça confirmar depois.", true
	}
	if len(achados) == 0 {
		if nuncaConferido(conexoes) {
			return "Os anúncios desta loja ainda estão sendo carregados do Mercado Livre. Não afirme preço nem estoque; " +
				"diga que vai confirmar.", false
		}
		return "Nenhum anúncio ativo da loja casa com essa busca. Tente outras palavras, ou diga ao cliente que não há.", false
	}
	var b strings.Builder
	if parcial {
		fmt.Fprintf(&b, "Nenhum anúncio tem todas as palavras da busca; estes têm parte delas (%d no total):\n", achados[0].Total)
	} else {
		fmt.Fprintf(&b, "%d anúncio(s) ativo(s) casam com a busca", achados[0].Total)
		if int(achados[0].Total) > len(achados) {
			fmt.Fprintf(&b, "; os %d mais relevantes", len(achados))
		}
		b.WriteString(":\n")
	}
	for i, it := range achados {
		fmt.Fprintf(&b, "%d. %s — %s · %s", i+1, it.Titulo, formatarValor(it.Preco, it.Moeda), disponiveis(it.Estoque))
		if it.Condicao != "" {
			b.WriteString(" · " + it.Condicao)
		}
		fmt.Fprintf(&b, " · código %s\n   %s\n", it.ItemID, it.Link)
	}
	b.WriteString("Antes de afirmar uma característica, confirme com detalhes_do_produto e o código.")
	return b.String(), false
}

func nuncaConferido(cs []banco.Conexao) bool {
	for _, c := range cs {
		if c.CatalogoSincronizadoEm.Valid {
			return false
		}
	}
	return true
}

func disponiveis(estoque *int64) string {
	switch {
	case estoque == nil:
		return "disponibilidade não informada"
	case *estoque <= 0:
		return "sem unidades disponíveis"
	case *estoque == 1:
		return "1 disponível"
	}
	return strconv.FormatInt(*estoque, 10) + " disponíveis"
}

// formatarValor é "R$ 1.299,90" (ou "USD 12,50" em outra moeda).
func formatarValor(v *float64, moeda string) string {
	if v == nil {
		return "preço não informado"
	}
	centavos := int64(math.Round(*v * 100))
	inteiro := strconv.FormatInt(centavos/100, 10)
	var milhar strings.Builder
	for i, r := range inteiro {
		if i > 0 && (len(inteiro)-i)%3 == 0 {
			milhar.WriteByte('.')
		}
		milhar.WriteRune(r)
	}
	simbolo := moeda
	if moeda == "" || moeda == "BRL" {
		simbolo = "R$"
	}
	return fmt.Sprintf("%s %s,%02d", simbolo, milhar.String(), centavos%100)
}

// detalharProduto traz o anúncio com os valores de AGORA: a busca usa o que
// está guardado, o detalhe é o que a IA vai afirmar ao cliente.
func (s *Servico) detalharProduto(ctx context.Context, conexoes []banco.Conexao, bruto json.RawMessage) (string, bool) {
	var a struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(bruto, &a)
	id := strings.ToUpper(strings.TrimSpace(a.ID))
	if id == "" {
		return "Diga o código do anúncio (MLB…) que veio na busca.", true
	}
	guardado, err := s.q().ItemDoCatalogo(ctx, banco.ItemDoCatalogoParams{Conexoes: idsDasConexoes(conexoes), ItemID: id})
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		s.log.WarnContext(ctx, "anúncio guardado não lido", "anuncio", id, "err", err)
	}
	achouGuardado := err == nil
	// A conexão do vendedor dono do anúncio; sem o anúncio guardado, a
	// primeira — a resposta diz de quem ele é.
	conexao := conexoes[0]
	for _, c := range conexoes {
		if achouGuardado && c.ID == guardado.ConexaoID {
			conexao = c
		}
	}
	vivo, descricao, err := s.anuncioAgora(ctx, conexao, id)
	if err == nil {
		dono := slices.IndexFunc(conexoes, func(c banco.Conexao) bool { return c.SellerID == vivo.SellerID })
		if vivo.SellerID != 0 && dono < 0 {
			return "O anúncio " + id + " não é desta loja. Use um código que veio na busca.", true
		}
		if dono >= 0 {
			_ = s.guardarNoCatalogo(ctx, conexoes[dono].ID, vivo, pgtype.Timestamptz{})
		}
		return textoDoDetalhe(vivo.Title, id, vivo.Price, vivo.CurrencyID, vivo.AvailableQuantity, vivo.SoldQuantity,
			condicaoEmPortugues(vivo.Condition), vivo.Status, vivo.Permalink, vivo.caracteristicas(), descricao, nil), false
	}
	if !achouGuardado {
		return "Não achei o anúncio " + id + " no catálogo desta loja. Use um código que veio na busca.", true
	}
	s.log.InfoContext(ctx, "detalhe do anúncio com o que estava guardado", "anuncio", id, "err", err)
	var cs []caracteristica
	_ = json.Unmarshal(guardado.Atributos, &cs)
	visto := guardado.VistoEm.Time
	return textoDoDetalhe(guardado.Titulo, id, guardado.Preco, guardado.Moeda, guardado.Estoque, guardado.Vendidos,
		guardado.Condicao, guardado.Status, guardado.Link, cs, "", &visto), false
}

// anuncioAgora lê o anúncio e a descrição no Mercado Livre.
func (s *Servico) anuncioAgora(ctx context.Context, c banco.Conexao, id string) (anuncioCompletoML, string, error) {
	token, err := s.tokenDaConexao(ctx, c.ID)
	if err != nil {
		return anuncioCompletoML{}, "", err
	}
	var a anuncioCompletoML
	if err := s.ml.Obter(ctx, token, "/items/"+url.PathEscape(id)+"?attributes="+camposDoAnuncio, &a); err != nil {
		return a, "", err
	}
	var d struct {
		PlainText string `json:"plain_text"`
	}
	if err := s.ml.Obter(ctx, token, "/items/"+url.PathEscape(id)+"/description", &d); err != nil {
		s.log.InfoContext(ctx, "anúncio sem a descrição", "anuncio", id, "err", err)
	}
	return a, strings.TrimSpace(d.PlainText), nil
}

func textoDoDetalhe(titulo, id string, preco *float64, moeda string, estoque, vendidos *int64, condicao, status, link string,
	cs []caracteristica, descricao string, guardadoEm *time.Time,
) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s — código %s\n", titulo, id)
	if status != "" && status != "active" {
		b.WriteString("ATENÇÃO: este anúncio não está ativo no Mercado Livre (" + status + "). Não o ofereça.\n")
	}
	fmt.Fprintf(&b, "Preço: %s\nDisponíveis: %s\n", formatarValor(preco, moeda), disponiveis(estoque))
	if condicao != "" {
		b.WriteString("Condição: " + condicao + "\n")
	}
	if vendidos != nil {
		fmt.Fprintf(&b, "Vendidos: %d\n", *vendidos)
	}
	if link != "" {
		b.WriteString("Link: " + link + "\n")
	}
	if len(cs) > 0 {
		b.WriteString("Características:\n")
		for _, c := range cs {
			b.WriteString("- " + c.Nome + ": " + c.Valor + "\n")
		}
	}
	if descricao != "" {
		if r := []rune(descricao); len(r) > tetoDaDescricao {
			descricao = string(r[:tetoDaDescricao]) + "…"
		}
		b.WriteString("Descrição: " + descricao + "\n")
	}
	if guardadoEm != nil {
		b.WriteString("(O Mercado Livre não respondeu agora: estes são os valores guardados em " +
			guardadoEm.In(fusoDoBrasil).Format("02/01 15:04") + ". Confirme antes de fechar.)")
	}
	return strings.TrimRight(b.String(), "\n")
}

// fusoDoBrasil é o horário que a equipe e o cliente leem.
var fusoDoBrasil = func() *time.Location {
	if l, err := time.LoadLocation("America/Sao_Paulo"); err == nil {
		return l
	}
	return time.FixedZone("BRT", -3*60*60)
}()
