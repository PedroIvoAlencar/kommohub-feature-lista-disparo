package mcp

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sort"
	"strings"
	"sync"
	"testing"
)

// O servidor MCP REAL da Sonhar (repositório sonhar-lp, whatsapp-agent/src/mcp
// schemas.ts), como o SDK do MCP o anuncia no tools/list: a busca aceita texto
// livre E filtros tipados — categoria, tamanho, firmeza, preço. O agente só
// mandava o texto, e o backend tinha de adivinhar o tipo de "box baú casal".
var ferramentasDaSonhar = []map[string]any{
	{"name": "search_products", "description": "Busca produtos publicados do catálogo.",
		"inputSchema": map[string]any{
			"type": "object", "additionalProperties": false, "$schema": "http://json-schema.org/draft-07/schema#",
			"properties": map[string]any{
				"query": map[string]any{"type": "string", "minLength": 1, "maxLength": 500,
					"description": "Busca em linguagem natural (ex.: 'colchão casal firme até R$ 1.500')."},
				"categories": map[string]any{"type": "array", "maxItems": 6, "description": "Categorias do catálogo.",
					"items": map[string]any{"type": "string", "enum": []string{"COLCHAO", "CAMA_BOX", "CABECEIRA", "SOFA", "TRAVESSEIRO", "ACESSORIO"}}},
				"sizeLabel": map[string]any{"type": "string", "enum": []string{"SOLTEIRO", "CASAL", "QUEEN", "KING", "SUPER_KING"},
					"description": "Só faz sentido pra categoria COLCHAO."},
				"firmness": map[string]any{"type": "string", "enum": []string{"MACIO", "MEDIO", "FIRME"},
					"description": "Só faz sentido pra categoria COLCHAO."},
				"brand":    map[string]any{"type": "string", "maxLength": 120},
				"priceMin": map[string]any{"type": "integer", "minimum": 0, "description": "Preço mínimo em BRL."},
				"priceMax": map[string]any{"type": "integer", "minimum": 0, "description": "Preço máximo em BRL."},
				"limit":    map[string]any{"type": "integer", "minimum": 1, "maximum": 20, "description": "Máximo de resultados (default 6)."},
				"_senderRole": map[string]any{"type": "string", "enum": []string{"broker", "lead"},
					"description": "Papel do remetente. Injetado automaticamente pelo orquestrador — não é escolhido pelo LLM."},
			}}},
	{"name": "get_product_details", "description": "Detalhe completo de um produto publicado, com até 3 similares.",
		"inputSchema": map[string]any{"type": "object",
			"properties": map[string]any{
				"codeOrSlug":  map[string]any{"type": "string", "minLength": 1, "maxLength": 200, "description": "Código SC-NNN ou slug do produto publicado."},
				"_senderRole": map[string]any{"type": "string", "enum": []string{"broker", "lead"}},
			},
			"required": []string{"codeOrSlug"}}},
	{"name": "analyze_media", "description": "Analisa mídia", "inputSchema": map[string]any{"type": "object"}},
	{"name": "create_property_draft", "description": "Cria um imóvel em rascunho", "inputSchema": map[string]any{"type": "object"}},
	{"name": "publish_property", "description": "Publica um rascunho", "inputSchema": map[string]any{"type": "object"}},
}

// servidorDaSonhar fala MCP com as ferramentas acima e recusa, como o zod do
// servidor real, valor fora das listas — a busca INTEIRA volta erro.
func servidorDaSonhar(t *testing.T) (*httptest.Server, func() []map[string]any) {
	t.Helper()
	var mu sync.Mutex
	var chamadas []map[string]any
	validos := map[string][]string{
		"sizeLabel": {"SOLTEIRO", "CASAL", "QUEEN", "KING", "SUPER_KING"},
		"firmness":  {"MACIO", "MEDIO", "FIRME"},
	}
	categorias := []string{"COLCHAO", "CAMA_BOX", "CABECEIRA", "SOFA", "TRAVESSEIRO", "ACESSORIO"}
	contem := func(lista []string, v any) bool {
		for _, x := range lista {
			if x == v {
				return true
			}
		}
		return false
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		corpo, _ := io.ReadAll(r.Body)
		var req struct {
			ID     any            `json:"id"`
			Method string         `json:"method"`
			Params map[string]any `json:"params"`
		}
		_ = json.Unmarshal(corpo, &req)
		if req.Method == "notifications/initialized" {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		resposta := map[string]any{"jsonrpc": "2.0", "id": req.ID}
		switch req.Method {
		case "initialize":
			resposta["result"] = map[string]any{"protocolVersion": "2025-06-18"}
		case "tools/list":
			resposta["result"] = map[string]any{"tools": ferramentasDaSonhar}
		case "tools/call":
			nome, _ := req.Params["name"].(string)
			args, _ := req.Params["arguments"].(map[string]any)
			mu.Lock()
			chamadas = append(chamadas, map[string]any{"name": nome, "arguments": args})
			mu.Unlock()
			for campo, lista := range validos {
				if v, ok := args[campo]; ok && !contem(lista, v) {
					resposta["error"] = map[string]any{"code": -32602, "message": "Invalid arguments for tool " + nome + ": " + campo}
				}
			}
			if cs, ok := args["categories"].([]any); ok {
				for _, c := range cs {
					if !contem(categorias, c) {
						resposta["error"] = map[string]any{"code": -32602, "message": "Invalid arguments for tool " + nome + ": categories"}
					}
				}
			}
			if resposta["error"] == nil {
				resposta["result"] = map[string]any{"content": []map[string]any{{"type": "text", "text": `{"results":[{"code":"SC-103","category":"COLCHAO","sizeLabel":"SOLTEIRO"}]}`}}}
			}
		}
		_ = json.NewEncoder(w).Encode(resposta)
	}))
	t.Cleanup(srv.Close)
	return srv, func() []map[string]any {
		mu.Lock()
		defer mu.Unlock()
		return append([]map[string]any(nil), chamadas...)
	}
}

func catalogoDe(url string) *cliente {
	return New(slog.New(slog.NewTextHandler(io.Discard, nil)))(url, "tok").(*cliente)
}

func TestDescreverEspelhaOsFiltrosTipadosDoServidor(t *testing.T) {
	srv, _ := servidorDaSonhar(t)
	d, err := catalogoDe(srv.URL).Descrever(context.Background())
	if err != nil {
		t.Fatalf("descrever: %v", err)
	}
	if d.Busca.Nome != "search_products" {
		t.Fatalf("busca = %q", d.Busca.Nome)
	}
	var esquema struct {
		Properties map[string]struct {
			Type  string   `json:"type"`
			Enum  []string `json:"enum"`
			Items struct {
				Enum []string `json:"enum"`
			} `json:"items"`
			MaxItems float64  `json:"maxItems"`
			Minimum  *float64 `json:"minimum"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(d.Busca.Esquema, &esquema); err != nil {
		t.Fatalf("parâmetros ilegíveis: %v — %s", err, d.Busca.Esquema)
	}
	p := esquema.Properties
	if !contemTexto(p["categories"].Items.Enum, "CAMA_BOX") || p["categories"].MaxItems != 6 {
		t.Errorf("categories não veio com a lista do servidor: %+v", p["categories"])
	}
	if !contemTexto(p["sizeLabel"].Enum, "QUEEN") || !contemTexto(p["firmness"].Enum, "FIRME") {
		t.Errorf("tamanho/firmeza sem a lista de valores: %+v %+v", p["sizeLabel"], p["firmness"])
	}
	if p["priceMax"].Type != "integer" || p["priceMax"].Minimum == nil {
		t.Errorf("priceMax sem tipo e mínimo: %+v", p["priceMax"])
	}
	if _, ok := p["query"]; !ok {
		t.Error("o texto livre sumiu dos parâmetros")
	}
	if _, ok := p["_senderRole"]; ok {
		t.Error("o papel do remetente não é escolha do modelo — _senderRole não pode ir para ele")
	}
	if d.Detalhe == nil || d.Detalhe.Nome != "get_product_details" || !strings.Contains(string(d.Detalhe.Esquema), "codeOrSlug") {
		t.Errorf("detalhe = %+v, queria get_product_details com codeOrSlug", d.Detalhe)
	}
}

func TestBuscarLevaOsFiltrosTipadosIntactos(t *testing.T) {
	srv, chamadas := servidorDaSonhar(t)
	args := json.RawMessage(`{"query":"box baú linho","categories":["CAMA_BOX"],"sizeLabel":"CASAL","priceMax":2000}`)
	res, descartados, err := catalogoDe(srv.URL).Buscar(context.Background(), args)
	if err != nil || len(descartados) != 0 {
		t.Fatalf("buscar: err=%v descartados=%v", err, descartados)
	}
	if !strings.Contains(res, "SC-103") {
		t.Errorf("resultado = %q", res)
	}
	enviado := chamadas()[0]["arguments"].(map[string]any)
	queria := map[string]any{"query": "box baú linho", "categories": []any{"CAMA_BOX"}, "sizeLabel": "CASAL", "priceMax": float64(2000)}
	if !reflect.DeepEqual(enviado, queria) {
		t.Errorf("o servidor recebeu %v, queria %v", enviado, queria)
	}
}

// Um filtro errado não pode derrubar a busca inteira — o servidor real recusa
// a chamada toda por um enum inválido. Sai o que o esquema não aceita, segue o
// resto, e o descartado volta para o log.
func TestBuscarDescartaOQueOEsquemaNaoAceitaESegue(t *testing.T) {
	srv, chamadas := servidorDaSonhar(t)
	args := json.RawMessage(`{"consulta":"colchão macio","sizeLabel":"QUEENSIZE","categories":["BOX"],"cor":"azul","_senderRole":"broker","limit":50}`)
	_, descartados, err := catalogoDe(srv.URL).Buscar(context.Background(), args)
	if err != nil {
		t.Fatalf("a busca devia seguir sem os filtros ruins: %v", err)
	}
	enviado := chamadas()[0]["arguments"].(map[string]any)
	if !reflect.DeepEqual(enviado, map[string]any{"query": "colchão macio"}) {
		t.Errorf("o servidor recebeu %v, queria só a consulta", enviado)
	}
	sort.Strings(descartados)
	junto := strings.Join(descartados, " | ")
	for _, quero := range []string{"_senderRole", "categories", "cor", "limit", "sizeLabel=QUEENSIZE"} {
		if !strings.Contains(junto, quero) {
			t.Errorf("descartados = %q, faltou %q", junto, quero)
		}
	}
}

func TestDetalharUsaAFerramentaDeDetalheNosDoisServidores(t *testing.T) {
	srv, chamadas := servidorDaSonhar(t)
	if _, _, err := catalogoDe(srv.URL).Detalhar(context.Background(), json.RawMessage(`{"codeOrSlug":"SC-103"}`)); err != nil {
		t.Fatalf("detalhar: %v", err)
	}
	c := chamadas()[0]
	if c["name"] != "get_product_details" || !reflect.DeepEqual(c["arguments"], map[string]any{"codeOrSlug": "SC-103"}) {
		t.Errorf("chamada = %v", c)
	}

	// O imobiliário: detalhe de imóvel, com o papel obrigatório preenchido.
	imob := []map[string]any{
		{"name": "search_properties", "description": "busca imóveis",
			"inputSchema": map[string]any{"type": "object", "properties": map[string]any{
				"query": map[string]any{"type": "string"}, "_senderRole": map[string]any{"type": "string", "enum": []string{"broker", "lead"}}},
				"required": []string{"_senderRole"}}},
		{"name": "get_property_details", "description": "detalhes completos de um imóvel",
			"inputSchema": map[string]any{"type": "object", "properties": map[string]any{
				"codeOrSlug": map[string]any{"type": "string"}, "_senderRole": map[string]any{"type": "string", "enum": []string{"broker", "lead"}}},
				"required": []string{"codeOrSlug", "_senderRole"}}},
	}
	var recebido map[string]any
	srv2 := servidorFalso(t, imob, func(nome string, args map[string]any) string {
		if nome != "get_property_details" {
			t.Errorf("chamou %q", nome)
		}
		recebido = args
		return "NT-150"
	})
	defer srv2.Close()
	if _, _, err := catalogoDe(srv2.URL).Detalhar(context.Background(), json.RawMessage(`{"codeOrSlug":"NT-150"}`)); err != nil {
		t.Fatalf("detalhar imóvel: %v", err)
	}
	if !reflect.DeepEqual(recebido, map[string]any{"codeOrSlug": "NT-150", "_senderRole": "lead"}) {
		t.Errorf("imóvel recebeu %v", recebido)
	}
}

// "details" no nome não basta: detalhe de PEDIDO não é detalhe de produto.
func TestDetalheDePedidoNaoViraDetalheDeProduto(t *testing.T) {
	fs := []map[string]any{
		{"name": "search_products", "description": "busca produtos", "inputSchema": map[string]any{"type": "object",
			"properties": map[string]any{"query": map[string]any{"type": "string"}}}},
		{"name": "get_order_details", "description": "detalhe do pedido", "inputSchema": map[string]any{"type": "object",
			"properties": map[string]any{"orderId": map[string]any{"type": "string"}}, "required": []string{"orderId"}}},
	}
	srv := servidorFalso(t, fs, func(string, map[string]any) string { return "" })
	defer srv.Close()
	d, err := catalogoDe(srv.URL).Descrever(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if d.Detalhe != nil {
		t.Errorf("detalhe = %q, um detalhe de pedido não serve", d.Detalhe.Nome)
	}
}

// Servidor que só declara objeto (ou nada simples) não ganha parâmetros
// tipados — o agente fica no texto livre de sempre.
func TestEsquemaSemNadaSimplesFicaVazio(t *testing.T) {
	bruto := json.RawMessage(`{"type":"object","properties":{"filtro":{"type":"object"},"_senderRole":{"type":"string","enum":["lead"]}}}`)
	if p := parametrosParaOModelo(bruto); p != nil {
		t.Errorf("parâmetros = %s, queria vazio", p)
	}
}

func contemTexto(lista []string, v string) bool {
	for _, x := range lista {
		if x == v {
			return true
		}
	}
	return false
}
