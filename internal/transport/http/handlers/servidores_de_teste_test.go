package handlers

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/agenciabs7/kommohub/internal/domain/conversation"
)

// Os provedores externos como SERVIDORES, não como dublês de interface.
//
// A diferença importa e é a razão deste arquivo existir. Um dublê de
// conversation.WhatsAppProvider provaria que o código chamou EnviarTexto — que
// é o que nós mesmos mandamos ele chamar. Um servidor que fala o protocolo do
// uazapi prova o que saiu do processo: o JSON montado, o cabeçalho do token, a
// rota, o retry, o mapeamento de erro e a extração do id da resposta.
//
// Foi exatamente nessa faixa que os defeitos moraram. `notificar_equipe`
// devolvia sucesso porque, segundo a própria função, tinha sucesso — só que
// nenhuma requisição saía. Nenhum dublê de interface veria isso; um servidor
// que não recebe nada vê.
//
// Nada aqui exigiu mudança em produção: os três adapters já aceitam endereço
// arbitrário (Credenciais.URLServidor, kommo.ComBase, llm.NovoOpenAI).

// requisicao é o que um servidor de teste guarda de cada chamada recebida.
type requisicao struct {
	Metodo   string
	Caminho  string
	Token    string // o cabeçalho de autenticação, qualquer que seja o nome
	Corpo    []byte
	Consulta string
}

// JSON decodifica o corpo para o teste afirmar campo a campo, em vez de comparar
// texto — a ordem das chaves de um map em Go não é estável.
func (r requisicao) JSON(t *testing.T) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(r.Corpo, &m); err != nil {
		t.Fatalf("corpo da requisição para %s não é JSON: %v — corpo: %s", r.Caminho, err, r.Corpo)
	}
	return m
}

// gravador guarda o que o servidor recebeu. Com mutex porque a suíte roda sob
// -race e o tick dispara de mais de uma goroutine.
type gravadorDeChamadas struct {
	mu         sync.Mutex
	recebidas  []requisicao
	cabecalhos []string // nomes de cabeçalho a capturar como Token
	// aoReceber roda depois de registrar cada chamada, com quantas já
	// chegaram naquele caminho. Serve para o teste simular o que acontece
	// DURANTE o envio — um atendente assumindo a conversa entre a primeira e
	// a segunda mensagem. O gancho vive aqui de propósito: produção não ganha
	// ponto de injeção por causa de teste.
	aoReceber func(caminho string, n int)
	// baixados é o que o provedor falso buscou nas URLs de mídia que recebeu,
	// em ordem — a prova de que o arquivo chegava de fato.
	baixados [][]byte
	// midias é o que o uazapi falso entrega em /message/download, por id da
	// mensagem — a mídia que o lead mandou.
	midias map[string]midiaDeTeste
	// historicos é o chat que o uazapi falso guarda e devolve em
	// /message/find, por chatid — o atendimento que o número teve antes de a
	// conversa existir para nós. Chat sem histórico responde vazio.
	historicos map[string][]map[string]any
}

// chatNoAparelho grava o que o aparelho guarda do chat, da mais nova para a
// mais antiga, como o uazapi devolve.
func (g *gravadorDeChamadas) chatNoAparelho(chatid string, falas ...map[string]any) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.historicos == nil {
		g.historicos = map[string][]map[string]any{}
	}
	g.historicos[chatid] = falas
}

type midiaDeTeste struct {
	dados []byte
	mime  string
}

// oferecerMidia põe no uazapi falso o arquivo da mensagem que o lead mandou.
func (g *gravadorDeChamadas) oferecerMidia(id string, dados []byte, mime string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.midias == nil {
		g.midias = map[string]midiaDeTeste{}
	}
	g.midias[id] = midiaDeTeste{dados: dados, mime: mime}
}

// Baixados devolve o conteúdo de cada mídia que o provedor falso buscou.
func (g *gravadorDeChamadas) Baixados() [][]byte {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([][]byte(nil), g.baixados...)
}

// marcaDeArquivoRecusado faz o provedor falso recusar o arquivo que a contém —
// o formato que o provedor não aceita, descoberto só no envio.
const marcaDeArquivoRecusado = "ARQUIVO-RECUSADO"

// buscarMidiaComoProvedor faz o que o uazapi e a Meta fazem com o endereço
// que recebem: baixam o arquivo. Só endereços de servidor de teste são
// buscados (o S3 falso); os de exemplo de outros testes seguem sem busca.
// Devolve false quando o provedor recusaria a mídia.
func (g *gravadorDeChamadas) buscarMidiaComoProvedor(endereco string) bool {
	if !strings.HasPrefix(endereco, "http://127.0.0.1") {
		return true
	}
	resp, err := http.Get(endereco) //nolint:gosec // endereço do S3 falso da própria suíte
	if err != nil {
		return false
	}
	defer func() { _ = resp.Body.Close() }()
	dados, err := io.ReadAll(resp.Body)
	if err != nil || resp.StatusCode != http.StatusOK || strings.Contains(string(dados), marcaDeArquivoRecusado) {
		return false
	}
	g.mu.Lock()
	g.baixados = append(g.baixados, dados)
	g.mu.Unlock()
	return true
}

func (g *gravadorDeChamadas) registrar(r *http.Request, corpo []byte) {
	g.mu.Lock()
	defer g.mu.Unlock()
	token := ""
	for _, h := range g.cabecalhos {
		if v := r.Header.Get(h); v != "" {
			token = v
			break
		}
	}
	g.recebidas = append(g.recebidas, requisicao{
		Metodo: r.Method, Caminho: r.URL.Path, Token: token,
		Corpo: corpo, Consulta: r.URL.RawQuery,
	})
	if g.aoReceber != nil {
		n := 0
		for _, req := range g.recebidas {
			if req.Caminho == r.URL.Path {
				n++
			}
		}
		g.aoReceber(r.URL.Path, n)
	}
}

// Todas devolve tudo que chegou, em ordem.
func (g *gravadorDeChamadas) Todas() []requisicao {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]requisicao(nil), g.recebidas...)
}

// Em devolve as chamadas de um caminho. É o que separa "notifiquei a equipe" de
// "falei com o lead": as duas passam pela MESMA rota do provedor, e confundi-las
// é o bug do notificar_equipe ao contrário.
func (g *gravadorDeChamadas) Em(caminho string) []requisicao {
	var out []requisicao
	for _, r := range g.Todas() {
		if r.Caminho == caminho {
			out = append(out, r)
		}
	}
	return out
}

func (g *gravadorDeChamadas) Total() int { return len(g.Todas()) }

// UmaEm exige exatamente uma chamada no caminho e devolve. Falha com a lista do
// que chegou — "esperava 1, veio 0" sem dizer o que veio manda o próximo
// investigar do zero.
func (g *gravadorDeChamadas) UmaEm(t *testing.T, caminho string) requisicao {
	t.Helper()
	achadas := g.Em(caminho)
	if len(achadas) != 1 {
		t.Fatalf("queria 1 chamada em %s, vieram %d; recebidas: %s", caminho, len(achadas), g.resumo())
	}
	return achadas[0]
}

// NenhumaEm é a asserção do caminho triste, e é tão importante quanto a outra:
// o bug do notificar_equipe era uma entrega que NÃO acontecia.
func (g *gravadorDeChamadas) NenhumaEm(t *testing.T, caminho string) {
	t.Helper()
	if n := len(g.Em(caminho)); n != 0 {
		t.Fatalf("queria nenhuma chamada em %s, vieram %d; recebidas: %s", caminho, n, g.resumo())
	}
}

func (g *gravadorDeChamadas) resumo() string {
	var partes []string
	for _, r := range g.Todas() {
		partes = append(partes, r.Metodo+" "+r.Caminho)
	}
	if len(partes) == 0 {
		return "(nenhuma)"
	}
	return strings.Join(partes, ", ")
}

// ---------------------------------------------------------------- uazapi

// servidorUazapi sobe um servidor que fala o protocolo do provedor de WhatsApp
// e devolve as credenciais já apontadas para ele.
//
// O id da resposta é determinístico e crescente (wa-1, wa-2...) de propósito: é
// ele que precisa chegar em messages.external_id para o eco do webhook casar.
// Quando o envio descartava esse id, o eco voltava, não casava com nada, entrava
// na thread como fala HUMANA e assumia a conversa — calando a IA com a nossa
// própria mensagem.
func servidorUazapi(t *testing.T) (conversation.Credenciais, *gravadorDeChamadas) {
	t.Helper()
	g := &gravadorDeChamadas{cabecalhos: []string{"token", "admintoken"}}
	var n int

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		corpo := lerCorpo(t, r)
		g.registrar(r, corpo)

		switch r.URL.Path {
		case "/message/download":
			// Inline em base64, como o uazapi responde quando o arquivo é
			// pequeno. Mídia que o teste não ofereceu não existe.
			var pedido struct {
				ID string `json:"id"`
			}
			_ = json.Unmarshal(corpo, &pedido)
			g.mu.Lock()
			m, ok := g.midias[pedido.ID]
			g.mu.Unlock()
			if !ok {
				responderJSON(w, http.StatusNotFound, map[string]any{"error": "message not found"})
				return
			}
			responderJSON(w, http.StatusOK, map[string]any{"file": base64.StdEncoding.EncodeToString(m.dados), "mimetype": m.mime})
		case "/message/find":
			var pedido struct {
				Chatid string `json:"chatid"`
			}
			_ = json.Unmarshal(corpo, &pedido)
			g.mu.Lock()
			falas := g.historicos[pedido.Chatid]
			g.mu.Unlock()
			if falas == nil {
				falas = []map[string]any{}
			}
			responderJSON(w, http.StatusOK, map[string]any{
				"messages":   falas,
				"pagination": map[string]any{"limit": len(falas), "offset": 0, "hasMore": false},
			})
		case "/message/presence":
			// "Digitando" é enfeite: o provedor responde ok e a conversa
			// segue. O que o teste afirma é que ele saiu ANTES do texto.
			responderJSON(w, http.StatusOK, map[string]any{"ok": true})
		case "/send/text", "/send/media":
			// Números de teste para o caminho triste: 5599… o provedor
			// recusa (400); 5598… o número está desconectado (401).
			var pedido struct {
				Number string `json:"number"`
				File   string `json:"file"`
			}
			_ = json.Unmarshal(corpo, &pedido)
			switch {
			case r.URL.Path == "/send/media" && !g.buscarMidiaComoProvedor(pedido.File):
				responderJSON(w, http.StatusBadRequest, map[string]any{"error": "could not download or process media"})
				return
			case strings.HasPrefix(pedido.Number, "5599"):
				responderJSON(w, http.StatusBadRequest, map[string]any{"error": "número recusado pelo teste"})
				return
			case strings.HasPrefix(pedido.Number, "5598"):
				responderJSON(w, http.StatusUnauthorized, map[string]any{"error": "instância desconectada pelo teste"})
				return
			}
			g.mu.Lock()
			n++
			id := "wa-" + strconv.Itoa(n)
			g.mu.Unlock()
			responderJSON(w, http.StatusOK, map[string]any{"id": id})
		default:
			// Rota que o teste não previu não pode passar despercebida: um 404
			// silencioso vira "o envio falhou" sem dizer onde.
			t.Errorf("uazapi de teste recebeu rota não prevista: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)

	return conversation.Credenciais{
		URLServidor:   srv.URL,
		InstanceToken: "token-da-instancia-de-teste",
		AdminToken:    "token-de-admin-de-teste",
	}, g
}

// ---------------------------------------------------------------- OpenAI

// servidorOpenAI responde no formato de chat/completions, consumindo a fila de
// respostas em ordem (a última se repete). Exercita o pedirTexto real: montagem
// da requisição, parsing e contagem de tokens.
func servidorOpenAI(t *testing.T, respostas ...string) (string, *gravadorDeChamadas) {
	t.Helper()
	if len(respostas) == 0 {
		respostas = []string{"ok"}
	}
	g := &gravadorDeChamadas{cabecalhos: []string{"Authorization"}}
	var i int

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		corpo := lerCorpo(t, r)
		g.registrar(r, corpo)

		// GET /models é o que o testador de chave usa — a lista importa só
		// pelo tamanho.
		if strings.HasSuffix(r.URL.Path, "/models") {
			responderJSON(w, http.StatusOK, map[string]any{
				"data": []any{map[string]any{"id": "gpt-4o-mini"}, map[string]any{"id": "gpt-4o"}},
			})
			return
		}
		// O Whisper: multipart com o áudio, devolve o texto.
		if strings.HasSuffix(r.URL.Path, "/audio/transcriptions") {
			responderJSON(w, http.StatusOK, map[string]any{"text": "transcrição de teste"})
			return
		}
		// A OpenAI recusa parâmetro que não conhece — e "thinking" é da
		// DeepSeek. Recusar aqui, como a API de verdade recusa, transforma todo
		// teste que usa comIA numa guarda: se o dialeto da DeepSeek vazar para
		// uma conta que ficou na OpenAI, o turno quebra e o teste vê.
		if strings.Contains(string(corpo), `"thinking"`) {
			t.Errorf("a OpenAI recebeu \"thinking\", parâmetro da DeepSeek: %s", corpo)
			responderJSON(w, http.StatusBadRequest, map[string]any{"error": map[string]any{
				"message": "Unrecognized request argument supplied: thinking",
			}})
			return
		}

		g.mu.Lock()
		texto := respostas[min(i, len(respostas)-1)]
		i++
		g.mu.Unlock()

		responderJSON(w, http.StatusOK, respostaDeChat(texto))
	}))
	t.Cleanup(srv.Close)
	return srv.URL, g
}

// prefixoDeFerramentas marca, na fila de respostas de um servidor de chat,
// uma volta em que o modelo CHAMA ferramentas em vez de responder texto.
const prefixoDeFerramentas = "\x00ferramentas:"

// chamadaRoteirizada é uma ferramenta que o modelo "decide" chamar no roteiro.
type chamadaRoteirizada struct {
	Nome string `json:"nome"`
	Args string `json:"args"`
}

// chamarFerramentas monta a volta roteirizada: o servidor devolve tool_calls,
// no formato do Chat Completions, e o laço do agente executa cada uma.
func chamarFerramentas(chamadas ...chamadaRoteirizada) string {
	b, _ := json.Marshal(chamadas)
	return prefixoDeFerramentas + string(b)
}

func respostaDeChat(texto string) map[string]any {
	mensagem := map[string]any{"role": "assistant", "content": texto}
	if strings.HasPrefix(texto, prefixoDeFerramentas) {
		var chamadas []chamadaRoteirizada
		_ = json.Unmarshal([]byte(strings.TrimPrefix(texto, prefixoDeFerramentas)), &chamadas)
		var tcs []any
		for i, c := range chamadas {
			tcs = append(tcs, map[string]any{
				"id": "call_" + strconv.Itoa(i+1), "type": "function",
				"function": map[string]any{"name": c.Nome, "arguments": c.Args},
			})
		}
		mensagem = map[string]any{"role": "assistant", "content": nil, "tool_calls": tcs}
	}
	fim := "stop"
	if strings.HasPrefix(texto, prefixoDeCorte) {
		fim = "length"
		mensagem = map[string]any{"role": "assistant", "content": strings.TrimPrefix(texto, prefixoDeCorte)}
	}
	return map[string]any{
		"choices": []any{map[string]any{"message": mensagem, "finish_reason": fim}},
		"usage":   map[string]any{"prompt_tokens": 10, "completion_tokens": 5},
	}
}

// prefixoDeCorte marca, no roteiro, a resposta que o servidor corta no teto
// de tokens (finish_reason "length").
const prefixoDeCorte = "\x00cortada:"

// ---------------------------------------------------------------- DeepSeek

// servidorDeepSeek fala o Chat Completions da DeepSeek — e RECUSA o que ela
// recusa. É o que prova, pela pilha inteira, que o adapter desliga o
// raciocínio e manda content em toda mensagem do assistente: um servidor que
// aceitasse tudo provaria só o que mandamos.
func servidorDeepSeek(t *testing.T, respostas ...string) (string, *gravadorDeChamadas) {
	t.Helper()
	if len(respostas) == 0 {
		respostas = []string{"ok"}
	}
	g := &gravadorDeChamadas{cabecalhos: []string{"Authorization"}}
	var i int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		corpo := lerCorpo(t, r)
		g.registrar(r, corpo)
		if strings.HasSuffix(r.URL.Path, "/models") {
			responderJSON(w, http.StatusOK, map[string]any{
				"data": []any{map[string]any{"id": "deepseek-flash"}, map[string]any{"id": "deepseek-v4-pro"}},
			})
			return
		}
		if strings.Contains(r.URL.Path, "/audio/") {
			t.Errorf("a DeepSeek recebeu pedido de áudio (%s) — a transcrição é da OpenAI", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		var pedido map[string]any
		_ = json.Unmarshal(corpo, &pedido)
		if _, ok := pedido["prompt_cache_key"]; ok {
			t.Errorf("prompt_cache_key foi para a DeepSeek: %s", corpo)
		}
		pensando := true
		if th, ok := pedido["thinking"].(map[string]any); ok && th["type"] == "disabled" {
			pensando = false
		}
		msgs, _ := pedido["messages"].([]any)
		for _, m := range msgs {
			msg, _ := m.(map[string]any)
			if msg["role"] != "assistant" {
				continue
			}
			if _, ok := msg["content"]; !ok {
				responderJSON(w, http.StatusBadRequest, map[string]any{"error": map[string]any{"message": "missing field content"}})
				return
			}
			if _, temTools := pedido["tools"]; temTools && pensando {
				if _, ok := msg["reasoning_content"]; !ok {
					responderJSON(w, http.StatusBadRequest, map[string]any{"error": map[string]any{"message": "Missing reasoning_content"}})
					return
				}
			}
		}
		g.mu.Lock()
		texto := respostas[min(i, len(respostas)-1)]
		i++
		g.mu.Unlock()
		responderJSON(w, http.StatusOK, respostaDeChat(texto))
	}))
	t.Cleanup(srv.Close)
	return srv.URL, g
}

// ---------------------------------------------------------------- Hermes

// chaveAdminHermesDeTeste é a chave de administrador do LiteLLM falso.
const chaveAdminHermesDeTeste = "sk-admin-de-teste"

// servidorHermes fala como o LiteLLM do Hermes: lista os modelos e responde o
// Chat Completions — RECUSANDO o que o LiteLLM sem drop_params recusa e a
// mensagem do assistente sem content. A resposta de texto vem com o
// raciocínio do Qwen na frente, para provar que ele não chega ao lead.
func servidorHermes(t *testing.T, respostas ...string) (string, *gravadorDeChamadas) {
	t.Helper()
	if len(respostas) == 0 {
		respostas = []string{"ok"}
	}
	g := &gravadorDeChamadas{cabecalhos: []string{"Authorization"}}
	var i, geradas int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		corpo := lerCorpo(t, r)
		g.registrar(r, corpo)
		// A administração das chaves (a geração automática por conta): só com
		// a chave de administrador, e a chave criada só chama modelos.
		if r.URL.Path == "/key/generate" || r.URL.Path == "/key/delete" {
			if r.Header.Get("Authorization") != "Bearer "+chaveAdminHermesDeTeste {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			var pedido map[string]any
			_ = json.Unmarshal(corpo, &pedido)
			if r.URL.Path == "/key/delete" {
				responderJSON(w, http.StatusOK, map[string]any{"deleted_keys": pedido["key_aliases"]})
				return
			}
			if pedido["key_type"] != "llm_api" {
				t.Errorf("chave gerada sem key_type llm_api: %s", corpo)
			}
			g.mu.Lock()
			geradas++
			n := geradas
			g.mu.Unlock()
			responderJSON(w, http.StatusOK, map[string]any{"key": "sk-gerada-" + strconv.Itoa(n), "key_alias": pedido["key_alias"]})
			return
		}
		if strings.HasSuffix(r.URL.Path, "/models") {
			responderJSON(w, http.StatusOK, map[string]any{
				"data": []any{map[string]any{"id": "qwen3.6-35b"}, map[string]any{"id": "qwen-rapido"}, map[string]any{"id": "bge-embedding"}},
			})
			return
		}
		// O Whisper da instalação, pelo apelido whisper-1. A chave
		// sk-sem-whisper faz o LiteLLM recusar, para o teste da reserva.
		if strings.HasSuffix(r.URL.Path, "/audio/transcriptions") {
			if r.Header.Get("Authorization") == "Bearer sk-sem-whisper" {
				responderJSON(w, http.StatusBadRequest, map[string]any{"error": map[string]any{"message": "model not found"}})
				return
			}
			responderJSON(w, http.StatusOK, map[string]any{"text": " transcrição do Hermes "})
			return
		}
		var pedido map[string]any
		_ = json.Unmarshal(corpo, &pedido)
		liberados, _ := pedido["allowed_openai_params"].([]any)
		for _, proibido := range []string{"prompt_cache_key", "reasoning_effort", "max_completion_tokens", "thinking"} {
			if proibido == "reasoning_effort" && slices.Contains(liberados, any("reasoning_effort")) {
				continue // o LiteLLM deixa passar o que o pedido libera
			}
			if _, ok := pedido[proibido]; ok {
				responderJSON(w, http.StatusBadRequest, map[string]any{"error": map[string]any{"message": "unsupported param " + proibido}})
				return
			}
		}
		msgs, _ := pedido["messages"].([]any)
		for _, m := range msgs {
			if msg, _ := m.(map[string]any); msg["role"] == "assistant" {
				if _, ok := msg["content"]; !ok {
					responderJSON(w, http.StatusBadRequest, map[string]any{"error": map[string]any{"message": "assistant message without content"}})
					return
				}
			}
		}
		g.mu.Lock()
		texto := respostas[min(i, len(respostas)-1)]
		i++
		g.mu.Unlock()
		resposta := respostaDeChat(texto)
		if !strings.HasPrefix(texto, prefixoDeFerramentas) && !strings.HasPrefix(texto, prefixoDeCorte) {
			resposta = respostaDeChat("<think>o lead quer uma resposta curta</think>\n" + texto)
		}
		responderJSON(w, http.StatusOK, resposta)
	}))
	t.Cleanup(srv.Close)
	return srv.URL, g
}

// ---------------------------------------------------------------- catálogo MCP

// ferramentasDoCatalogoDeTexto: o catálogo que só aceita texto livre.
var ferramentasDoCatalogoDeTexto = []any{map[string]any{
	"name": "buscar_produtos", "description": "busca no catálogo de produtos",
	"inputSchema": map[string]any{"type": "object", "properties": map[string]any{"query": map[string]any{"type": "string"}}},
}}

// ferramentasDoCatalogoTipado é o formato do servidor MCP real da Sonhar
// (sonhar-lp, whatsapp-agent/src/mcp/schemas.ts): busca com texto livre E
// filtros tipados, e a consulta de detalhe de um item.
var ferramentasDoCatalogoTipado = []any{
	map[string]any{"name": "search_products", "description": "Busca produtos publicados do catálogo.",
		"inputSchema": map[string]any{"type": "object", "properties": map[string]any{
			"query": map[string]any{"type": "string", "minLength": 1, "maxLength": 500, "description": "Busca em linguagem natural."},
			"categories": map[string]any{"type": "array", "maxItems": 6, "description": "Categorias do catálogo.",
				"items": map[string]any{"type": "string", "enum": []string{"COLCHAO", "CAMA_BOX", "CABECEIRA", "SOFA", "TRAVESSEIRO", "ACESSORIO"}}},
			"sizeLabel":   map[string]any{"type": "string", "enum": []string{"SOLTEIRO", "CASAL", "QUEEN", "KING", "SUPER_KING"}},
			"firmness":    map[string]any{"type": "string", "enum": []string{"MACIO", "MEDIO", "FIRME"}},
			"priceMax":    map[string]any{"type": "integer", "minimum": 0},
			"_senderRole": map[string]any{"type": "string", "enum": []string{"broker", "lead"}},
		}}},
	map[string]any{"name": "get_product_details", "description": "Detalhe completo de um produto publicado.",
		"inputSchema": map[string]any{"type": "object", "properties": map[string]any{
			"codeOrSlug":  map[string]any{"type": "string", "description": "Código SC-NNN ou slug do produto publicado."},
			"_senderRole": map[string]any{"type": "string", "enum": []string{"broker", "lead"}},
		}, "required": []string{"codeOrSlug"}}},
	map[string]any{"name": "publish_property", "description": "Publica um rascunho"},
}

// servidorMCPCom fala o mínimo do transporte HTTP do MCP (initialize,
// tools/list e tools/call) por baixo do cliente mcp.New de PRODUÇÃO, anuncia
// as ferramentas que o teste quiser e devolve sempre o mesmo resultado — ou,
// com foraDoAr, responde 503 a tudo.
func servidorMCPCom(t *testing.T, ferramentas []any, resultado string, foraDoAr bool) (string, *gravadorDeChamadas) {
	t.Helper()
	g := &gravadorDeChamadas{cabecalhos: []string{"Authorization"}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if foraDoAr {
			http.Error(w, "indisponível", http.StatusServiceUnavailable)
			return
		}
		corpo := lerCorpo(t, r)
		var req struct {
			ID     any    `json:"id"`
			Method string `json:"method"`
		}
		_ = json.Unmarshal(corpo, &req)
		// O gravador registra pelo MÉTODO, que é o que o teste afirma: a
		// banca consultou (tools/call), e não só abriu sessão.
		r.URL.Path = "/" + req.Method
		g.registrar(r, corpo)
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
			resposta["result"] = map[string]any{"tools": ferramentas}
		case "tools/call":
			resposta["result"] = map[string]any{"content": []any{map[string]any{"type": "text", "text": resultado}}}
		}
		responderJSON(w, http.StatusOK, resposta)
	}))
	t.Cleanup(srv.Close)
	return srv.URL, g
}

// ---------------------------------------------------------------- auxiliares

func lerCorpo(t *testing.T, r *http.Request) []byte {
	t.Helper()
	if r.Body == nil {
		return nil
	}
	defer func() { _ = r.Body.Close() }()
	b, err := io.ReadAll(r.Body)
	if err != nil {
		t.Fatalf("lendo o corpo de %s: %v", r.URL.Path, err)
	}
	return b
}

func responderJSON(w http.ResponseWriter, status int, corpo any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(corpo)
}

// ---------------------------------------------------------------- Kommo

// leadDeTeste é um card no CRM de mentira: id, quando nasceu e onde está.
type leadDeTeste struct {
	ID           int64
	CriadoUnix   int64
	EtapaExterna int64
	FunilExterno int64
	Campos       map[int64]string // o que a ficha do card já tem, por campo
	ContatoID    int64            // o contato principal do card (0 = sem contato)
}

// cenarioKommo é o que o CRM "tem" quando o teste começa.
//
// Leads aceita mais de um card para o MESMO telefone, com datas diferentes —
// é o único jeito de exercitar a regra do card mais antigo pelo caminho real
// da automação, que resolve contato → cards → mais antigo antes de escrever.
type cenarioKommo struct {
	ContatoID int64
	Telefone  string
	Leads     []leadDeTeste

	// FalharEscritas faz todo PATCH responder 400 — o CRM recusando a escrita.
	// 400 e não 500 de propósito: 5xx é retentável e o adapter esperaria os
	// backoffs de verdade; o que o teste quer é a FALHA, não a espera.
	FalharEscritas bool

	// NovoLeadID é o id que o /leads/complex devolve (0 → 7700001). O card
	// criado passa a existir para o GET /leads/{id}, no funil/etapa pedidos.
	NovoLeadID int64
	// RecusarCardCompleto faz o /leads/complex responder 400 quando o pedido
	// traz campos no card — o Kommo recusando um valor que não aceita.
	RecusarCardCompleto bool
	// RecusarCard faz o /leads/complex responder 400 a todo pedido — o Kommo
	// não deixando criar card nenhum.
	RecusarCard bool
}

// servidorKommo fala o protocolo do CRM nas rotas que as automações usam, por
// baixo do cliente kommo.New de PRODUÇÃO (apontado via kommo.ComBase).
func servidorKommo(t *testing.T, cenario cenarioKommo) (string, *gravadorDeChamadas) {
	t.Helper()
	g := &gravadorDeChamadas{cabecalhos: []string{"Authorization"}}

	var mu sync.Mutex
	leadPorID := map[int64]leadDeTeste{}
	for _, l := range cenario.Leads {
		leadPorID[l.ID] = l
	}

	mux := http.NewServeMux()

	// Busca de contatos por telefone: um contato, com o telefone no campo PHONE.
	// Sem ContatoID, o número não existe no CRM.
	mux.HandleFunc("/api/v4/contacts", func(w http.ResponseWriter, r *http.Request) {
		if cenario.ContatoID == 0 {
			responderJSON(w, http.StatusOK, map[string]any{"_embedded": map[string]any{"contacts": []any{}}})
			return
		}
		responderJSON(w, http.StatusOK, map[string]any{
			"_embedded": map[string]any{"contacts": []any{map[string]any{
				"id":   cenario.ContatoID,
				"name": "Contato de Teste",
				"custom_fields_values": []any{map[string]any{
					"field_code": "PHONE",
					"values":     []any{map[string]any{"value": cenario.Telefone}},
				}},
			}}},
		})
	})

	// O contato com os vínculos de card (with=leads). PATCH é campo de contato.
	mux.HandleFunc("/api/v4/contacts/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPatch {
			if cenario.FalharEscritas {
				responderJSON(w, http.StatusBadRequest, map[string]any{"title": "recusado de propósito pelo teste"})
				return
			}
			responderJSON(w, http.StatusOK, map[string]any{})
			return
		}
		var links []any
		for _, l := range cenario.Leads {
			links = append(links, map[string]any{"id": l.ID})
		}
		responderJSON(w, http.StatusOK, map[string]any{
			"id":        cenario.ContatoID,
			"_embedded": map[string]any{"leads": links},
		})
	})

	// Lote de datas (GET /leads) e o card individual (GET/PATCH /leads/{id}).
	mux.HandleFunc("/api/v4/leads", func(w http.ResponseWriter, r *http.Request) {
		var itens []any
		for _, l := range cenario.Leads {
			itens = append(itens, map[string]any{"id": l.ID, "created_at": l.CriadoUnix})
		}
		responderJSON(w, http.StatusOK, map[string]any{"_embedded": map[string]any{"leads": itens}})
	})
	// Criação de card com contato embutido. Guarda o card para o GET
	// seguinte achar o funil/etapa em que ele nasceu.
	mux.HandleFunc("/api/v4/leads/complex", func(w http.ResponseWriter, r *http.Request) {
		var pedido []struct {
			PipelineID int64            `json:"pipeline_id"`
			StatusID   int64            `json:"status_id"`
			Campos     []map[string]any `json:"custom_fields_values"`
		}
		_ = json.Unmarshal(lerCorpo(t, r), &pedido)
		if len(pedido) != 1 {
			responderJSON(w, http.StatusBadRequest, map[string]any{"title": "pedido sem card"})
			return
		}
		if cenario.RecusarCard || cenario.RecusarCardCompleto && len(pedido[0].Campos) > 0 {
			responderJSON(w, http.StatusBadRequest, map[string]any{"title": "recusado de propósito pelo teste"})
			return
		}
		id := cenario.NovoLeadID
		if id == 0 {
			id = 7700001
		}
		etapa, funil := pedido[0].StatusID, pedido[0].PipelineID
		if etapa == 0 {
			etapa, funil = 1, 1 // a entrada do funil principal, que o teste não mapeia
		}
		mu.Lock()
		leadPorID[id] = leadDeTeste{ID: id, CriadoUnix: time.Now().Unix(), EtapaExterna: etapa, FunilExterno: funil, ContatoID: 880001}
		mu.Unlock()
		responderJSON(w, http.StatusOK, []any{map[string]any{"id": id, "contact_id": 1}})
	})
	mux.HandleFunc("/api/v4/leads/", func(w http.ResponseWriter, r *http.Request) {
		// Nota no card (POST /leads/{id}/notes): o corpo é uma lista.
		if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/notes") {
			responderJSON(w, http.StatusOK, map[string]any{"_embedded": map[string]any{"notes": []any{map[string]any{"id": 1}}}})
			return
		}
		if r.Method == http.MethodPatch {
			if cenario.FalharEscritas {
				responderJSON(w, http.StatusBadRequest, map[string]any{"title": "recusado de propósito pelo teste"})
				return
			}
			responderJSON(w, http.StatusOK, map[string]any{})
			return
		}
		id := idDoCaminho(r.URL.Path)
		mu.Lock()
		l, ok := leadPorID[id]
		mu.Unlock()
		if !ok {
			responderJSON(w, http.StatusNotFound, map[string]any{})
			return
		}
		var campos []any
		for campo, valor := range l.Campos {
			campos = append(campos, map[string]any{"field_id": campo, "values": []any{map[string]any{"value": valor}}})
		}
		var contatos []any
		if l.ContatoID != 0 {
			contatos = append(contatos, map[string]any{"id": l.ContatoID, "is_main": true})
		}
		responderJSON(w, http.StatusOK, map[string]any{
			"id": l.ID, "status_id": l.EtapaExterna, "pipeline_id": l.FunilExterno,
			"created_at": l.CriadoUnix, "custom_fields_values": campos,
			"_embedded": map[string]any{"contacts": contatos},
		})
	})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		corpo := lerCorpo(t, r)
		g.registrar(r, corpo)
		r.Body = io.NopCloser(bytes.NewReader(corpo)) // a rota também lê
		mux.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv.URL, g
}

// idDoCaminho extrai o id numérico do fim de /api/v4/leads/123.
func idDoCaminho(caminho string) int64 {
	partes := strings.Split(strings.TrimRight(caminho, "/"), "/")
	n, _ := strconv.ParseInt(partes[len(partes)-1], 10, 64)
	return n
}

// oggDeTeste fabrica o menor Ogg que DuracaoDeAudio sabe ler: a assinatura e a
// granulação da (única) página. 48 kHz é fixo no Opus, então segundos×48000.
func oggDeTeste(segundos int) []byte {
	pagina := make([]byte, 27)
	copy(pagina, "OggS")
	binary.LittleEndian.PutUint64(pagina[6:14], uint64(segundos)*48000)
	return pagina
}

// servidorElevenLabs fala o protocolo de TTS da ElevenLabs: síntese com voz no
// caminho e formato na query, e a listagem de vozes que o Testar usa. A
// asserção do protocolo mora DENTRO do servidor — o que se prova é a
// requisição que saiu do processo.
func servidorElevenLabs(t *testing.T) (string, *gravadorDeChamadas) {
	t.Helper()
	g := &gravadorDeChamadas{cabecalhos: []string{"xi-api-key"}}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		g.registrar(r, lerCorpo(t, r))
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/voices":
			responderJSON(w, http.StatusOK, map[string]any{
				"voices": []any{map[string]any{"voice_id": "a"}, map[string]any{"voice_id": "b"}},
			})
		case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/text-to-speech/"):
			if got := r.URL.Query().Get("output_format"); got != "opus_48000_64" {
				t.Errorf("output_format = %q, queria opus_48000_64 (o formato de nota de voz)", got)
			}
			w.Header().Set("Content-Type", "audio/ogg")
			_, _ = w.Write(oggDeTeste(3))
		default:
			t.Errorf("rota inesperada no servidor da ElevenLabs: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	return srv.URL, g
}

// servidorElevenLabsQueFalha responde 500 em tudo — o caminho triste da
// síntese, que NUNCA pode calar o lead.
func servidorElevenLabsQueFalha(t *testing.T) (string, *gravadorDeChamadas) {
	t.Helper()
	g := &gravadorDeChamadas{cabecalhos: []string{"xi-api-key"}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		g.registrar(r, lerCorpo(t, r))
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(srv.Close)
	return srv.URL, g
}
