package handlers

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/agenciabs7/kommohub/api/gen"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
	transport "github.com/agenciabs7/kommohub/internal/transport/http"
)

// Webhooks de entrada. A autenticação (HMAC + timestamp) já aconteceu no
// middleware, sobre o corpo bruto; aqui o trabalho é registrar o evento uma
// única vez e devolver 202 rápido — quem processa é o worker (fase 4). A fila
// entrega ao menos uma vez, então o registro é o ponto de idempotência.

// ReceiveKommoWebhook recebe os eventos do CRM (lead criado, etapa alterada) e
// roda a ponte em linha: o evento vira o gatilho do motor de automações. O
// Kommo envia form-encoded; o contrato também aceita JSON.
func (s *Servidor) ReceiveKommoWebhook(ctx context.Context, req gen.ReceiveKommoWebhookRequestObject) (gen.ReceiveKommoWebhookResponseObject, error) {
	payload := gen.WebhookPayload{}
	switch {
	case req.JSONBody != nil:
		payload = *req.JSONBody
	case req.FormdataBody != nil:
		payload = *req.FormdataBody
	}

	ack, err := s.registrarEvento(ctx, req.AccountID, "kommo", payload)
	if err != nil {
		return nil, err
	}

	// Reentrega (duplicado) não reprocessa: a primeira entrega já rodou o motor.
	if ack.Duplicate == nil {
		if _, err := s.ProcessarEventoKommo(ctx, req.AccountID, payload); err != nil {
			// Fica processed = false — retrabalho visível; o CRM recebe 200 mesmo
			// assim, reentregar agora não consertaria nada.
			s.log.WarnContext(ctx, "ponte do webhook do Kommo falhou",
				"conta", req.AccountID, "err", err)
		} else if ack.EventID != nil {
			_ = s.q().MarcarEventoProcessadoV1(ctx, dbv1.MarcarEventoProcessadoV1Params{
				AccountID: pgUUID(req.AccountID), Source: "kommo", ExternalID: *ack.EventID,
			})
		}
	}
	// 200, não 202: o Kommo valida a URL do webhook com um POST e recusa
	// qualquer status fora de 200 como "Invalid URL" ao assinar.
	return gen.ReceiveKommoWebhook200JSONResponse(ack), nil
}

// ReceiveWhatsappWebhook recebe os eventos do servidor uazapi (mensagem nova,
// status de conexão) e ingere em linha: produção roda sem fila, e a ingestão é
// um punhado de escritas rápidas — só o turno de IA sai da requisição.
func (s *Servidor) ReceiveWhatsappWebhook(ctx context.Context, req gen.ReceiveWhatsappWebhookRequestObject) (gen.ReceiveWhatsappWebhookResponseObject, error) {
	payload := gen.WebhookPayload{}
	if req.Body != nil {
		payload = *req.Body
	}

	ack, err := s.registrarEvento(ctx, req.AccountID, "uazapi", payload)
	if err != nil {
		return nil, err
	}

	// Reentrega (duplicado) não reprocessa: a primeira entrega já ingeriu.
	if ack.Duplicate == nil {
		if _, err := s.ProcessarEventoWhatsApp(ctx, req.AccountID, payload); err != nil {
			// O evento fica registrado com processed = false — é o retrabalho
			// visível de um reprocessador futuro. O provedor recebe 202 mesmo
			// assim: reentregar agora não consertaria nada.
			s.log.WarnContext(ctx, "ingestão do webhook de WhatsApp falhou",
				"conta", req.AccountID, "err", err)
		} else if ack.EventID != nil {
			_ = s.q().MarcarEventoProcessadoV1(ctx, dbv1.MarcarEventoProcessadoV1Params{
				AccountID: pgUUID(req.AccountID), Source: "uazapi", ExternalID: *ack.EventID,
			})
		}
	}
	return gen.ReceiveWhatsappWebhook202JSONResponse(ack), nil
}

// TriggerAutomationWebhook é o gatilho externo de uma regra (Salesbot /
// Pipeline Digital do Kommo chamam esta URL). O token autentica: é o id da
// regra — aleatório o bastante para funcionar como credencial, e a conta dona
// sai da própria regra.
//
// Responde depois de gravar o evento e executa em seguida, fora da requisição
// (ver automacao_disparo.go): o Kommo espera 2 segundos, e uma regra com
// mensagem gerada pela IA passa disso.
func (s *Servidor) TriggerAutomationWebhook(ctx context.Context, req gen.TriggerAutomationWebhookRequestObject) (gen.TriggerAutomationWebhookResponseObject, error) {
	regraID, err := uuid.Parse(req.Token)
	if err != nil {
		// Token ilegível responde igual a token inexistente: 404, sem confirmar
		// nada a quem está chutando.
		return nil, transport.NotFound("Webhook não encontrado.")
	}

	regra, err := s.q().BuscarAutomacaoPorIDV1(ctx, regraID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, transport.NotFound("Webhook não encontrado.")
	}
	if err != nil {
		return nil, transport.Interno(err)
	}
	if !regra.Active {
		return nil, transport.Conflict("automacao_inativa", "Esta automação está desativada. Ative-a no painel para receber disparos.")
	}

	// O corpo que não diz sobre quem agir volta como 422 agora, para quem
	// configurou a chamada — gravado e respondido com 202, o erro só
	// apareceria no histórico, longe de quem pode consertá-lo.
	if _, err := alvosDoDisparo(req.Body); err != nil {
		return nil, err
	}

	// Cada disparo é um evento novo — gatilho manual repetido é legítimo, então
	// o external_id é único por chamada, sem deduplicação.
	payload := map[string]any{"rule_id": regra.ID.String()}
	if req.Body != nil {
		payload["input"] = *req.Body
	}
	corpo, err := json.Marshal(payload)
	if err != nil {
		return nil, transport.Interno(err)
	}

	eventoID := uuid.NewString()
	err = postgres.InTenantTx(ctx, s.pool, regra.AccountID, func(tx pgx.Tx) error {
		_, err := dbv1.New(tx).RegistrarWebhookEventV1(ctx, dbv1.RegistrarWebhookEventV1Params{
			AccountID:  pgUUID(regra.AccountID),
			Source:     "hook",
			ExternalID: eventoID,
			Payload:    corpo,
		})
		return err
	})
	if err != nil {
		return nil, transport.Interno(err)
	}

	s.processarDisparoEmSegundoPlano(ctx, regra.AccountID, eventoID)
	return gen.TriggerAutomationWebhook202JSONResponse(gen.WebhookAck{Ok: true, EventID: &eventoID}), nil
}

// registrarEvento valida a conta, deduplica e grava o evento de um provedor.
func (s *Servidor) registrarEvento(ctx context.Context, contaID uuid.UUID, source string, payload gen.WebhookPayload) (gen.WebhookAck, error) {
	// A conta do path precisa existir — uma URL com conta inventada é 404, não
	// uma linha órfã em webhook_events.
	if _, err := s.q().BuscarNomeContaV1(ctx, contaID); err != nil {
		return gen.WebhookAck{}, transport.NotFound("Conta não encontrada.")
	}

	corpo, err := json.Marshal(payload)
	if err != nil {
		return gen.WebhookAck{}, transport.Interno(err)
	}
	externalID := idExternoDoEvento(payload, corpo)

	duplicado := false
	err = postgres.InTenantTx(ctx, s.pool, contaID, func(tx pgx.Tx) error {
		_, err := dbv1.New(tx).RegistrarWebhookEventV1(ctx, dbv1.RegistrarWebhookEventV1Params{
			AccountID:  pgUUID(contaID),
			Source:     source,
			ExternalID: externalID,
			Payload:    corpo,
		})
		if errors.Is(err, pgx.ErrNoRows) {
			// ON CONFLICT DO NOTHING não devolveu linha: o evento já estava
			// registrado. Reentrega é esperada — ack normal, marcado.
			duplicado = true
			return nil
		}
		return err
	})
	if err != nil {
		return gen.WebhookAck{}, transport.Interno(err)
	}

	ack := gen.WebhookAck{Ok: true, EventID: &externalID}
	if duplicado {
		d := true
		ack.Duplicate = &d
	}
	return ack, nil
}

// idExternoDoEvento acha o identificador do evento no payload — os provedores
// usam chaves diferentes — e cai num hash determinístico do corpo quando não
// há nenhum. O hash preserva a deduplicação: a mesma entrega repetida produz o
// mesmo id.
func idExternoDoEvento(payload gen.WebhookPayload, corpo []byte) string {
	for _, chave := range []string{"id", "event_id", "messageid", "message_id"} {
		if v, ok := payload[chave]; ok {
			if s, ok := v.(string); ok && s != "" {
				return s
			}
			if n, ok := v.(float64); ok {
				return int64Str(int64(n))
			}
		}
	}
	// uazapi costuma aninhar: {"message": {"id": ...}}
	if m, ok := payload["message"].(map[string]any); ok {
		if s, ok := m["id"].(string); ok && s != "" {
			return s
		}
	}
	soma := sha256.Sum256(corpo)
	return hex.EncodeToString(soma[:])
}
