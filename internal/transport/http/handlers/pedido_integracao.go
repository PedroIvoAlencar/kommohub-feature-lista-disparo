package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/agenciabs7/kommohub/api/gen"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
	"github.com/agenciabs7/kommohub/internal/domain/account"
	"github.com/agenciabs7/kommohub/internal/integracao/protocolo"
)

// A venda que vira lead.
//
// Com "cada venda cria um lead" ligado na conta conectada, o primeiro estado
// de uma venda abre (ou reaproveita) o card do comprador e o leva para a etapa
// escolhida — só para frente, no card mais antigo, como toda movimentação
// automática. Os estados seguintes (paga, cancelada) viram nota. A thread da
// conversa registra cada um. Card com conversa nunca é apagado: a venda
// cancelada fica no card, como nota.

// vendaAbreCard: estados com que a venda chega e ainda vale como negócio. A
// que já nasce cancelada (ou invalidada por fraude) não abre card.
func vendaAbreCard(status string) bool {
	switch status {
	case "cancelled", "invalid":
		return false
	}
	return true
}

// statusDaVenda é o estado da venda em português.
func statusDaVenda(status string) string {
	switch status {
	case "paid":
		return "paga"
	case "confirmed":
		return "confirmada, esperando pagamento"
	case "payment_required":
		return "esperando pagamento"
	case "payment_in_process":
		return "pagamento em análise"
	case "partially_paid":
		return "paga em parte"
	case "partially_refunded":
		return "reembolsada em parte"
	case "pending_cancel":
		return "em cancelamento"
	case "cancelled":
		return "cancelada"
	case "invalid":
		return "invalidada pelo Mercado Livre"
	}
	return status
}

// itensDaVenda é "2× Colchão Casal Molas, 1× Travesseiro".
func itensDaVenda(p *protocolo.Pedido) string {
	partes := make([]string, 0, len(p.Itens))
	for _, it := range p.Itens {
		partes = append(partes, fmt.Sprintf("%d× %s", it.Quantidade, it.Titulo))
	}
	return strings.Join(partes, ", ")
}

// resumoDaVenda é a linha da thread: "Venda 2000009834 paga · R$ 159,80 ·
// 2× Colchão Casal Molas".
func resumoDaVenda(nome string, p *protocolo.Pedido) string {
	linha := fmt.Sprintf("Venda %s no %s %s · %s", p.ID, nome, statusDaVenda(p.Status), formatarPreco(p.Total, p.Moeda))
	if itens := itensDaVenda(p); itens != "" {
		linha += " · " + itens
	}
	return linha
}

// notaDaVenda é a nota do card: o que foi comprado, por quanto, por quem e o
// link para a venda.
func notaDaVenda(nome string, p *protocolo.Pedido, primeira bool) string {
	if !primeira {
		return fmt.Sprintf("Venda %s no %s: agora %s.\n%s", p.ID, nome, statusDaVenda(p.Status), p.Link)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Nova venda no %s — %s (%s).", nome, formatarPreco(p.Total, p.Moeda), statusDaVenda(p.Status))
	if itens := itensDaVenda(p); itens != "" {
		b.WriteString("\n" + itens)
	}
	quem := p.Comprador.Usuario
	if quem == "" {
		quem = p.Comprador.ID
	}
	fmt.Fprintf(&b, "\nComprador: %s\nVenda %s: %s", quem, p.ID, p.Link)
	return b.String()
}

// pedidoDaIntegracao trata um estado de uma venda.
func (s *Servidor) pedidoDaIntegracao(ctx context.Context, slug string, ev protocolo.Evento) error {
	p := ev.Pedido
	contaID := ev.ContaID
	ic, err := s.q().BuscarIntegracaoContaPorExternoV1(ctx, dbv1.BuscarIntegracaoContaPorExternoV1Params{
		AccountID: contaID, Integracao: slug, ExternoID: ev.ContaExterna,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		s.log.InfoContext(ctx, "venda de conta de integração desconhecida ignorada", "integracao", slug, "conta", contaID, "evento", ev.ID)
		return nil
	}
	if err != nil {
		return err
	}
	if !ic.LeadPorPedido {
		// A conta não quer a venda no funil: nem conversa, nem card.
		return nil
	}
	m, _ := s.manifestoDe(ctx, slug)
	nome := nomeDaIntegracao(slug, m)

	conv, err := s.conversaDaIntegracao(ctx, slug, ic, p.Comprador)
	if err != nil {
		return err
	}
	prefixo := slug + ":pedido:" + p.ID + ":"
	vista, err := s.q().VendaJaVistaV1(ctx, dbv1.VendaJaVistaV1Params{ConversationID: conv.ID, AccountID: contaID, Prefixo: prefixo})
	if err != nil {
		return err
	}
	primeira := !vista

	// A thread registra o estado. A reentrega do mesmo estado cai no mesmo
	// external_id e para aqui: nada de nota em dobro.
	preco := p.Total
	titulo := ""
	if len(p.Itens) > 0 {
		titulo = p.Itens[0].Titulo
	}
	contexto, _ := json.Marshal(protocolo.Contexto{PedidoID: p.ID, Titulo: titulo, Preco: &preco, Moeda: p.Moeda, Link: p.Link})
	externo := slug + ":" + ev.ID
	inserida := false
	if err := postgres.InTenantTx(ctx, s.pool, contaID, func(tx pgx.Tx) error {
		_, err := dbv1.New(tx).InserirMensagemIntegracaoV1(ctx, dbv1.InserirMensagemIntegracaoV1Params{
			AccountID: contaID, ConversationID: conv.ID, Direction: "out", Author: "system",
			Type: string(gen.MessageTypeEvent), Body: resumoDaVenda(nome, p), ExternalID: &externo, Contexto: contexto,
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		inserida = err == nil
		return err
	}); err != nil {
		return err
	}
	if !inserida {
		return nil
	}
	_ = s.q().TocarConversaV1(ctx, dbv1.TocarConversaV1Params{ID: conv.ID, AccountID: contaID})
	s.distribuirSeConfigurado(ctx, contaID, conv, "criacao")
	s.publicarEvento(ctx, contaID, eventoMensagemCriada, conv.ID)

	kc, errKommo := s.clienteKommo(ctx, contaID)
	if errKommo != nil {
		kc = nil // CRM nativo: a conversa é o lead
	}
	switch {
	case primeira && vendaAbreCard(p.Status):
		s.vendaNoFunil(ctx, contaID, conv, ic, kc, nome, p)
	case !primeira && kc != nil:
		s.notaNoCardDaVenda(ctx, conv, kc, notaDaVenda(nome, p, false))
	}
	s.publicarEvento(ctx, contaID, eventoConversaAlterada, conv.ID)
	return nil
}

// vendaNoFunil é o primeiro estado da venda: o card (o que já existe, ou um
// novo), a nota com o que foi vendido, a tag e a etapa escolhida.
func (s *Servidor) vendaNoFunil(ctx context.Context, contaID uuid.UUID, conv dbv1.Conversation, ic dbv1.IntegracaoConta,
	kc account.KommoClient, nome string, p *protocolo.Pedido,
) {
	var etapa *dbv1.PipelineStage
	if ic.EtapaDoPedido.Valid {
		if e, err := s.q().BuscarEtapaV1(ctx, dbv1.BuscarEtapaV1Params{ID: uuid.UUID(ic.EtapaDoPedido.Bytes), AccountID: contaID}); err == nil {
			etapa = &e
		}
	}
	if kc != nil {
		conv = s.cardDaVenda(ctx, contaID, conv, kc, etapa, nome)
		s.notaNoCardDaVenda(ctx, conv, kc, notaDaVenda(nome, p, true))
		if alvo, ok := s.cardAlvo(ctx, conv, kc); ok {
			if err := kc.AdicionarTag(ctx, alvo, nome); err != nil {
				s.log.WarnContext(ctx, "card da venda sem a tag", "lead", alvo, "err", err)
			}
		}
	}
	if etapa == nil {
		return
	}
	// Card que já existia (o comprador perguntou antes, ou é a segunda venda)
	// anda até a etapa — só para frente; o card novo já nasceu nela.
	motivo, ok := s.moverParaEtapa(ctx, contaID, conv, kc, *etapa, false, movidoPelaIntegracao)
	s.log.InfoContext(ctx, "venda levada à etapa do funil", "conta", contaID, "conversa", conv.ID, "venda", p.ID,
		"etapa", etapa.Name, "movido", ok, "resultado", motivo)
}

// cardDaVenda devolve a conversa com card. Sem card ainda, cria um no Kommo —
// na etapa da venda, quando há — e liga à conversa. Uma criação por conversa
// por vez: dois estados da mesma venda chegando juntos abririam dois cards.
func (s *Servidor) cardDaVenda(ctx context.Context, contaID uuid.UUID, conv dbv1.Conversation, kc account.KommoClient,
	etapa *dbv1.PipelineStage, plataforma string,
) dbv1.Conversation {
	if conv.ExternalLeadID != nil && *conv.ExternalLeadID != 0 {
		return conv
	}
	v, err, _ := s.criacoesDeConversa.Do("card:"+conv.ID.String(), func() (any, error) {
		atual, err := s.q().BuscarConversaV1(ctx, dbv1.BuscarConversaV1Params{ID: conv.ID, AccountID: contaID})
		if err != nil {
			return conv, err
		}
		if atual.ExternalLeadID != nil && *atual.ExternalLeadID != 0 {
			return atual, nil
		}
		// O comprador não tem telefone: o apelido na plataforma é o que acha o
		// card no Kommo até o número aparecer.
		quem := atual.IntegracaoUsuario
		if quem == "" {
			quem = "comprador " + atual.IntegracaoUsuarioID
		}
		novo := account.NovoLead{Nome: atual.Name, Apelido: quem + " no " + plataforma}
		if etapa != nil && etapa.ExternalID != nil {
			if funil, err := s.q().BuscarFunilV1(ctx, dbv1.BuscarFunilV1Params{ID: etapa.PipelineID, AccountID: contaID}); err == nil && funil.ExternalID != nil {
				novo.FunilExternoID, novo.EtapaExternaID = *funil.ExternalID, *etapa.ExternalID
			}
		}
		id, err := kc.CriarLeadCom(ctx, novo)
		if err != nil || id == 0 {
			s.log.WarnContext(ctx, "não consegui criar o card da venda no Kommo", "conta", contaID, "conversa", conv.ID, "err", err)
			return atual, nil
		}
		funil, nomeEtapa, _ := s.EtapaDoCard(ctx, contaID, kc, id)
		if funil == "" {
			funil, nomeEtapa = atual.Funnel, atual.Stage
		}
		if n, err := s.q().DefinirCardDaConversaIntegracaoV1(ctx, dbv1.DefinirCardDaConversaIntegracaoV1Params{
			ID: atual.ID, AccountID: contaID, ExternalLeadID: &id, Funnel: funil, Stage: nomeEtapa,
		}); err != nil || n == 0 {
			s.log.WarnContext(ctx, "card da venda criado mas não ligado à conversa", "conversa", conv.ID, "lead", id, "err", err)
			return atual, nil
		}
		atual.ExternalLeadID, atual.Funnel, atual.Stage = &id, funil, nomeEtapa
		s.log.InfoContext(ctx, "card aberto pela venda", "conta", contaID, "conversa", conv.ID, "lead", id)
		return atual, nil
	})
	if err != nil {
		// Sem reler a conversa não dá para saber se outra venda já abriu o
		// card: melhor ficar sem do que abrir um segundo.
		s.log.WarnContext(ctx, "card da venda não aberto: conversa não relida", "conversa", conv.ID, "err", err)
	}
	if c, ok := v.(dbv1.Conversation); ok {
		return c
	}
	return conv
}

// notaNoCardDaVenda escreve no card mais antigo do comprador.
func (s *Servidor) notaNoCardDaVenda(ctx context.Context, conv dbv1.Conversation, kc account.KommoClient, nota string) {
	alvo, ok := s.cardAlvo(ctx, conv, kc)
	if !ok {
		return
	}
	if err := kc.CriarNota(ctx, alvo, nota); err != nil {
		s.log.WarnContext(ctx, "nota da venda não gravada no card", "lead", alvo, "err", err)
	}
}
