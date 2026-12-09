package mercadolivre

import (
	"context"
	"errors"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/agenciabs7/kommohub/internal/integracao/mercadolivre/banco"
	"github.com/agenciabs7/kommohub/internal/integracao/mercadolivre/ml"
	"github.com/agenciabs7/kommohub/internal/integracao/protocolo"
)

// As vendas. O tópico orders_v2 avisa que um pedido mudou; o estado se lê
// nele. Cada estado vira um evento "pedido:<id>:<status>": a venda que passa
// de "aguardando pagamento" para "paga" é dois eventos, e o mesmo estado lido
// de novo (reentrega, conferência) é o mesmo evento — o núcleo deduplica.
//
// O pedido não traz mais o nome do comprador (o Mercado Livre o tirou da API
// de pedidos); o apelido público vem do cadastro dele (compradorML).

// pedidoCompletoML é o pedido como a API devolve.
type pedidoCompletoML struct {
	ID          idDoML  `json:"id"`
	Status      string  `json:"status"`
	DateCreated string  `json:"date_created"`
	TotalAmount float64 `json:"total_amount"`
	CurrencyID  string  `json:"currency_id"`
	PackID      idDoML  `json:"pack_id"`
	Buyer       struct {
		ID int64 `json:"id"`
	} `json:"buyer"`
	Seller struct {
		ID int64 `json:"id"`
	} `json:"seller"`
	OrderItems []struct {
		Item struct {
			ID    string `json:"id"`
			Title string `json:"title"`
		} `json:"item"`
		Quantity  int     `json:"quantity"`
		UnitPrice float64 `json:"unit_price"`
	} `json:"order_items"`
}

// idDoPedido lê o id no recurso da notificação ("/orders/2000003508897196").
func idDoPedido(recurso string) (string, bool) {
	id, ok := strings.CutPrefix(recurso, "/orders/")
	if !ok {
		return "", false
	}
	_, err := strconv.ParseInt(id, 10, 64)
	return id, err == nil
}

// tratarPedido é o tratador do tópico orders_v2.
func (s *Servico) tratarPedido(ctx context.Context, n banco.Notificacao, c banco.Conexao) (string, string, error) {
	id, ok := idDoPedido(n.Recurso)
	if !ok {
		return "descartada", "recurso de pedido ilegível: " + n.Recurso, nil
	}
	token, err := s.tokenDaConexao(ctx, c.ID)
	if errors.Is(err, ErrConexaoInativa) {
		return "descartada", "a conexão do vendedor não está ativa", nil
	}
	if err != nil {
		return "", "", err
	}
	var p pedidoCompletoML
	err = s.ml.Obter(ctx, token, "/orders/"+url.PathEscape(id), &p)
	if errors.Is(err, ml.ErrNaoEncontrado) {
		return "descartada", "o pedido não existe mais no Mercado Livre", nil
	}
	if err != nil {
		return "", "", err
	}
	if p.Seller.ID != 0 && p.Seller.ID != c.SellerID {
		return "descartada", "o pedido é de outro vendedor", nil
	}
	if p.Buyer.ID == 0 || p.Status == "" {
		return "descartada", "o pedido veio sem comprador ou sem status", nil
	}
	if err := s.enfileirarTodos(ctx, []protocolo.Evento{s.eventoDoPedido(ctx, token, c, p)}); err != nil {
		return "", "", err
	}
	return "processada", "", nil
}

func (s *Servico) eventoDoPedido(ctx context.Context, token string, c banco.Conexao, p pedidoCompletoML) protocolo.Evento {
	id := string(p.ID)
	pedido := protocolo.Pedido{
		ID: id, PackID: string(p.PackID), Status: p.Status, Total: p.TotalAmount, Moeda: p.CurrencyID,
		Link:      "https://www.mercadolivre.com.br/vendas/" + id + "/detalhe",
		Comprador: s.compradorML(ctx, token, p.Buyer.ID),
		CriadoEm:  tempoDoML(p.DateCreated, s.agora()),
	}
	for _, it := range p.OrderItems {
		pedido.Itens = append(pedido.Itens, protocolo.ItemDoPedido{
			ItemID: it.Item.ID, Titulo: it.Item.Title, Quantidade: it.Quantity, PrecoUnitario: it.UnitPrice,
		})
	}
	return protocolo.Evento{
		ID: "pedido:" + id + ":" + p.Status, Tipo: protocolo.EventoPedido, ContaID: c.AccountID,
		ContaExterna: strconv.FormatInt(c.SellerID, 10), Em: s.agora(), Pedido: &pedido,
	}
}

// reconciliarPedidos anota os pedidos que mudaram nos últimos dois dias. A
// chave inclui o status: o pedido que ficou pago depois de conferido volta a
// ser conferido, e o mesmo status não entra duas vezes.
func (s *Servico) reconciliarPedidos(ctx context.Context, c banco.Conexao, token string) (int, error) {
	desde := s.agora().UTC().Add(-48 * time.Hour).Format("2006-01-02T15:00:00.000-00:00")
	anotadas := 0
	for offset := 0; offset < tetoDaBusca; offset += paginaDaBusca {
		var pagina struct {
			Results []struct {
				ID     idDoML `json:"id"`
				Status string `json:"status"`
			} `json:"results"`
		}
		caminho := "/orders/search?seller=" + strconv.FormatInt(c.SellerID, 10) +
			"&order.date_last_updated.from=" + url.QueryEscape(desde) + "&sort=date_desc" +
			"&limit=" + strconv.Itoa(paginaDaBusca) + "&offset=" + strconv.Itoa(offset)
		if err := s.ml.Obter(ctx, token, caminho, &pagina); err != nil {
			return anotadas, err
		}
		for _, p := range pagina.Results {
			if p.ID == "" {
				continue
			}
			if err := s.q().AnotarNotificacao(ctx, banco.AnotarNotificacaoParams{
				AccountID: c.AccountID, SellerID: c.SellerID, Topico: "orders_v2",
				Recurso: "/orders/" + string(p.ID), RecebidaMl: "reconciliacao:" + p.Status, Origem: "reconciliacao",
			}); err != nil {
				return anotadas, err
			}
			anotadas++
		}
		if len(pagina.Results) < paginaDaBusca {
			break
		}
	}
	return anotadas, nil
}
