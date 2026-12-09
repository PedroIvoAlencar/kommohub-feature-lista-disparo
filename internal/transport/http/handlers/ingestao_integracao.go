package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/agenciabs7/kommohub/api/gen"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
	"github.com/agenciabs7/kommohub/internal/integracao/protocolo"
	transport "github.com/agenciabs7/kommohub/internal/transport/http"
)

// A entrada dos serviços de integração: um evento por requisição, assinado
// com o segredo da integração. O serviço reentrega até receber 2xx, então
// tudo aqui é idempotente — e um evento que não interessa mais (conta que
// removeu a integração) responde 200 para a entrega parar.

// ReceiveIntegrationEvent confere a assinatura, deduplica e despacha.
func (s *Servidor) ReceiveIntegrationEvent(ctx context.Context, req gen.ReceiveIntegrationEventRequestObject) (gen.ReceiveIntegrationEventResponseObject, error) {
	slug := string(req.Integration)
	segredo := s.integracoes.Segredo(slug)
	if len(segredo) == 0 {
		return nil, transport.NotFound("Esta integração não está disponível nesta instalação.")
	}
	corpo := transport.CorpoCru(ctx)
	if err := protocolo.Conferir(segredo, http.MethodPost, protocolo.Rota(protocolo.RotaEventos, slug),
		deref(req.Params.XIntegracaoTimestamp), deref(req.Params.XIntegracaoAssinatura), corpo, time.Now()); err != nil {
		s.log.WarnContext(ctx, "evento de integração recusado", "integracao", slug, "err", err)
		return nil, transport.Unauthorized("A assinatura do evento não confere.")
	}

	var ev protocolo.Evento
	dec := json.NewDecoder(bytes.NewReader(corpo))
	if err := dec.Decode(&ev); err != nil {
		return nil, transport.BadRequest("O evento da integração não é um JSON válido.")
	}
	if err := ev.Validar(); err != nil {
		return nil, transport.BadRequest("Evento da integração inválido: " + err.Error() + ".")
	}

	ligada, err := s.q().IntegracaoAtivaV1(ctx, dbv1.IntegracaoAtivaV1Params{AccountID: ev.ContaID, Integracao: slug})
	if err != nil {
		return nil, transport.Interno(err)
	}
	if !ligada {
		// Conta que removeu a integração (ou que nunca a teve): nada a fazer, e
		// o 200 faz o serviço parar de reentregar.
		s.log.InfoContext(ctx, "evento de integração desligada ignorado", "integracao", slug, "conta", ev.ContaID, "evento", ev.ID)
		return gen.ReceiveIntegrationEvent200Response{}, nil
	}

	chave := slug + ":" + ev.ID
	jaFeito, err := s.registrarEventoDeIntegracao(ctx, ev.ContaID, chave, corpo)
	if err != nil {
		return nil, transport.Interno(err)
	}
	if jaFeito {
		return gen.ReceiveIntegrationEvent200Response{}, nil
	}
	if err := s.processarEventoDeIntegracao(ctx, slug, ev); err != nil {
		// 500 faz o serviço reentregar; o evento fica registrado e não
		// processado, e a próxima entrega processa de novo.
		s.log.WarnContext(ctx, "evento de integração não processado", "integracao", slug, "conta", ev.ContaID,
			"evento", ev.ID, "err", err)
		return nil, transport.Interno(err)
	}
	if err := s.q().MarcarEventoProcessadoV1(ctx, dbv1.MarcarEventoProcessadoV1Params{
		AccountID: pgUUID(ev.ContaID), Source: "integracao", ExternalID: chave,
	}); err != nil {
		s.log.WarnContext(ctx, "evento de integração processado mas não marcado", "evento", chave, "err", err)
	}
	return gen.ReceiveIntegrationEvent200Response{}, nil
}

// registrarEventoDeIntegracao grava o evento e diz se ele JÁ foi processado
// numa entrega anterior. Registrado e não processado volta como "não feito":
// a entrega anterior caiu no meio e esta termina o serviço.
func (s *Servidor) registrarEventoDeIntegracao(ctx context.Context, contaID uuid.UUID, chave string, carga []byte) (bool, error) {
	novo := false
	err := postgres.InTenantTx(ctx, s.pool, contaID, func(tx pgx.Tx) error {
		_, err := dbv1.New(tx).RegistrarWebhookEventV1(ctx, dbv1.RegistrarWebhookEventV1Params{
			AccountID: pgUUID(contaID), Source: "integracao", ExternalID: chave, Payload: carga,
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		novo = err == nil
		return err
	})
	if err != nil || novo {
		return false, err
	}
	processado, err := s.q().EventoDeIntegracaoProcessadoV1(ctx, chave)
	if err != nil {
		return false, err
	}
	return processado, nil
}

func (s *Servidor) processarEventoDeIntegracao(ctx context.Context, slug string, ev protocolo.Evento) error {
	switch ev.Tipo {
	case protocolo.EventoConexao:
		return s.conexaoDaIntegracao(ctx, slug, ev)
	case protocolo.EventoMensagem:
		return s.mensagemDaIntegracao(ctx, slug, ev)
	case protocolo.EventoPedido:
		return s.pedidoDaIntegracao(ctx, slug, ev)
	default:
		// Tipo que esta versão não conhece: o evento fica registrado (dá para
		// reprocessar) e a entrega para.
		s.log.InfoContext(ctx, "evento de integração ainda não tratado", "integracao", slug, "tipo", ev.Tipo, "evento", ev.ID)
		return nil
	}
}

// conexaoDaIntegracao espelha o estado de uma conta conectada. Quando ela cai
// (expirou, revogou na plataforma), a equipe fica sabendo pela central — é a
// diferença entre "as perguntas pararam de chegar" e "reconecte o Mercado
// Livre".
func (s *Servidor) conexaoDaIntegracao(ctx context.Context, slug string, ev protocolo.Evento) error {
	c := ev.Conexao
	m, _ := s.manifestoDe(ctx, slug)
	nome := nomeDaIntegracao(slug, m)
	antes, errAntes := s.q().ListarIntegracaoContasV1(ctx, dbv1.ListarIntegracaoContasV1Params{AccountID: ev.ContaID, Integracao: slug})
	if errAntes != nil {
		return errAntes
	}
	estavaConectada := false
	for _, a := range antes {
		if a.ExternoID == ev.ContaExterna {
			estavaConectada = a.Status == protocolo.ConexaoConectada
		}
	}

	conta, err := s.q().GuardarIntegracaoContaV1(ctx, dbv1.GuardarIntegracaoContaV1Params{
		AccountID: ev.ContaID, Integracao: slug, ExternoID: ev.ContaExterna,
		Usuario: c.Usuario, Nome: c.Nome, Status: c.Status, MotivoStatus: c.Motivo, Fonte: nome,
	})
	if err != nil {
		return err
	}
	if c.Status == protocolo.ConexaoExpirada && estavaConectada {
		quem := conta.Usuario
		if quem == "" {
			quem = conta.ExternoID
		}
		motivo := c.Motivo
		if motivo == "" {
			motivo = "A plataforma não aceitou mais o acesso a esta conta."
		}
		if _, err := s.q().CriarNotificacaoV1(ctx, dbv1.CriarNotificacaoV1Params{
			AccountID: pgUUID(ev.ContaID), Event: "integracao", Category: "integracao", Level: "warning",
			Title: fmt.Sprintf("O %s de %s desconectou", nome, quem),
			Body:  motivo + " O que vem desta conta parou de chegar ao painel. Conecte de novo em Integrações › " + nome + ".",
		}); err != nil {
			s.log.WarnContext(ctx, "não consegui avisar a equipe da integração expirada", "err", err)
		}
	}
	s.log.InfoContext(ctx, "conta de integração atualizada", "integracao", slug, "conta", ev.ContaID,
		"externa", ev.ContaExterna, "status", c.Status)
	s.publicarIntegracao(ctx, ev.ContaID)
	return nil
}
