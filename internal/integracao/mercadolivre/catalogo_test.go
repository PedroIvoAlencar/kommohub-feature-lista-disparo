package mercadolivre

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"github.com/agenciabs7/kommohub/internal/adapter/mcp"
	"github.com/agenciabs7/kommohub/internal/domain/agent"
	"github.com/agenciabs7/kommohub/internal/integracao/protocolo"
)

// O catálogo: os anúncios do vendedor viram o catálogo da IA, consultado pelo
// cliente MCP de PRODUÇÃO do núcleo (internal/adapter/mcp) — é o teste de
// contrato entre os dois lados.

// lojaDeColchoes anuncia três itens do vendedor 123456789: um com estoque,
// um sem, e um pausado (que a varredura de ativos não traz).
func (c *cena) lojaDeColchoes() {
	c.ml.anunciar("MLB9000000001", map[string]any{
		"title": "Colchão Casal Molas Ensacadas Ortobom", "price": 1299.9, "available_quantity": 12, "sold_quantity": 340,
		"attributes": []any{
			map[string]any{"id": "BRAND", "name": "Marca", "value_name": "Ortobom"},
			map[string]any{"id": "SIZE", "name": "Tamanho", "value_name": "Casal"},
			map[string]any{"id": "EMPTY", "name": "Vazio", "value_name": nil},
		},
	})
	c.ml.anunciar("MLB9000000002", map[string]any{"title": "Colchão Solteiro Espuma D28", "price": 499.0, "available_quantity": 0})
	c.ml.anunciar("MLB9000000003", map[string]any{"title": "Travesseiro de Plumas", "price": 89.9, "available_quantity": 30, "status": "paused"})
	c.ml.mu.Lock()
	c.ml.descricoes["MLB9000000001"] = "Colchão com molas ensacadas individualmente e pillow top. Garantia de 5 anos."
	c.ml.mu.Unlock()
}

// enderecoDoCatalogo pede, como o núcleo, o endereço do catálogo do vendedor.
func (c *cena) enderecoDoCatalogo(vendedores ...string) protocolo.URLDoCatalogo {
	c.t.Helper()
	var u protocolo.URLDoCatalogo
	if err := c.interno.Fazer(context.Background(), http.MethodPost, c.rota(protocolo.RotaCatalogo),
		protocolo.PedidoDeCatalogo{ContasExternas: vendedores}, &u); err != nil {
		c.t.Fatalf("endereço do catálogo: %v", err)
	}
	return u
}

func (c *cena) clienteMCP(u protocolo.URLDoCatalogo) agent.CatalogoRemoto {
	return mcp.New(slog.New(slog.NewTextHandler(io.Discard, nil)))(c.internoURL+u.URL, u.Token)
}

func buscar(t *testing.T, cat agent.CatalogoRemoto, args string) string {
	t.Helper()
	texto, descartados, err := cat.Buscar(context.Background(), json.RawMessage(args))
	if err != nil || len(descartados) > 0 {
		t.Fatalf("buscar %s: %v (descartados %v)", args, err, descartados)
	}
	return texto
}

func (c *cena) notificarAnuncio(id, recebida string) {
	c.t.Helper()
	corpo := fmt.Sprintf(`{"resource":"/items/%s","user_id":123456789,"topic":"items","attempts":1,"received":%q}`, id, recebida)
	resp, err := http.Post(c.publico.URL+"/integracao-mercadolivre/notificacoes/"+c.conta.String(), "application/json", strings.NewReader(corpo))
	if err != nil {
		c.t.Fatal(err)
	}
	_ = resp.Body.Close()
	c.processar()
}

func (c *cena) itensNoCatalogo() int {
	c.t.Helper()
	return contar(c.t, c.pool, `SELECT count(*) FROM integracao_mercadolivre.catalogo i
		JOIN integracao_mercadolivre.conexoes c ON c.id = i.conexao_id WHERE c.account_id = $1`, c.conta)
}

func TestCatalogoViraOMCPDaIA(t *testing.T) {
	c := conectada(t)
	ctx := context.Background()
	c.lojaDeColchoes()

	// Ninguém pediu o catálogo: nada é lido.
	c.svc.sincronizarCatalogos(ctx)
	if n := c.ml.vezes("/users/123456789/items/search"); n != 0 || c.itensNoCatalogo() != 0 {
		t.Fatalf("catálogo fora de uso foi lido: %d buscas, %d itens", n, c.itensNoCatalogo())
	}

	u := c.enderecoDoCatalogo("123456789", "555") // o 555 não está conectado: fica de fora
	if !strings.HasPrefix(u.URL, "/mcp/"+c.conta.String()+"/123456789") || strings.Contains(u.URL, "555") || u.Token == "" {
		t.Fatalf("endereço = %+v", u)
	}
	cat := c.clienteMCP(u)
	if texto := buscar(t, cat, `{"consulta":"colchão"}`); !strings.Contains(texto, "ainda estão sendo carregados") {
		t.Errorf("antes da varredura = %q", texto)
	}

	c.svc.sincronizarCatalogos(ctx)
	if n := c.itensNoCatalogo(); n != 2 {
		t.Fatalf("itens no catálogo = %d; queria os 2 ativos", n)
	}

	desc, err := cat.Descrever(ctx)
	if err != nil || desc.Busca.Nome != "buscar_produtos" || desc.Detalhe == nil || desc.Detalhe.Nome != "detalhes_do_produto" {
		t.Fatalf("descrição = %+v, %v", desc, err)
	}
	if esquema := string(desc.Busca.Esquema); !strings.Contains(esquema, `"condicao"`) || !strings.Contains(esquema, `"usado"`) {
		t.Errorf("o esquema da busca não leva a condição: %s", esquema)
	}

	texto := buscar(t, cat, `{"consulta":"colchões de casal"}`)
	for _, trecho := range []string{"Colchão Casal Molas Ensacadas Ortobom", "R$ 1.299,90", "12 disponíveis", "novo", "MLB9000000001",
		"https://produto.mercadolivre.com.br/MLB9000000001"} {
		if !strings.Contains(texto, trecho) {
			t.Errorf("a busca não trouxe %q: %s", trecho, texto)
		}
	}
	if strings.Contains(texto, "Solteiro") || strings.Contains(texto, "Travesseiro") {
		t.Errorf("a busca trouxe o que não casa: %s", texto)
	}
	if texto := buscar(t, cat, `{"consulta":"colchao","so_com_estoque":true}`); strings.Contains(texto, "Solteiro") || !strings.Contains(texto, "Casal") {
		t.Errorf("só com estoque = %s", texto)
	}
	if texto := buscar(t, cat, `{"consulta":"colchão","preco_max":600}`); strings.Contains(texto, "Casal") || !strings.Contains(texto, "sem unidades disponíveis") {
		t.Errorf("até R$ 600 = %s", texto)
	}
	if texto := buscar(t, cat, `{"consulta":"colchão king ortobom"}`); !strings.Contains(texto, "parte delas") || !strings.Contains(texto, "Ortobom") {
		t.Errorf("busca parcial = %s", texto)
	}

	// O detalhe é o anúncio de AGORA — e atualiza o que a busca mostra.
	c.ml.anunciar("MLB9000000001", map[string]any{"price": 1199.9})
	detalhe, _, err := cat.Detalhar(ctx, json.RawMessage(`{"id":"MLB9000000001"}`))
	if err != nil {
		t.Fatal(err)
	}
	for _, trecho := range []string{"R$ 1.199,90", "Marca: Ortobom", "Tamanho: Casal", "Garantia de 5 anos", "Vendidos: 340"} {
		if !strings.Contains(detalhe, trecho) {
			t.Errorf("o detalhe não trouxe %q: %s", trecho, detalhe)
		}
	}
	if strings.Contains(detalhe, "Vazio") {
		t.Errorf("característica sem valor entrou: %s", detalhe)
	}
	if texto := buscar(t, cat, `{"consulta":"ortobom"}`); !strings.Contains(texto, "R$ 1.199,90") {
		t.Errorf("depois do detalhe, a busca ainda mostra o preço velho: %s", texto)
	}

	// O anúncio de outra loja não é desta: erro para a IA, não dado.
	c.ml.anunciar("MLB9000000099", map[string]any{"title": "Colchão de outra loja", "seller_id": 999})
	if _, _, err := cat.Detalhar(ctx, json.RawMessage(`{"id":"MLB9000000099"}`)); err == nil || !strings.Contains(err.Error(), "não é desta loja") {
		t.Errorf("detalhe de outra loja = %v", err)
	}

	// O token é deste endereço: outra conta, ou outro vendedor, não entra.
	if _, _, err := c.clienteMCP(protocolo.URLDoCatalogo{URL: u.URL, Token: "token-errado"}).Buscar(ctx, json.RawMessage(`{"consulta":"x"}`)); err == nil ||
		!strings.Contains(err.Error(), "acesso negado") {
		t.Errorf("token errado = %v", err)
	}
	outro := protocolo.URLDoCatalogo{URL: "/mcp/" + c.conta.String() + "/999", Token: u.Token}
	if _, _, err := c.clienteMCP(outro).Buscar(ctx, json.RawMessage(`{"consulta":"x"}`)); err == nil {
		t.Errorf("o token de um vendedor abriu o catálogo de outro")
	}

	// O painel vê quantos anúncios entraram e quando.
	var conexoes []protocolo.ConexaoDoServico
	if err := c.interno.Fazer(ctx, http.MethodGet, c.rota(protocolo.RotaConexoes), nil, &conexoes); err != nil {
		t.Fatal(err)
	}
	if len(conexoes) != 1 || conexoes[0].ItensNoCatalogo != 2 || conexoes[0].CatalogoSincronizadoEm == nil || conexoes[0].ErroDoCatalogo != "" {
		t.Errorf("diagnóstico = %+v", conexoes)
	}
}

func TestCatalogoAcompanhaOsAnunciosQueMudam(t *testing.T) {
	c := conectada(t)
	ctx := context.Background()
	c.lojaDeColchoes()
	cat := c.clienteMCP(c.enderecoDoCatalogo("123456789"))
	c.svc.sincronizarCatalogos(ctx)

	// O tópico items traz o preço novo; o anúncio pausado sai da busca.
	c.ml.anunciar("MLB9000000001", map[string]any{"price": 999.0, "available_quantity": 3})
	c.notificarAnuncio("MLB9000000001", "1")
	c.ml.anunciar("MLB9000000002", map[string]any{"status": "paused"})
	c.notificarAnuncio("MLB9000000002", "2")
	texto := buscar(t, cat, `{"consulta":"colchão"}`)
	if !strings.Contains(texto, "R$ 999,00 · 3 disponíveis") || strings.Contains(texto, "Solteiro") {
		t.Errorf("depois do tópico items = %s", texto)
	}

	// O anúncio apagado no Mercado Livre sai do catálogo.
	c.ml.tirarDoAr("MLB9000000001")
	c.notificarAnuncio("MLB9000000001", "3")
	if texto := buscar(t, cat, `{"consulta":"colchão"}`); strings.Contains(texto, "Casal") {
		t.Errorf("anúncio apagado continua: %s", texto)
	}

	// "Buscar o que ficou para trás" lê tudo de novo: o pausado sai da tabela,
	// o novo entra.
	c.ml.anunciar("MLB9000000004", map[string]any{"title": "Colchão King Size Molas", "price": 2599.0, "available_quantity": 2})
	if err := c.interno.Fazer(ctx, http.MethodPost, c.rota(protocolo.RotaSincronizar, "123456789"), nil, nil); err != nil {
		t.Fatal(err)
	}
	c.svc.sincronizarCatalogos(ctx)
	if n := c.itensNoCatalogo(); n != 1 {
		t.Errorf("itens depois da nova varredura = %d; queria só o King", n)
	}
	if texto := buscar(t, cat, `{"consulta":"king"}`); !strings.Contains(texto, "MLB9000000004") {
		t.Errorf("o anúncio novo não entrou: %s", texto)
	}

	// Catálogo que o núcleo não pede há uma semana: o tópico deixa de mexer.
	if _, err := c.pool.Exec(ctx, `UPDATE integracao_mercadolivre.conexoes SET catalogo_usado_em = now() - interval '8 days'
		WHERE account_id = $1`, c.conta); err != nil {
		t.Fatal(err)
	}
	c.notificarAnuncio("MLB9000000004", "4")
	if n := contar(t, c.pool, `SELECT count(*) FROM integracao_mercadolivre.notificacoes
		WHERE account_id = $1 AND topico = 'items' AND status = 'descartada'`, c.conta); n != 1 {
		t.Errorf("notificações descartadas do catálogo fora de uso = %d", n)
	}
}

func TestPalavrasDaBusca(t *testing.T) {
	for entrada, queria := range map[string]string{
		"Colchões de Casal":   "colchao de casal",
		"LUZES e papéis":      "luz e papel",
		"Bombons; lençóis!":   "bombom lencol",
		"Tênis 42 · Pés":      "teni 42 pes",
		"Cama Box Baú 1,38 m": "cama box bau 1 38 m",
	} {
		if got := strings.Join(palavras(entrada), " "); got != queria {
			t.Errorf("palavras(%q) = %q, queria %q", entrada, got, queria)
		}
	}
	if got := termosDaConsulta("quero um colchão de casal com colchão"); strings.Join(got, " ") != "colchao casal" {
		t.Errorf("termos = %v", got)
	}
	preco := 1234567.891
	if got := formatarValor(&preco, "BRL"); got != "R$ 1.234.567,89" {
		t.Errorf("formatarValor = %q", got)
	}
}
