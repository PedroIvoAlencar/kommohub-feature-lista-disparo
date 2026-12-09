package handlers

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/agenciabs7/kommohub/api/gen"
	"github.com/agenciabs7/kommohub/internal/domain/credencial"
	"github.com/agenciabs7/kommohub/internal/integracao/protocolo"
)

// Os anúncios como catálogo da IA: com o interruptor ligado na conta
// conectada, o agente consulta o MCP que o serviço da integração serve —
// pelo mesmo cliente MCP de produção do catálogo próprio. O catálogo próprio
// da conta, quando existe, vence.

const anunciosDeTeste = "1. Colchão Casal Molas — R$ 1.299,90 · 12 disponíveis · código MLB9000000001"

func (s *suite) usarComoCatalogo(ligado bool) (int, []byte) {
	s.T.Helper()
	id := s.contasConectadas()[0].ID
	return s.fazerJSON(http.MethodPatch, s.caminhoIntegracao("/mercadolivre/accounts/"+id.String()), map[string]any{"use_as_catalog": ligado})
}

func TestIntegracoes_AnunciosViramOCatalogoDaIA(t *testing.T) {
	s := novaSuite(t, comCatalogoDaIntegracao(anunciosDeTeste), comHTTP())
	ctx := context.Background()
	conta := s.ContaID.String()
	s.mercadoLivreConectado()

	// Interruptor desligado: a IA não tem catálogo, e o serviço nem é chamado.
	if s.Srv.catalogoRemotoDaConta(ctx, s.ContaID) != nil || len(s.Integracao.pedidosDeCatalogo(conta)) != 0 {
		t.Fatalf("catálogo sem o interruptor ligado")
	}

	// Ligar já pede o endereço: é o que faz o serviço começar a ler os anúncios.
	if st, corpo := s.usarComoCatalogo(true); st != http.StatusOK {
		t.Fatalf("ligar o catálogo = %d %s", st, corpo)
	}
	if p := s.Integracao.pedidosDeCatalogo(conta); len(p) != 1 || len(p[0].ContasExternas) != 1 || p[0].ContasExternas[0] != "123456789" {
		t.Fatalf("pedidos de catálogo = %+v", p)
	}

	// A busca da IA chega ao MCP dos anúncios, com o token do endereço.
	if r := s.Srv.ferramentaBuscarProdutos(ctx, s.ContaID, json.RawMessage(`{"consulta":"colchão casal"}`)); !strings.Contains(r, "MLB9000000001") {
		t.Fatalf("busca = %q", r)
	}
	chamadas := s.MCP.Em("/tools/call")
	if len(chamadas) != 1 || chamadas[0].Token != "Bearer "+tokenDoCatalogoDeTeste {
		t.Fatalf("chamadas ao MCP dos anúncios = %+v", chamadas)
	}
	// O endereço fica guardado: buscas seguidas não voltam ao serviço.
	_ = s.Srv.ferramentaBuscarProdutos(ctx, s.ContaID, json.RawMessage(`{"consulta":"travesseiro"}`))
	if n := len(s.Integracao.pedidosDeCatalogo(conta)); n != 1 {
		t.Errorf("pedidos de endereço depois de duas buscas = %d, queria 1", n)
	}

	// A ferramenta aparece como oferecida na tela do agente.
	tools := s.Srv.anotarDisponibilidade(ctx, s.ContaID, []gen.AgentTool{{Name: "buscar_produtos", Enabled: true}})
	if tools[0].Offered == nil || !*tools[0].Offered {
		t.Errorf("buscar_produtos com os anúncios como catálogo = %+v", tools[0])
	}

	// A lista das contas conectadas mostra o estado do catálogo.
	lido := time.Now().Add(-5 * time.Minute)
	s.Integracao.mu.Lock()
	s.Integracao.conexoes = []protocolo.ConexaoDoServico{{ContaExterna: "123456789", ItensNoCatalogo: 42, CatalogoSincronizadoEm: &lido}}
	s.Integracao.mu.Unlock()
	if c := s.contasConectadas()[0]; c.CatalogItems == nil || *c.CatalogItems != 42 || c.CatalogSyncedAt == nil {
		t.Errorf("estado do catálogo na lista = %+v", c)
	}

	// O catálogo próprio da conta vence os anúncios.
	proprio, grav := servidorMCPCom(t, ferramentasDoCatalogoDeTexto, "catálogo próprio da loja", false)
	s.Creds.valores[credencial.TipoMCPProdutosURL] = proprio
	if r := s.Srv.ferramentaBuscarProdutos(ctx, s.ContaID, json.RawMessage(`{"consulta":"colchão"}`)); !strings.Contains(r, "catálogo próprio da loja") ||
		len(grav.Em("/tools/call")) != 1 {
		t.Errorf("com catálogo próprio, a busca = %q", r)
	}
	delete(s.Creds.valores, credencial.TipoMCPProdutosURL)

	// Desligado, a IA perde o catálogo na hora.
	if st, corpo := s.usarComoCatalogo(false); st != http.StatusOK {
		t.Fatalf("desligar o catálogo = %d %s", st, corpo)
	}
	if s.Srv.catalogoRemotoDaConta(ctx, s.ContaID) != nil {
		t.Errorf("o catálogo continuou depois de desligar")
	}
	if c := s.contasConectadas()[0]; c.CatalogItems != nil {
		t.Errorf("catálogo desligado ainda mostra anúncios: %+v", c)
	}
}

func TestIntegracoes_CatalogoDaIntegracaoForaDoArNaoTravaAIA(t *testing.T) {
	s := novaSuite(t, comCatalogoDaIntegracao(anunciosDeTeste), comHTTP())
	ctx := context.Background()
	s.mercadoLivreConectado()
	s.Integracao.derrubar()
	mustExec(t, s.DB, `UPDATE integracao_contas SET catalogo=true WHERE account_id=$1`, s.ContaID)

	inicio := time.Now()
	if s.Srv.catalogoRemotoDaConta(ctx, s.ContaID) != nil {
		t.Fatalf("serviço fora do ar e o catálogo foi oferecido")
	}
	if d := time.Since(inicio); d > 5*time.Second {
		t.Errorf("esperou %s pelo serviço fora do ar", d)
	}
	// A falha fica guardada por pouco: a próxima pergunta não espera de novo.
	antes := len(s.Integracao.gravador.Todas())
	_ = s.Srv.catalogoRemotoDaConta(ctx, s.ContaID)
	if depois := len(s.Integracao.gravador.Todas()); depois != antes {
		t.Errorf("a falha não ficou guardada: %d chamadas a mais", depois-antes)
	}
}
