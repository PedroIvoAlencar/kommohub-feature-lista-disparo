package mcp

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// servidorFalso implementa o mínimo do transporte HTTP do MCP: initialize,
// tools/list e tools/call, com as ferramentas e respostas que o teste mandar.
func servidorFalso(t *testing.T, ferramentas []map[string]any, aoChamar func(nome string, args map[string]any) string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		corpo, _ := io.ReadAll(r.Body)
		var req struct {
			ID     any            `json:"id"`
			Method string         `json:"method"`
			Params map[string]any `json:"params"`
		}
		if err := json.Unmarshal(corpo, &req); err != nil {
			t.Errorf("corpo ilegível: %v", err)
		}
		if req.Method == "notifications/initialized" {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		resposta := map[string]any{"jsonrpc": "2.0", "id": req.ID}
		switch req.Method {
		case "initialize":
			w.Header().Set("Mcp-Session-Id", "sessao-teste")
			resposta["result"] = map[string]any{"protocolVersion": "2025-03-26"}
		case "tools/list":
			if r.Header.Get("Mcp-Session-Id") != "sessao-teste" {
				t.Error("tools/list sem o Mcp-Session-Id aprendido no initialize")
			}
			resposta["result"] = map[string]any{"tools": ferramentas}
		case "tools/call":
			nome, _ := req.Params["name"].(string)
			args, _ := req.Params["arguments"].(map[string]any)
			resposta["result"] = map[string]any{
				"content": []map[string]any{{"type": "text", "text": aoChamar(nome, args)}},
			}
		default:
			t.Errorf("método inesperado: %s", req.Method)
		}
		_ = json.NewEncoder(w).Encode(resposta)
	}))
}

// consulta é o argumento no formato de antes: texto livre em "consulta".
func consulta(texto string) json.RawMessage {
	b, _ := json.Marshal(map[string]string{"consulta": texto})
	return b
}

func TestBuscarProdutos_EscolheFerramentaEEncaixaConsulta(t *testing.T) {
	ferramentas := []map[string]any{
		{"name": "listar_pedidos", "description": "pedidos em aberto",
			"inputSchema": map[string]any{"type": "object", "properties": map[string]any{"status": map[string]any{"type": "string"}}}},
		{"name": "buscar_produtos", "description": "busca no catálogo de produtos",
			"inputSchema": map[string]any{"type": "object", "properties": map[string]any{"query": map[string]any{"type": "string"}}}},
	}
	srv := servidorFalso(t, ferramentas, func(nome string, args map[string]any) string {
		if nome != "buscar_produtos" {
			t.Errorf("chamou %q, queria buscar_produtos", nome)
		}
		if args["query"] != "casa 3 quartos em Betim" {
			t.Errorf("argumentos = %v, a consulta não foi encaixada em `query`", args)
		}
		return "Casa 3 quartos, Betim, R$ 210.000 — disponível"
	})
	defer srv.Close()

	catalogo := New(slog.New(slog.NewTextHandler(io.Discard, nil)))(srv.URL, "")
	texto, _, err := catalogo.Buscar(context.Background(), consulta("casa 3 quartos em Betim"))
	if err != nil {
		t.Fatalf("buscar: %v", err)
	}
	if !strings.Contains(texto, "R$ 210.000") {
		t.Errorf("resultado = %q, queria o texto do catálogo", texto)
	}
}

func TestBuscarProdutos_ServidorDeFerramentaUnica(t *testing.T) {
	// O caso comum de catálogo dedicado: uma ferramenta só, nome qualquer,
	// schema com propriedade fora da lista de preferidas.
	ferramentas := []map[string]any{
		{"name": "consultar", "description": "consulta o acervo",
			"inputSchema": map[string]any{"type": "object", "properties": map[string]any{"descricao": map[string]any{"type": "string"}}}},
	}
	srv := servidorFalso(t, ferramentas, func(nome string, args map[string]any) string {
		if args["descricao"] != "chácara" {
			t.Errorf("argumentos = %v, queria a consulta na única propriedade string", args)
		}
		return "2 chácaras disponíveis"
	})
	defer srv.Close()

	catalogo := New(slog.New(slog.NewTextHandler(io.Discard, nil)))(srv.URL, "tok")
	texto, _, err := catalogo.Buscar(context.Background(), consulta("chácara"))
	if err != nil || texto != "2 chácaras disponíveis" {
		t.Fatalf("texto=%q err=%v", texto, err)
	}
}

func TestFerramentas_ListaEEscolhe(t *testing.T) {
	ferramentas := []map[string]any{
		{"name": "ping", "description": "vida"},
		{"name": "search_products", "description": "product search",
			"inputSchema": map[string]any{"type": "object"}},
	}
	srv := servidorFalso(t, ferramentas, func(string, map[string]any) string { return "" })
	defer srv.Close()

	todas, escolhida, err := New(slog.New(slog.NewTextHandler(io.Discard, nil)))(srv.URL, "").Ferramentas(context.Background())
	if err != nil {
		t.Fatalf("ferramentas: %v", err)
	}
	if len(todas) != 2 || escolhida != "search_products" {
		t.Errorf("todas=%v escolhida=%q, queria search_products entre 2", todas, escolhida)
	}
}

func TestBuscarProdutos_RespostaSSE(t *testing.T) {
	// Transporte HTTP do MCP pode responder text/event-stream mesmo para uma
	// requisição única — o JSON vem dentro de `data:`.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		corpo, _ := io.ReadAll(r.Body)
		var req struct {
			ID     any    `json:"id"`
			Method string `json:"method"`
		}
		_ = json.Unmarshal(corpo, &req)
		if req.Method == "notifications/initialized" {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		var resultado any
		switch req.Method {
		case "initialize":
			resultado = map[string]any{"protocolVersion": "2025-03-26"}
		case "tools/list":
			resultado = map[string]any{"tools": []map[string]any{{"name": "buscar", "description": "busca produtos"}}}
		case "tools/call":
			resultado = map[string]any{"content": []map[string]any{{"type": "text", "text": "achei 1"}}}
		}
		bruto, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": resultado})
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("event: message\ndata: " + string(bruto) + "\n\n"))
	}))
	defer srv.Close()

	texto, _, err := New(slog.New(slog.NewTextHandler(io.Discard, nil)))(srv.URL, "").Buscar(context.Background(), consulta("qualquer"))
	if err != nil || texto != "achei 1" {
		t.Fatalf("texto=%q err=%v", texto, err)
	}
}

// O cenário do servidor imobiliário REAL que expôs dois defeitos de uma vez:
// a descrição de get_property_details fala de imóvel e roubava a escolha de
// search_properties, e a chamada era recusada sem o _senderRole obrigatório.
func TestBuscarProdutos_ServidorImobiliarioReal(t *testing.T) {
	ferramentas := []map[string]any{
		{"name": "get_property_details", "description": "detalhes completos de um imóvel",
			"inputSchema": map[string]any{"type": "object",
				"properties": map[string]any{
					"codeOrSlug":  map[string]any{"type": "string"},
					"_senderRole": map[string]any{"type": "string", "enum": []string{"broker", "lead"}},
				},
				"required": []string{"codeOrSlug", "_senderRole"}}},
		{"name": "search_properties", "description": "busca imóveis por texto",
			"inputSchema": map[string]any{"type": "object",
				"properties": map[string]any{
					"query":       map[string]any{"type": "string"},
					"_senderRole": map[string]any{"type": "string", "enum": []string{"broker", "lead"}},
				},
				"required": []string{"_senderRole"}}},
		{"name": "publish_property", "description": "publica um imóvel"},
	}
	srv := servidorFalso(t, ferramentas, func(nome string, args map[string]any) string {
		if nome != "search_properties" {
			t.Errorf("chamou %q, o NOME com busca devia vencer a descrição com imóvel", nome)
		}
		if args["query"] != "NT-150" {
			t.Errorf("args = %v, a consulta não foi para `query`", args)
		}
		if args["_senderRole"] != "lead" {
			t.Errorf("args = %v, o enum obrigatório devia vir preenchido com lead", args)
		}
		// Guarda de regressão: quem manda só texto continua mandando EXATAMENTE
		// o que mandava antes dos filtros tipados — nada a mais.
		if len(args) != 2 {
			t.Errorf("args = %v, queria só query e _senderRole", args)
		}
		return "NT-150 — Casa pré-moldada 150m², R$ 189.000"
	})
	defer srv.Close()

	catalogo := New(slog.New(slog.NewTextHandler(io.Discard, nil)))(srv.URL, "tok")
	texto, _, err := catalogo.Buscar(context.Background(), consulta("NT-150"))
	if err != nil {
		t.Fatalf("buscar: %v", err)
	}
	if !strings.Contains(texto, "NT-150") {
		t.Errorf("resultado = %q", texto)
	}
}

func TestBuscarProdutos_SemFerramentaDeBusca(t *testing.T) {
	ferramentas := []map[string]any{
		{"name": "ping", "description": "vida"},
		{"name": "reboot", "description": "reinicia"},
	}
	srv := servidorFalso(t, ferramentas, func(string, map[string]any) string { return "" })
	defer srv.Close()

	_, _, err := New(slog.New(slog.NewTextHandler(io.Discard, nil)))(srv.URL, "").Buscar(context.Background(), consulta("x"))
	if err == nil || !strings.Contains(err.Error(), "não anuncia") {
		t.Fatalf("err=%v, queria recusa por falta de ferramenta de busca", err)
	}
}
