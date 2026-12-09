package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/agenciabs7/kommohub/api/gen"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
	"github.com/agenciabs7/kommohub/internal/domain/conversation"
	"github.com/agenciabs7/kommohub/internal/integracao/protocolo"
	transport "github.com/agenciabs7/kommohub/internal/transport/http"
)

// A fala que chega por uma integração: a pergunta de um anúncio, a resposta
// dada no site da plataforma, o fio que saiu do ar. A fala do cliente segue o
// MESMO caminho da do WhatsApp e do Instagram (reagirAEntrada): automações de
// mensagem recebida e o turno da IA.

// mensagemDaIntegracao despacha um evento de mensagem.
func (s *Servidor) mensagemDaIntegracao(ctx context.Context, slug string, ev protocolo.Evento) error {
	ic, err := s.q().BuscarIntegracaoContaPorExternoV1(ctx, dbv1.BuscarIntegracaoContaPorExternoV1Params{
		AccountID: ev.ContaID, Integracao: slug, ExternoID: ev.ContaExterna,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		// Conta conectada que o núcleo não conhece: o evento da conexão é o
		// primeiro da fila do serviço, então isto é uma conta removida.
		s.log.InfoContext(ctx, "mensagem de conta de integração desconhecida ignorada", "integracao", slug,
			"conta", ev.ContaID, "externa", ev.ContaExterna, "evento", ev.ID)
		return nil
	}
	if err != nil {
		return err
	}
	m := ev.Mensagem
	switch {
	case m.Thread.Encerrada || m.Thread.Bloqueada:
		return s.fioEncerradoNaIntegracao(ctx, slug, ic, ev)
	case m.Direcao == protocolo.DirecaoSaida:
		return s.respostaForaDoKommoHub(ctx, slug, ic, ev)
	}
	return s.falaDoClienteNaIntegracao(ctx, slug, ic, ev)
}

// falaDoClienteNaIntegracao acha ou cria a conversa, abre o fio, grava a fala
// e dispara o que a fala do cliente dispara.
func (s *Servidor) falaDoClienteNaIntegracao(ctx context.Context, slug string, ic dbv1.IntegracaoConta, ev protocolo.Evento) error {
	m := ev.Mensagem
	contaID := ev.ContaID
	conv, err := s.conversaDaIntegracao(ctx, slug, ic, m.De)
	if err != nil {
		return err
	}
	contexto := contextoParaGravar(m.Contexto)
	regras, temRegras := s.regrasDoFio(ctx, slug, m.Thread.Tipo)
	if err := s.q().AbrirThreadV1(ctx, dbv1.AbrirThreadV1Params{
		ConversationID: conv.ID, AccountID: contaID, Tipo: m.Thread.Tipo, Externo: m.Thread.ID,
		Contexto: contexto, Em: pgTimestamptz(ev.Em),
		// O chat da venda bloqueado volta quando o comprador escreve; a
		// pergunta respondida não volta.
		Reabrir: temRegras && !regras.RespostaUnica,
	}); err != nil {
		return fmt.Errorf("abrindo o fio %s: %w", chaveDoFio(m.Thread.Tipo, m.Thread.ID), err)
	}
	// A pergunta do anúncio é pública: o tipo da mensagem diz isso à tela e ao
	// modelo. Sem o manifesto (o serviço acabou de entregar o evento, então
	// ele costuma estar lá), a fala entra como texto.
	tipo := string(gen.MessageTypeText)
	if temRegras && regras.Publica {
		tipo = string(gen.MessageTypeQuestion)
	}
	inserida, err := s.gravarMensagemDaIntegracao(ctx, contaID, conv, slug, m, "in", "lead", tipo, contexto)
	if err != nil || !inserida {
		return err
	}
	s.distribuirSeConfigurado(ctx, contaID, conv, "criacao")
	s.publicarEvento(ctx, contaID, eventoMensagemCriada, conv.ID)
	s.publicarEvento(ctx, contaID, eventoConversaAlterada, conv.ID)
	// Relida: a entrada reabre a conversa encerrada e soma o não-lido.
	if atual, err := s.q().BuscarConversaV1(ctx, dbv1.BuscarConversaV1Params{ID: conv.ID, AccountID: contaID}); err == nil {
		conv = atual
	}
	s.reagirAEntrada(ctx, contaID, conv, conversation.EventoEntrada{
		IDExterno: conversation.IDExterno(m.ID), Texto: m.Texto, Tipo: conversation.Texto, Em: ev.Em,
	})
	return nil
}

// conversaDaIntegracao acha a conversa do cliente ou a cria — uma criação por
// cliente por vez, como no Instagram: duas perguntas seguidas de quem chega
// pela primeira vez abririam duas conversas. A conversa nasce SEM card: no
// Mercado Livre, só a venda abre card.
func (s *Servidor) conversaDaIntegracao(ctx context.Context, slug string, ic dbv1.IntegracaoConta, quem protocolo.Interlocutor) (dbv1.Conversation, error) {
	contaID := ic.AccountID
	buscar := func(q *dbv1.Queries) (dbv1.Conversation, error) {
		return q.BuscarConversaIntegracaoV1(ctx, dbv1.BuscarConversaIntegracaoV1Params{
			AccountID: contaID, IntegracaoContaID: pgUUID(ic.ID), UsuarioID: quem.ID,
		})
	}
	if conv, err := buscar(s.q()); !errors.Is(err, pgx.ErrNoRows) {
		if err == nil && conv.IntegracaoUsuario == "" && quem.Usuario != "" {
			_ = s.q().AtualizarApelidoDaIntegracaoV1(ctx, dbv1.AtualizarApelidoDaIntegracaoV1Params{
				ID: conv.ID, AccountID: contaID, Usuario: quem.Usuario,
			})
			conv.IntegracaoUsuario = quem.Usuario
		}
		if nome := strings.TrimSpace(quem.Nome); err == nil && nome != "" && nome != conv.Name && conv.Name == conv.IntegracaoUsuario {
			_ = s.q().TrocarApelidoPeloNomeV1(ctx, dbv1.TrocarApelidoPeloNomeV1Params{ID: conv.ID, AccountID: contaID, Nome: nome})
			conv.Name = nome
		}
		return conv, err
	}
	chave := "int:" + ic.ID.String() + ":" + quem.ID
	v, err, _ := s.criacoesDeConversa.Do(chave, func() (any, error) {
		ctx, cancelar := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancelar()
		if conv, err := buscar(s.q()); !errors.Is(err, pgx.ErrNoRows) {
			return conv, err
		}
		nome := strings.TrimSpace(quem.Nome)
		if nome == "" {
			nome = quem.Usuario
		}
		if nome == "" {
			m, _ := s.manifestoDe(ctx, slug)
			nome = "Cliente do " + nomeDaIntegracao(slug, m)
		}
		var funil, etapa string
		if primeira, err := s.q().PrimeiraEtapaDaContaV1(ctx, contaID); err == nil {
			funil, etapa = primeira.Funil, primeira.Etapa
		}
		var conv dbv1.Conversation
		err := postgres.InTenantTx(ctx, s.pool, contaID, func(tx pgx.Tx) error {
			q := dbv1.New(tx)
			if err := q.TravarChaveConversaV1(ctx, chave); err != nil {
				return err
			}
			if c, err := buscar(q); !errors.Is(err, pgx.ErrNoRows) {
				conv = c
				return err
			}
			c, err := q.CriarConversaIntegracaoV1(ctx, dbv1.CriarConversaIntegracaoV1Params{
				AccountID: contaID, Canal: slug, IntegracaoContaID: pgUUID(ic.ID), UsuarioID: quem.ID,
				Usuario: quem.Usuario, Name: nome, Funnel: funil, Stage: etapa,
			})
			if errors.Is(err, pgx.ErrNoRows) {
				conv, err = buscar(q)
				return err
			}
			conv = c
			return err
		})
		return conv, err
	})
	if err != nil {
		return dbv1.Conversation{}, err
	}
	return v.(dbv1.Conversation), nil
}

// gravarMensagemDaIntegracao grava a fala. O external_id leva o slug na
// frente (o UNIQUE é global): a reentrega cai no mesmo id e não duplica.
func (s *Servidor) gravarMensagemDaIntegracao(ctx context.Context, contaID uuid.UUID, conv dbv1.Conversation, slug string,
	m *protocolo.Mensagem, direcao, autor, tipo string, contexto json.RawMessage,
) (bool, error) {
	externo := slug + ":" + m.ID
	inserida := false
	err := postgres.InTenantTx(ctx, s.pool, contaID, func(tx pgx.Tx) error {
		q := dbv1.New(tx)
		_, err := q.InserirMensagemIntegracaoV1(ctx, dbv1.InserirMensagemIntegracaoV1Params{
			AccountID: contaID, ConversationID: conv.ID, Direction: direcao, Author: autor, Type: tipo,
			Body: strings.TrimSpace(m.Texto), ExternalID: &externo,
			ThreadExterno: chaveDoFio(m.Thread.Tipo, m.Thread.ID), Contexto: contexto,
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil // reentrega: já gravada
		}
		if err != nil {
			return fmt.Errorf("gravando a mensagem %s: %w", externo, err)
		}
		inserida = true
		if direcao == "in" {
			if err := q.ReabrirConversaPorMensagemV1(ctx, dbv1.ReabrirConversaPorMensagemV1Params{ID: conv.ID, AccountID: contaID}); err != nil {
				return err
			}
			return q.RegistrarEntradaConversaV1(ctx, dbv1.RegistrarEntradaConversaV1Params{ID: conv.ID, AccountID: contaID})
		}
		return q.TocarConversaV1(ctx, dbv1.TocarConversaV1Params{ID: conv.ID, AccountID: contaID})
	})
	return inserida, err
}

// respostaForaDoKommoHub é a resposta que alguém deu pelo site ou app da
// plataforma (o serviço já descartou as que saíram daqui). Entra na thread
// como fala humana e fecha o fio de resposta única.
//
// Na pergunta pública ela NÃO tira a conversa da IA: o vendedor que respondeu
// uma pergunta à mão não decidiu atender o comprador inteiro — as próximas
// perguntas seguem com quem estava.
func (s *Servidor) respostaForaDoKommoHub(ctx context.Context, slug string, ic dbv1.IntegracaoConta, ev protocolo.Evento) error {
	m := ev.Mensagem
	contaID := ev.ContaID
	conv, err := s.conversaDoFio(ctx, ic, m)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil // fio que nunca chegou aqui: nada a mostrar
	}
	if err != nil {
		return err
	}
	inserida, err := s.gravarMensagemDaIntegracao(ctx, contaID, conv, slug, m, "out", "human", string(gen.MessageTypeText), contextoParaGravar(m.Contexto))
	if err != nil || !inserida {
		return err
	}
	if err := s.q().MarcarSaidaDoFioV1(ctx, dbv1.MarcarSaidaDoFioV1Params{
		ConversationID: conv.ID, AccountID: contaID, Tipo: m.Thread.Tipo, Externo: m.Thread.ID, Em: ev.Em,
	}); err != nil {
		return err
	}
	regras, temRegras := s.regrasDoFio(ctx, slug, m.Thread.Tipo)
	if !temRegras || regras.RespostaUnica {
		if _, err := s.q().ResponderThreadV1(ctx, dbv1.ResponderThreadV1Params{
			ConversationID: conv.ID, AccountID: contaID, Tipo: m.Thread.Tipo, Externo: m.Thread.ID,
		}); err != nil {
			return err
		}
	}
	if temRegras && !regras.Publica {
		if _, err := s.q().AssumirConversaV1(ctx, dbv1.AssumirConversaV1Params{ID: conv.ID, AccountID: contaID}); err != nil {
			s.log.WarnContext(ctx, "não assumi a conversa depois da resposta pela plataforma", "conversa", conv.ID, "err", err)
		}
	}
	s.publicarEvento(ctx, contaID, eventoMensagemCriada, conv.ID)
	s.publicarEvento(ctx, contaID, eventoConversaAlterada, conv.ID)
	s.dispararMensagemEnviada(ctx, contaID, conv, m.Texto)
	return nil
}

// fioEncerradoNaIntegracao: a plataforma tirou o fio do ar (a pergunta foi
// apagada, banida, o anúncio fechou). A thread mostra o porquê, e a resposta
// para de mirar nele.
func (s *Servidor) fioEncerradoNaIntegracao(ctx context.Context, slug string, ic dbv1.IntegracaoConta, ev protocolo.Evento) error {
	m := ev.Mensagem
	contaID := ev.ContaID
	conv, err := s.conversaDoFio(ctx, ic, m)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil // a pergunta banida antes de chegar não abre conversa
	}
	if err != nil {
		return err
	}
	status := "encerrada"
	if m.Thread.Bloqueada {
		status = "bloqueada"
	}
	motivo := strings.TrimSpace(m.Thread.Motivo)
	if motivo == "" {
		motivo = "O fio foi encerrado na plataforma."
	}
	if err := s.q().EncerrarThreadV1(ctx, dbv1.EncerrarThreadV1Params{
		ConversationID: conv.ID, AccountID: contaID, Tipo: m.Thread.Tipo, Externo: m.Thread.ID,
		Status: status, Motivo: motivo,
	}); err != nil {
		return err
	}
	evento := *m
	evento.Texto = motivo
	if _, err := s.gravarMensagemDaIntegracao(ctx, contaID, conv, slug, &evento, "out", "system", string(gen.MessageTypeEvent),
		contextoParaGravar(m.Contexto)); err != nil {
		return err
	}
	s.publicarEvento(ctx, contaID, eventoMensagemCriada, conv.ID)
	s.publicarEvento(ctx, contaID, eventoConversaAlterada, conv.ID)
	return nil
}

// conversaDoFio é a conversa do cliente do fio. Resposta e encerramento não
// criam conversa: sem a fala do cliente, não há com quem conversar.
func (s *Servidor) conversaDoFio(ctx context.Context, ic dbv1.IntegracaoConta, m *protocolo.Mensagem) (dbv1.Conversation, error) {
	if m.Direcao == protocolo.DirecaoEntrada {
		return s.q().BuscarConversaIntegracaoV1(ctx, dbv1.BuscarConversaIntegracaoV1Params{
			AccountID: ic.AccountID, IntegracaoContaID: pgUUID(ic.ID), UsuarioID: m.De.ID,
		})
	}
	// A resposta vem do vendedor: o cliente é o dono do fio.
	return s.q().ConversaDoFioDaIntegracaoV1(ctx, dbv1.ConversaDoFioDaIntegracaoV1Params{
		AccountID: ic.AccountID, IntegracaoContaID: pgUUID(ic.ID), Tipo: m.Thread.Tipo, Externo: m.Thread.ID,
	})
}

// contextoParaGravar guarda o que a fala cita. Vazio vira {}.
func contextoParaGravar(c protocolo.Contexto) json.RawMessage {
	if c == (protocolo.Contexto{}) {
		return json.RawMessage("{}")
	}
	b, err := json.Marshal(c)
	if err != nil {
		return json.RawMessage("{}")
	}
	return b
}

// ---------------------------------------------------------------- os fios na tela

// ListConversationThreads devolve os fios da conversa com as regras de cada
// um, e o que uma resposta sem fio escolhido responderia.
func (s *Servidor) ListConversationThreads(ctx context.Context, req gen.ListConversationThreadsRequestObject) (gen.ListConversationThreadsResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	conv, err := s.q().BuscarConversaV1(ctx, dbv1.BuscarConversaV1Params{ID: req.ConversationID, AccountID: req.AccountID})
	if err != nil {
		return nil, transport.NotFound("Conversa não encontrada.")
	}
	out := gen.ConversationThreadList{Items: []gen.ConversationThread{}}
	if !ehIntegracao(conv) {
		return gen.ListConversationThreads200JSONResponse(out), nil
	}
	linhas, err := s.q().ThreadsDaConversaV1(ctx, dbv1.ThreadsDaConversaV1Params{ConversationID: conv.ID, AccountID: req.AccountID})
	if err != nil {
		return nil, transport.Interno(err)
	}
	slug := string(canalDaConversa(conv))
	for _, l := range linhas {
		regras, _ := s.regrasDoFio(ctx, slug, l.Tipo)
		item := gen.ConversationThread{
			Type: l.Tipo, ID: l.Externo, Status: statusDoFio(l.Status),
			Public: regras.Publica, SingleReply: regras.RespostaUnica, MaxChars: regras.MaxCaracteres,
			AcceptsMedia: regras.AceitaMidia, CreatedAt: l.CriadaEm.Time,
			AwaitingReply: l.Status == "aberta" && fioDaConversa{linha: l, regras: regras}.esperaResposta(),
		}
		if regras.SoLatin1 {
			latin1 := true
			item.Latin1Only = &latin1
		}
		if l.Motivo != "" {
			motivo := l.Motivo
			item.Reason = &motivo
		}
		if l.UltimaEntradaEm.Valid {
			t := l.UltimaEntradaEm.Time
			item.LastInboundAt = &t
		}
		var c protocolo.Contexto
		if json.Unmarshal(l.Contexto, &c) == nil {
			item.Context = contextoDoContrato(c)
		}
		out.Items = append(out.Items, item)
	}
	if fio, err := s.fioDaResposta(ctx, req.AccountID, conv, enviaHumano, nil); err == nil {
		out.Next = &gen.MessageThread{Type: fio.linha.Tipo, ID: fio.linha.Externo}
	}
	return gen.ListConversationThreads200JSONResponse(out), nil
}

func statusDoFio(status string) gen.ConversationThreadStatus {
	switch status {
	case "respondida":
		return gen.ConversationThreadStatusAnswered
	case "encerrada":
		return gen.ConversationThreadStatusClosed
	case "bloqueada":
		return gen.ConversationThreadStatusBlocked
	}
	return gen.ConversationThreadStatusOpen
}
