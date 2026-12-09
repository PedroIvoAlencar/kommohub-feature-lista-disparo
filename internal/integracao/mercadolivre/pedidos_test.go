package mercadolivre

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/agenciabs7/kommohub/internal/integracao/protocolo"
)

// As vendas: a notificação do pedido vira um evento por status.

func (c *cena) notificarPedido(id, recebida string) {
	c.t.Helper()
	corpo := fmt.Sprintf(`{"resource":"/orders/%s","user_id":123456789,"topic":"orders_v2","attempts":1,"received":%q}`, id, recebida)
	resp, err := http.Post(c.publico.URL+"/integracao-mercadolivre/notificacoes/"+c.conta.String(), "application/json", strings.NewReader(corpo))
	if err != nil {
		c.t.Fatal(err)
	}
	_ = resp.Body.Close()
	c.processar()
}

func (c *cena) pedidos() []protocolo.Evento {
	var out []protocolo.Evento
	for _, ev := range c.nucleo.recebidos() {
		if ev.Tipo == protocolo.EventoPedido {
			out = append(out, ev)
		}
	}
	return out
}

func TestPedidoViraUmEventoPorStatus(t *testing.T) {
	c := conectada(t)
	c.ml.venderPedido("2000009834", 987654321, "paid")

	c.notificarPedido("2000009834", "1")
	c.notificarPedido("2000009834", "2") // o mesmo status de novo: nada novo
	evs := c.pedidos()
	if len(evs) != 1 {
		t.Fatalf("eventos = %+v", evs)
	}
	p := evs[0].Pedido
	if evs[0].ID != "pedido:2000009834:paid" || p.Status != "paid" || p.Total != 159.8 || p.Moeda != "BRL" ||
		p.Comprador.ID != "987654321" || p.Comprador.Usuario != "COMPRADOR_987654321" ||
		len(p.Itens) != 1 || p.Itens[0].Quantidade != 2 || p.Itens[0].Titulo != "Colchão Casal Molas" ||
		!strings.Contains(p.Link, "2000009834") {
		t.Errorf("pedido = %+v", p)
	}
	if err := evs[0].Validar(); err != nil {
		t.Errorf("evento inválido para o núcleo: %v", err)
	}

	// Cancelado depois: outro evento.
	c.ml.venderPedido("2000009834", 987654321, "cancelled")
	c.notificarPedido("2000009834", "3")
	if evs := c.pedidos(); len(evs) != 2 || evs[1].ID != "pedido:2000009834:cancelled" {
		t.Fatalf("depois do cancelamento = %+v", evs)
	}
}

func TestConferenciaTrazOsPedidosQueMudaram(t *testing.T) {
	c := conectada(t)
	c.ml.venderPedido("2000009834", 987654321, "paid")

	c.svc.reconciliar(context.Background())
	if n := contar(t, c.pool, `SELECT count(*) FROM integracao_mercadolivre.notificacoes
		WHERE account_id=$1 AND topico='orders_v2' AND recurso='/orders/2000009834' AND recebida_ml='reconciliacao:paid'`, c.conta); n != 1 {
		t.Fatalf("notificações da conferência = %d", n)
	}
	c.processar()
	if evs := c.pedidos(); len(evs) != 1 || evs[0].ID != "pedido:2000009834:paid" {
		t.Fatalf("eventos = %+v", evs)
	}
}
