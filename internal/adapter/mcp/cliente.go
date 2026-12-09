// Package mcp fala Model Context Protocol (transporte HTTP) com o servidor de
// catálogo que o cliente da agência plugar — ERP, site, o que for. O agente só
// conhece a porta agent.CatalogoRemoto; o JSON-RPC morre aqui.
package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/agenciabs7/kommohub/internal/domain/agent"
)

// New devolve a fábrica que os handlers usam: uma conexão por conta, montada na
// hora da chamada com a URL e o token que estiverem gravados.
func New(log *slog.Logger) func(url, token string) agent.CatalogoRemoto {
	return func(url, token string) agent.CatalogoRemoto {
		return &cliente{
			url: strings.TrimSpace(url), token: strings.TrimSpace(token), log: log,
			http: &http.Client{Timeout: 25 * time.Second},
		}
	}
}

type cliente struct {
	url    string
	token  string
	log    *slog.Logger
	http   *http.Client
	sessao string // Mcp-Session-Id que alguns servidores emitem no initialize
	// proximoID numera as requisições JSON-RPC. É campo, não global: cada turno
	// monta o próprio cliente pela fábrica e o usa sequencialmente.
	proximoID int
}

// tetoResposta limita o que volta ao contexto do modelo. Um catálogo que
// despeja o estoque inteiro estouraria a janela e o custo do turno.
const tetoResposta = 6000

type ferramentaMCP struct {
	Nome      string
	Descricao string
	Schema    json.RawMessage
}

func (c *cliente) Descrever(ctx context.Context) (agent.DescricaoDoCatalogo, error) {
	fs, err := c.iniciarEListar(ctx)
	if err != nil {
		return agent.DescricaoDoCatalogo{}, err
	}
	busca := escolherFerramenta(fs)
	if busca == nil {
		return agent.DescricaoDoCatalogo{}, errSemBusca
	}
	d := agent.DescricaoDoCatalogo{Busca: paraOModelo(busca)}
	if det := escolherDetalhe(fs, busca); det != nil {
		f := paraOModelo(det)
		d.Detalhe = &f
	}
	return d, nil
}

func (c *cliente) Buscar(ctx context.Context, argumentos json.RawMessage) (string, []string, error) {
	fs, err := c.iniciarEListar(ctx)
	if err != nil {
		return "", nil, err
	}
	alvo := escolherFerramenta(fs)
	if alvo == nil {
		return "", nil, errSemBusca
	}
	args, descartados := argumentosParaOServidor(alvo.Schema, argumentos)
	texto, err := c.chamarFerramenta(ctx, alvo.Nome, args)
	return texto, descartados, err
}

func (c *cliente) Detalhar(ctx context.Context, argumentos json.RawMessage) (string, []string, error) {
	fs, err := c.iniciarEListar(ctx)
	if err != nil {
		return "", nil, err
	}
	alvo := escolherDetalhe(fs, escolherFerramenta(fs))
	if alvo == nil {
		return "", nil, fmt.Errorf("o servidor MCP não oferece consulta de detalhe de um item")
	}
	args, descartados := argumentosParaOServidor(alvo.Schema, argumentos)
	texto, err := c.chamarFerramenta(ctx, alvo.Nome, args)
	return texto, descartados, err
}

var errSemBusca = fmt.Errorf("o servidor MCP não anuncia nenhuma ferramenta de busca — confira o endereço nas Configurações")

// chamarFerramenta roda uma ferramenta do servidor e junta o texto que ela
// devolve, no teto que cabe no contexto do modelo.
func (c *cliente) chamarFerramenta(ctx context.Context, nome string, args map[string]any) (string, error) {
	var res struct {
		IsError bool `json:"isError"`
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	}
	if err := c.chamar(ctx, "tools/call", map[string]any{"name": nome, "arguments": args}, &res); err != nil {
		return "", err
	}

	var b strings.Builder
	for _, ct := range res.Content {
		if ct.Type != "text" || ct.Text == "" {
			continue
		}
		if b.Len() > 0 {
			b.WriteString("\n")
		}
		b.WriteString(ct.Text)
		if b.Len() >= tetoResposta {
			break
		}
	}
	texto := b.String()
	if len(texto) > tetoResposta {
		texto = texto[:tetoResposta] + "\n[resultado cortado — refine a busca]"
	}
	if res.IsError {
		return "", fmt.Errorf("o catálogo devolveu erro: %s", texto)
	}
	if texto == "" {
		return "o catálogo não devolveu nada para essa busca", nil
	}
	return texto, nil
}

func (c *cliente) Ferramentas(ctx context.Context) ([]string, string, error) {
	fs, err := c.iniciarEListar(ctx)
	if err != nil {
		return nil, "", err
	}
	nomes := make([]string, 0, len(fs))
	for _, f := range fs {
		nomes = append(nomes, f.Nome)
	}
	escolhida := ""
	if alvo := escolherFerramenta(fs); alvo != nil {
		escolhida = alvo.Nome
	}
	return nomes, escolhida, nil
}

// iniciarEListar faz o aperto de mão do MCP e traz as ferramentas anunciadas.
// Roda a cada uso: o custo é de duas idas HTTP, e manter sessão viva entre
// turnos custaria um pool com expiração — complexidade que uma busca de
// produtos não paga.
func (c *cliente) iniciarEListar(ctx context.Context) ([]ferramentaMCP, error) {
	if c.url == "" {
		return nil, fmt.Errorf("conta sem servidor MCP de produtos — configure em Configurações")
	}
	var ini struct {
		ProtocolVersion string `json:"protocolVersion"`
	}
	if err := c.chamar(ctx, "initialize", map[string]any{
		"protocolVersion": "2025-03-26",
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]any{"name": "kommohub", "version": "2"},
	}, &ini); err != nil {
		return nil, err
	}
	// O aviso de pronto não tem resposta; servidor que o exige recebe, servidor
	// que não liga ignora. Erro aqui não derruba a busca.
	_ = c.notificar(ctx, "notifications/initialized")

	var lista struct {
		Tools []struct {
			Name        string          `json:"name"`
			Description string          `json:"description"`
			InputSchema json.RawMessage `json:"inputSchema"`
		} `json:"tools"`
	}
	if err := c.chamar(ctx, "tools/list", map[string]any{}, &lista); err != nil {
		return nil, err
	}
	fs := make([]ferramentaMCP, 0, len(lista.Tools))
	for _, t := range lista.Tools {
		fs = append(fs, ferramentaMCP{Nome: t.Name, Descricao: t.Description, Schema: t.InputSchema})
	}
	return fs, nil
}

var (
	termosDeBusca   = []string{"buscar", "search", "listar", "list", "query", "find"}
	termosDeProduto = []string{"produto", "product", "propert", "imovel", "imóvel", "catalog", "catálogo", "estoque", "inventory"}
	termosDeDetalhe = []string{"detail", "detalh"}
)

func contemAlgum(s string, termos []string) bool {
	for _, t := range termos {
		if strings.Contains(s, t) {
			return true
		}
	}
	return false
}

// escolherFerramenta acha a ferramenta de BUSCA do servidor. O NOME manda:
// descrição enganava — o servidor imobiliário real anuncia
// get_property_details com "imóvel" na descrição e a escolha caía nela em vez
// de search_properties. A ordem: nome com busca+produto, nome com busca, nome
// com produto, descrição com produto; ferramenta única serve como está.
func escolherFerramenta(fs []ferramentaMCP) *ferramentaMCP {
	var porNomeBusca, porNomeProduto, porDescricao *ferramentaMCP
	for i := range fs {
		nome := strings.ToLower(fs[i].Nome)
		busca, produto := contemAlgum(nome, termosDeBusca), contemAlgum(nome, termosDeProduto)
		switch {
		case busca && produto:
			return &fs[i]
		case busca && porNomeBusca == nil:
			porNomeBusca = &fs[i]
		case produto && porNomeProduto == nil:
			porNomeProduto = &fs[i]
		}
		if porDescricao == nil && contemAlgum(strings.ToLower(fs[i].Descricao), termosDeProduto) {
			porDescricao = &fs[i]
		}
	}
	for _, f := range []*ferramentaMCP{porNomeBusca, porNomeProduto, porDescricao} {
		if f != nil {
			return f
		}
	}
	if len(fs) == 1 {
		return &fs[0]
	}
	return nil
}

// escolherDetalhe acha a ferramenta que traz UM item por inteiro — a que
// confirma categoria, tamanho e preço antes de o agente afirmar. Exige
// "detalhe" no nome e cara de produto no nome ou na descrição: um
// get_order_details (pedido) também tem "details" no nome e não serve.
func escolherDetalhe(fs []ferramentaMCP, busca *ferramentaMCP) *ferramentaMCP {
	for i := range fs {
		if busca != nil && fs[i].Nome == busca.Nome {
			continue
		}
		nome := strings.ToLower(fs[i].Nome)
		if !contemAlgum(nome, termosDeDetalhe) {
			continue
		}
		if contemAlgum(nome, termosDeProduto) || contemAlgum(strings.ToLower(fs[i].Descricao), termosDeProduto) {
			return &fs[i]
		}
	}
	return nil
}

// ------------------------------------------------------------ esquema

// esquemaDoServidor é o inputSchema de uma ferramenta, lido o bastante para
// decidir o que o modelo vê e o que a chamada leva.
type esquemaDoServidor struct {
	Properties map[string]map[string]any `json:"properties"`
	Required   []string                  `json:"required"`
}

func lerEsquema(bruto json.RawMessage) esquemaDoServidor {
	var e esquemaDoServidor
	_ = json.Unmarshal(bruto, &e)
	return e
}

// campoDeControle é o que o SISTEMA preenche, não o modelo: por convenção, o
// nome começa com "_" (o _senderRole que o servidor usa para permissão). O
// modelo não escolhe o próprio papel.
func campoDeControle(nome string) bool { return strings.HasPrefix(nome, "_") }

// paraOModelo traduz a ferramenta do servidor para o que o agente oferece ao
// modelo: nome, descrição e só os parâmetros que ele pode preencher.
func paraOModelo(f *ferramentaMCP) agent.FerramentaDoCatalogo {
	return agent.FerramentaDoCatalogo{Nome: f.Nome, Descricao: f.Descricao, Esquema: parametrosParaOModelo(f.Schema)}
}

// parametrosParaOModelo devolve o esquema que vai ao modelo: as propriedades
// SIMPLES do servidor — texto, número, booleano, lista de valores —, com a
// descrição e a lista de valores aceitos que o próprio servidor declarou. É
// isso que faz o modelo mandar categories:["CAMA_BOX"] em vez de escrever "box
// baú" para o servidor adivinhar. Saem os campos de controle e o que não
// é simples (objeto, anyOf): o modelo erraria o formato e a busca inteira
// seria recusada. Vazio quando nada sobra.
func parametrosParaOModelo(bruto json.RawMessage) json.RawMessage {
	e := lerEsquema(bruto)
	props := map[string]any{}
	for nome, prop := range e.Properties {
		if campoDeControle(nome) || !propriedadeSimples(prop) {
			continue
		}
		props[nome] = copiaDoEsquema(prop)
	}
	if len(props) == 0 {
		return nil
	}
	var obrigatorias []string
	for _, r := range e.Required {
		if _, ok := props[r]; ok {
			obrigatorias = append(obrigatorias, r)
		}
	}
	saida := map[string]any{"type": "object", "properties": props}
	if len(obrigatorias) > 0 {
		saida["required"] = obrigatorias
	}
	b, err := json.Marshal(saida)
	if err != nil {
		return nil
	}
	return b
}

// chavesDoEsquema são as palavras de JSON Schema que o modelo entende e que a
// validação aqui confere. O resto (formato, padrão de texto, limite estrito) fica de fora
// do que vai ao modelo — e, por isso, também da validação.
var chavesDoEsquema = []string{"type", "description", "enum", "minimum", "maximum", "minLength", "maxLength", "minItems", "maxItems"}

func copiaDoEsquema(prop map[string]any) map[string]any {
	c := map[string]any{}
	for _, k := range chavesDoEsquema {
		if v, ok := prop[k]; ok {
			c[k] = v
		}
	}
	if itens, ok := prop["items"].(map[string]any); ok {
		c["items"] = copiaDoEsquema(itens)
	}
	return c
}

func tipoDe(prop map[string]any) string {
	switch t := prop["type"].(type) {
	case string:
		return t
	case []any: // ["string","null"]: o tipo que não é nulo
		for _, x := range t {
			if s, ok := x.(string); ok && s != "null" {
				return s
			}
		}
	}
	if _, ok := prop["enum"]; ok {
		return "enum"
	}
	return ""
}

func propriedadeSimples(prop map[string]any) bool {
	switch tipoDe(prop) {
	case "string", "number", "integer", "boolean", "enum":
		return true
	case "array":
		itens, ok := prop["items"].(map[string]any)
		if !ok {
			return false
		}
		t := tipoDe(itens)
		return t == "string" || t == "number" || t == "integer" || t == "enum"
	}
	return false
}

// valorAceito confere o valor que o modelo mandou contra a propriedade — o
// mesmo que o servidor conferiria, para não ter a busca INTEIRA recusada por
// um filtro só.
func valorAceito(prop map[string]any, v any) bool {
	if valores, ok := prop["enum"].([]any); ok && len(valores) > 0 {
		for _, e := range valores {
			if e == v {
				return true
			}
		}
		return false
	}
	switch tipoDe(prop) {
	case "string":
		s, ok := v.(string)
		if !ok {
			return false
		}
		if m, ok := numero(prop["maxLength"]); ok && float64(len([]rune(s))) > m {
			return false
		}
		if m, ok := numero(prop["minLength"]); ok && float64(len([]rune(s))) < m {
			return false
		}
		return true
	case "integer", "number":
		f, ok := v.(float64)
		if !ok || (tipoDe(prop) == "integer" && f != math.Trunc(f)) {
			return false
		}
		if m, ok := numero(prop["minimum"]); ok && f < m {
			return false
		}
		if m, ok := numero(prop["maximum"]); ok && f > m {
			return false
		}
		return true
	case "boolean":
		_, ok := v.(bool)
		return ok
	case "array":
		lista, ok := v.([]any)
		if !ok {
			return false
		}
		if m, ok := numero(prop["maxItems"]); ok && float64(len(lista)) > m {
			return false
		}
		if m, ok := numero(prop["minItems"]); ok && float64(len(lista)) < m {
			return false
		}
		itens, _ := prop["items"].(map[string]any)
		for _, x := range lista {
			if !valorAceito(itens, x) {
				return false
			}
		}
		return true
	}
	return false
}

func numero(v any) (float64, bool) {
	f, ok := v.(float64)
	return f, ok
}

// propriedadeDeTexto é a propriedade livre que leva a busca em linguagem
// natural: uma com cara de busca, senão a primeira string sem lista de
// valores. Vazio quando o servidor não aceita texto livre.
func propriedadeDeTexto(e esquemaDoServidor) string {
	preferidas := []string{"query", "consulta", "busca", "search", "q", "texto", "text", "term", "keyword", "nome", "name"}
	for _, p := range preferidas {
		if prop, ok := e.Properties[p]; ok && textoLivre(prop) {
			return p
		}
	}
	nomes := make([]string, 0, len(e.Properties))
	for nome := range e.Properties {
		nomes = append(nomes, nome)
	}
	sort.Strings(nomes) // a ordem do mapa não pode decidir para onde vai a busca
	for _, nome := range nomes {
		if !campoDeControle(nome) && textoLivre(e.Properties[nome]) {
			return nome
		}
	}
	return ""
}

func textoLivre(prop map[string]any) bool {
	_, temLista := prop["enum"]
	t := tipoDe(prop)
	return !temLista && (t == "string" || t == "")
}

// argumentosParaOServidor transforma o que o modelo mandou na chamada que o
// servidor aceita:
//
//   - {"consulta": …} — o formato de antes, e o da banca — vai para a
//     propriedade de texto livre, exatamente como sempre foi;
//   - cada argumento é conferido contra o esquema do servidor; o que ele não
//     aceita sai e volta em descartados (para o log), e o resto segue;
//   - toda OBRIGATÓRIA com lista de valores que ficou sem valor ganha um —
//     sem ela o servidor recusa a chamada inteira (o imobiliário exige
//     _senderRole broker|lead). O agente conversa com o lead, então "lead"
//     quando existir; senão o primeiro valor.
func argumentosParaOServidor(schema json.RawMessage, bruto json.RawMessage) (map[string]any, []string) {
	e := lerEsquema(schema)
	var doModelo map[string]any
	if len(bruto) > 0 {
		_ = json.Unmarshal(bruto, &doModelo)
	}

	args := map[string]any{}
	var descartados []string
	if c, ok := doModelo["consulta"]; ok {
		if _, doServidor := e.Properties["consulta"]; !doServidor {
			delete(doModelo, "consulta")
			if texto := propriedadeDeTexto(e); texto != "" {
				if _, ja := doModelo[texto]; !ja {
					doModelo[texto] = c
				}
			} else if s, ok := c.(string); ok && strings.TrimSpace(s) != "" {
				descartados = append(descartados, "consulta (o catálogo não aceita texto livre)")
			}
		}
	}

	nomes := make([]string, 0, len(doModelo))
	for nome := range doModelo {
		nomes = append(nomes, nome)
	}
	sort.Strings(nomes)
	for _, nome := range nomes {
		v := doModelo[nome]
		if s, ok := v.(string); ok && strings.TrimSpace(s) == "" {
			continue // filtro vazio não é filtro
		}
		prop, existe := e.Properties[nome]
		switch {
		case campoDeControle(nome):
			descartados = append(descartados, nome+" (campo do sistema)")
		case !existe:
			descartados = append(descartados, nome+" (o catálogo não tem este filtro)")
		case !valorAceito(prop, v):
			descartados = append(descartados, fmt.Sprintf("%s=%v (fora do que o catálogo aceita)", nome, v))
		default:
			args[nome] = v
		}
	}

	for _, req := range e.Required {
		if _, ja := args[req]; ja {
			continue
		}
		prop, ok := e.Properties[req]
		valores, _ := prop["enum"].([]any)
		if !ok || len(valores) == 0 {
			continue
		}
		valor := valores[0]
		for _, v := range valores {
			if texto, ok := v.(string); ok && strings.EqualFold(texto, "lead") {
				valor = v
				break
			}
		}
		args[req] = valor
	}
	return args, descartados
}

// ------------------------------------------------------------------ JSON-RPC

func (c *cliente) chamar(ctx context.Context, metodo string, params any, resultado any) error {
	c.proximoID++
	corpo, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": c.proximoID, "method": metodo, "params": params,
	})
	if err != nil {
		return err
	}
	bruto, err := c.enviar(ctx, corpo)
	if err != nil {
		return fmt.Errorf("servidor MCP (%s): %w", metodo, err)
	}
	var env struct {
		Result json.RawMessage `json:"result"`
		Error  *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(bruto, &env); err != nil {
		return fmt.Errorf("servidor MCP (%s): resposta ilegível", metodo)
	}
	if env.Error != nil {
		return fmt.Errorf("servidor MCP (%s): %s", metodo, env.Error.Message)
	}
	if resultado != nil && len(env.Result) > 0 {
		if err := json.Unmarshal(env.Result, resultado); err != nil {
			return fmt.Errorf("servidor MCP (%s): resultado ilegível", metodo)
		}
	}
	return nil
}

func (c *cliente) notificar(ctx context.Context, metodo string) error {
	corpo, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "method": metodo})
	_, err := c.enviar(ctx, corpo)
	return err
}

// enviar faz o POST e devolve o corpo da resposta JSON-RPC. O transporte HTTP
// do MCP responde ou JSON puro ou um stream SSE com o JSON dentro de `data:` —
// os dois caminhos convergem aqui.
func (c *cliente) enviar(ctx context.Context, corpo []byte) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.url, bytes.NewReader(corpo))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	if c.sessao != "" {
		req.Header.Set("Mcp-Session-Id", c.sessao)
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("sem conexão — confira o endereço: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if s := resp.Header.Get("Mcp-Session-Id"); s != "" {
		c.sessao = s
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return nil, fmt.Errorf("acesso negado — confira o token nas Configurações")
	}
	// 202 é a resposta padrão a notificações: sem corpo, sem erro.
	if resp.StatusCode == http.StatusAccepted {
		return []byte("{}"), nil
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, fmt.Errorf("respondeu HTTP %d", resp.StatusCode)
	}

	if strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
		return primeiroEventoSSE(resp.Body)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 1<<20))
}

// primeiroEventoSSE extrai o primeiro JSON completo de um stream de eventos —
// para requisição única, o servidor manda a resposta e fecha (ou a gente fecha
// ao ter o que veio buscar).
func primeiroEventoSSE(r io.Reader) ([]byte, error) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64*1024), 1<<20)
	var dados strings.Builder
	for sc.Scan() {
		linha := sc.Text()
		if resto, ok := strings.CutPrefix(linha, "data:"); ok {
			dados.WriteString(strings.TrimSpace(resto))
			continue
		}
		// Linha em branco fecha o evento; se já temos um JSON, é a resposta.
		if linha == "" && dados.Len() > 0 {
			break
		}
	}
	if dados.Len() == 0 {
		return nil, fmt.Errorf("stream sem resposta")
	}
	return []byte(dados.String()), nil
}
