package mercadolivre

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/agenciabs7/kommohub/internal/integracao/protocolo"
)

// O pós-venda: a notificação de uma mensagem leva ao pacote da venda, que é
// lido inteiro; a resposta vai pelo pacote, para o agente quando a conversa é
// intermediada.

// conectadaComVenda é a cena conectada, sem o pacote guardado de rodadas
// anteriores (o cache é do serviço, não da conta).
func conectadaComVenda(t *testing.T, packs ...string) *cena {
	t.Helper()
	c := conectada(t)
	for _, p := range packs {
		if _, err := c.pool.Exec(context.Background(), `DELETE FROM integracao_mercadolivre.pacotes WHERE pack_id = $1`, p); err != nil {
			t.Fatal(err)
		}
	}
	return c
}

func (c *cena) notificarMensagem(id string) {
	c.t.Helper()
	corpo := fmt.Sprintf(`{"resource":%q,"user_id":123456789,"topic":"messages","actions":["created"],"attempts":1,"received":"2026-10-16T16:41:00.000Z"}`, id)
	resp, err := http.Post(c.publico.URL+"/integracao-mercadolivre/notificacoes/"+c.conta.String(), "application/json", strings.NewReader(corpo))
	if err != nil {
		c.t.Fatal(err)
	}
	_ = resp.Body.Close()
	c.processar()
}

func (c *cena) mandarNoPosVenda(pack, texto, chave string) (protocolo.RespostaDeEnvio, error) {
	var r protocolo.RespostaDeEnvio
	err := c.interno.Fazer(context.Background(), http.MethodPost, c.rota(protocolo.RotaEnviar), protocolo.PedidoDeEnvio{
		ContaExterna: "123456789", Thread: protocolo.Thread{Tipo: ThreadPosVenda, ID: pack},
		Texto: texto, Idempotencia: chave, Origem: protocolo.OrigemIA,
	}, &r)
	return r, err
}

func TestMensagemPeloAgenteChegaComOCompradorDeVerdadeEAVenda(t *testing.T) {
	c := conectadaComVenda(t, "2000000089077943")
	c.ml.vender("2000000089077943", 987654321, true)
	c.ml.escrever("2000000089077943", "msg-1", agenteDaMensageriaMLB, "Quando chega o meu colchão?", "2026-10-16T13:41:00.000Z")

	c.notificarMensagem("msg-1")
	evs := c.mensagens()
	if len(evs) != 1 {
		t.Fatalf("eventos = %+v", evs)
	}
	m := evs[0].Mensagem
	if evs[0].ID != "pos-venda:msg-1" || m.Direcao != protocolo.DirecaoEntrada || m.Texto != "Quando chega o meu colchão?" ||
		m.Thread != (protocolo.Thread{Tipo: ThreadPosVenda, ID: "2000000089077943"}) {
		t.Errorf("mensagem = %+v", m)
	}
	// O agente não é o comprador: quem comprou vem do pacote.
	if m.De.ID != "987654321" || m.De.Usuario != "COMPRADOR_987654321" {
		t.Errorf("comprador = %+v", m.De)
	}
	if m.Contexto.PedidoID != "2000000089077943" || m.Contexto.Titulo != "Colchão Casal Molas" ||
		m.Contexto.Preco == nil || *m.Contexto.Preco != 159.8 || !strings.Contains(m.Contexto.Link, "MLB4012345678") {
		t.Errorf("contexto = %+v", m.Contexto)
	}

	// Outra mensagem na mesma venda: o pacote é relido, só a nova vai, e o
	// comprador vem do que já foi lido.
	c.ml.escrever("2000000089077943", "msg-2", agenteDaMensageriaMLB, "Pode mandar o rastreio?", "2026-10-16T13:45:00.000Z")
	c.notificarMensagem("msg-2")
	if evs := c.mensagens(); len(evs) != 2 || evs[1].ID != "pos-venda:msg-2" {
		t.Fatalf("depois da segunda = %+v", evs)
	}
	if n := c.ml.vezes("/packs/2000000089077943"); n != 1 {
		t.Errorf("pacote lido %d vezes, queria 1", n)
	}
}

func TestRespostaNoPosVendaVaiParaOAgenteUmaVezENaoVoltaComoEco(t *testing.T) {
	c := conectadaComVenda(t, "2000000089077943", "2000000011112222")
	c.ml.vender("2000000089077943", 987654321, true)
	c.ml.escrever("2000000089077943", "msg-1", agenteDaMensageriaMLB, "Quando chega?", "2026-10-16T13:41:00.000Z")
	c.notificarMensagem("msg-1")

	r, err := c.mandarNoPosVenda("2000000089077943", "Chega amanha! O codigo de rastreio e AB123.", "mensagem:pv1")
	if err != nil || r.IDExterno != "pos-venda:msg-vendedor-1" {
		t.Fatalf("enviar = %+v, %v", r, err)
	}
	if _, err := c.mandarNoPosVenda("2000000089077943", "Chega amanha! O codigo de rastreio e AB123.", "mensagem:pv1"); err != nil {
		t.Fatalf("reenvio = %v", err)
	}
	if len(c.ml.enviadasPV) != 1 {
		t.Fatalf("mensagens no Mercado Livre = %d, queria 1", len(c.ml.enviadasPV))
	}
	env := c.ml.enviadasPV[0]
	if env["to"].(map[string]any)["user_id"] != fmt.Sprint(agenteDaMensageriaMLB) || env["from"].(map[string]any)["user_id"] != "123456789" {
		t.Errorf("envio intermediado = %+v; queria para o agente", env)
	}
	// A notificação que a própria mensagem provoca não volta como fala do vendedor.
	c.notificarMensagem("msg-vendedor-1")
	if evs := c.mensagens(); len(evs) != 1 {
		t.Errorf("a própria mensagem voltou ao núcleo: %+v", evs)
	}

	// Conversa sem o agente: a mensagem vai para o comprador.
	c.ml.vender("2000000011112222", 555, false)
	c.ml.escrever("2000000011112222", "msg-9", 555, "Oi", "2026-10-16T13:41:00.000Z")
	if _, err := c.mandarNoPosVenda("2000000011112222", "Oi! Em que posso ajudar?", "mensagem:pv2"); err != nil {
		t.Fatal(err)
	}
	if to := c.ml.enviadasPV[1]["to"].(map[string]any)["user_id"]; to != "555" {
		t.Errorf("envio direto foi para %v; queria o comprador", to)
	}
}

func TestPosVendaRecusaOQueOMercadoLivreRecusaria(t *testing.T) {
	c := conectadaComVenda(t, "2000000089077943")
	c.ml.vender("2000000089077943", 987654321, true)

	_, err := c.mandarNoPosVenda("2000000089077943", "Chega amanhã 🚚", "mensagem:emoji")
	if protocolo.CodigoDe(err) != protocolo.ErroTextoInvalido || !strings.Contains(err.Error(), "emoji") {
		t.Errorf("emoji = %v", err)
	}
	_, err = c.mandarNoPosVenda("2000000089077943", strings.Repeat("a", 351), "mensagem:longa")
	if protocolo.CodigoDe(err) != protocolo.ErroTextoInvalido || !strings.Contains(err.Error(), "350") {
		t.Errorf("longa = %v", err)
	}
	if len(c.ml.enviadasPV) != 0 {
		t.Errorf("o que seria recusado foi ao Mercado Livre")
	}

	c.ml.bloquear("2000000089077943", "blocked_by_mediation")
	_, err = c.mandarNoPosVenda("2000000089077943", "Oi", "mensagem:bloqueada")
	if protocolo.CodigoDe(err) != protocolo.ErroBloqueada || !strings.Contains(err.Error(), "mediação") {
		t.Errorf("conversa bloqueada = %v", err)
	}
}

func TestBloqueioChegaDepoisDasMensagensEFalaDoVendedorPeloSiteViraSaida(t *testing.T) {
	c := conectadaComVenda(t, "2000000089077943")
	c.ml.vender("2000000089077943", 987654321, false)
	c.ml.escrever("2000000089077943", "msg-1", 987654321, "Veio com defeito.", "2026-10-16T13:41:00.000Z")
	c.ml.escrever("2000000089077943", "msg-2", 123456789, "Sinto muito! Vamos trocar.", "2026-10-16T13:50:00.000Z")
	c.ml.bloquear("2000000089077943", "blocked_by_mediation")

	c.notificarMensagem("msg-1")
	evs := c.mensagens()
	if len(evs) != 3 || evs[0].ID != "pos-venda:msg-1" || evs[1].ID != "pos-venda:msg-2" ||
		!strings.HasPrefix(evs[2].ID, "pos-venda-bloqueada:2000000089077943:blocked_by_mediation") {
		t.Fatalf("eventos (na ordem) = %+v", evs)
	}
	if evs[1].Mensagem.Direcao != protocolo.DirecaoSaida || evs[1].Mensagem.De.ID != "123456789" {
		t.Errorf("fala do vendedor pelo site = %+v", evs[1].Mensagem)
	}
	if th := evs[2].Mensagem.Thread; !th.Bloqueada || !strings.Contains(th.Motivo, "mediação") {
		t.Errorf("bloqueio = %+v", th)
	}
	for _, ev := range evs {
		if err := ev.Validar(); err != nil {
			t.Errorf("evento %s inválido para o núcleo: %v", ev.ID, err)
		}
	}
}

func TestConferenciaTrazAsVendasComMensagemNaoLida(t *testing.T) {
	c := conectadaComVenda(t, "2000000089077943")
	c.ml.vender("2000000089077943", 987654321, true)
	c.ml.escrever("2000000089077943", "msg-1", agenteDaMensageriaMLB, "Quando chega?", "2026-10-16T13:41:00.000Z")

	c.svc.reconciliar(context.Background())
	if n := contar(t, c.pool, `SELECT count(*) FROM integracao_mercadolivre.notificacoes
		WHERE account_id=$1 AND topico='messages' AND recurso='/packs/2000000089077943/sellers/123456789'`, c.conta); n != 1 {
		t.Fatalf("notificações da conferência = %d", n)
	}
	c.processar()
	if evs := c.mensagens(); len(evs) != 1 || evs[0].ID != "pos-venda:msg-1" {
		t.Fatalf("eventos = %+v", evs)
	}
}
