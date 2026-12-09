package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/agenciabs7/kommohub/api/gen"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
)

// A ponte dos eventos do Kommo: add_lead e status_lead viram os gatilhos
// lead_criado e etapa_alterada do motor de automações. O Kommo manda
// form-encoded com chaves de colchete (`leads[status][0][id]`), que o binding
// do contrato entrega como chaves literais; a dupla entrega do cutover pode
// mandar a mesma coisa em JSON aninhado. O parser aceita as duas formas —
// esta é a fronteira onde o formato do CRM morre.

// eventoKommo é um evento de lead já normalizado, com os ids EXTERNOS do CRM
// (o motor reverte para os locais em montarContextoAutomacao).
type eventoKommo struct {
	Gatilho       gen.TriggerType
	LeadExternoID int64
	FunilExterno  *int64
	EtapaExterna  *int64
	EtapaAnterior *int64
	// ValorCentavos é o price do card, quando o evento o traz. É o valor do
	// negócio da Máquina de Vendas; ausente, a conversa fica com o que tinha.
	ValorCentavos *int64
}

// ProcessarEventoKommo resolve a conversa de cada lead do evento e roda as
// automações do gatilho correspondente. Lead sem conversa não roda nada — as
// automações agem sobre conversas, e um card criado à mão no CRM ainda não
// tem uma. Devolve quantos eventos dispararam o motor.
func (s *Servidor) ProcessarEventoKommo(ctx context.Context, contaID uuid.UUID, payload gen.WebhookPayload) (int, error) {
	processados := 0
	for _, ev := range eventosDoKommo(payload) {
		lead := ev.LeadExternoID
		conv, err := s.q().BuscarConversaPorLeadExternoV1(ctx, dbv1.BuscarConversaPorLeadExternoV1Params{
			AccountID: contaID, ExternalLeadID: &lead,
		})
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		}
		if err != nil {
			return processados, err
		}

		// O evento de etapa é a fonte mais fresca de onde o card está — propaga
		// para o espelho local ANTES de rodar as automações. Sem isto o
		// funil/etapa da conversa só mudava no sync, e a defasagem acumulada
		// fazia condição de etapa casar errado: em 01/09, 65% das conversas de
		// uma conta divergiam do CRM, e a regra "2h sem resposta" disparava
		// para leads que já estavam à frente no funil (as travas de movimento
		// seguravam o estrago, mas cada tentativa virava ruído no histórico).
		if ev.EtapaExterna != nil {
			if nomes, err := s.q().NomesDaEtapaExternaV1(ctx, dbv1.NomesDaEtapaExternaV1Params{
				AccountID: contaID, ExternalID: ev.EtapaExterna,
			}); err == nil {
				// Gravar ANTES de rodar o motor é o que importa: o motor
				// re-busca a conversa do banco e já enxerga a etapa nova.
				if err := s.gravarEtapa(ctx, movidoPeloKommo, dbv1.AtualizarEtapaConversaV1Params{
					ID: conv.ID, AccountID: contaID, Funnel: nomes.FunilNome, Stage: nomes.EtapaNome,
				}); err != nil {
					s.log.WarnContext(ctx, "não propaguei a etapa do evento para a conversa",
						"conversa", conv.ID, "err", err)
				}
			}
			// Etapa externa sem espelho local (funil recém-criado no CRM, sync
			// atrasado): não grava palpite — o sync traz na próxima passada.
		}
		if ev.ValorCentavos != nil {
			s.gravarValorDoNegocio(ctx, contaID, conv.ID, *ev.ValorCentavos)
		}

		ctxEvento, err := json.Marshal(contextoEvento{
			FunilExternoID:    ev.FunilExterno,
			EtapaExternaID:    ev.EtapaExterna,
			EtapaAntExternaID: ev.EtapaAnterior,
		})
		if err != nil {
			return processados, err
		}
		if _, err := s.RodarAutomacoesDoEvento(ctx, contaID, string(ev.Gatilho), conv.ID, ctxEvento); err != nil {
			s.log.WarnContext(ctx, "automações do evento do Kommo falharam",
				"conta", contaID, "gatilho", ev.Gatilho, "conversa", conv.ID, "err", err)
			continue
		}
		processados++
	}
	return processados, nil
}

// gravarValorDoNegocio guarda o valor do card na conversa. Falhar não segura
// o evento: o valor é para o painel, as automações não dependem dele.
func (s *Servidor) gravarValorDoNegocio(ctx context.Context, contaID, conversaID uuid.UUID, centavos int64) {
	err := postgres.InTenantTx(ctx, s.pool, contaID, func(tx pgx.Tx) error {
		return dbv1.New(tx).AtualizarValorDaConversaV1(ctx, dbv1.AtualizarValorDaConversaV1Params{
			ValorCentavos: centavos, ID: conversaID, AccountID: contaID,
		})
	})
	if err != nil {
		s.log.WarnContext(ctx, "não gravei o valor do negócio que veio do Kommo", "conversa", conversaID, "err", err)
	}
}

// eventosDoKommo normaliza o payload do webhook do Kommo. As seções que
// importam são leads[add] (lead criado) e leads[status] (etapa alterada);
// cada uma traz uma lista de leads com id, status_id, pipeline_id e — no
// status — old_status_id.
func eventosDoKommo(payload gen.WebhookPayload) []eventoKommo {
	secoes := map[string]gen.TriggerType{
		"add":    gen.TriggerTypeLeadCriado,
		"status": gen.TriggerTypeEtapaAlterada,
	}

	var eventos []eventoKommo
	for secao, gatilho := range secoes {
		for _, campos := range leadsDaSecao(payload, secao) {
			id := inteiroDe(campos["id"])
			if id == 0 {
				continue
			}
			ev := eventoKommo{Gatilho: gatilho, LeadExternoID: id}
			if v := inteiroDe(campos["pipeline_id"]); v != 0 {
				ev.FunilExterno = &v
			}
			if v := inteiroDe(campos["status_id"]); v != 0 {
				ev.EtapaExterna = &v
			}
			if v := inteiroDe(campos["old_status_id"]); v != 0 {
				ev.EtapaAnterior = &v
			}
			// O Kommo manda o price na unidade da moeda da conta, como na API.
			if bruto, veio := campos["price"]; veio {
				v := inteiroDe(bruto) * 100
				ev.ValorCentavos = &v
			}
			eventos = append(eventos, ev)
		}
	}
	return eventos
}

// leadsDaSecao junta as duas formas do payload num só formato: índice → campos.
func leadsDaSecao(payload gen.WebhookPayload, secao string) map[string]map[string]any {
	porIndice := map[string]map[string]any{}

	// Forma achatada do form-encoded: leads[status][0][id] = "123".
	prefixo := "leads[" + secao + "]["
	for chave, valor := range payload {
		resto, ok := strings.CutPrefix(chave, prefixo)
		if !ok {
			continue
		}
		// resto = `0][id]` → índice `0`, campo `id`.
		indice, campoBruto, ok := strings.Cut(resto, "][")
		if !ok {
			continue
		}
		campo := strings.TrimSuffix(campoBruto, "]")
		if porIndice[indice] == nil {
			porIndice[indice] = map[string]any{}
		}
		porIndice[indice][campo] = valor
	}

	// Forma aninhada do JSON: {"leads": {"status": [{"id": 123, ...}]}}.
	if leads, ok := payload["leads"].(map[string]any); ok {
		if lista, ok := leads[secao].([]any); ok {
			for i, item := range lista {
				campos, ok := item.(map[string]any)
				if !ok {
					continue
				}
				porIndice["json:"+strconv.Itoa(i)] = campos
			}
		}
	}
	return porIndice
}

// inteiroDe converte o que o binding entregar — string do form, float64 do
// JSON, lista de um elemento — num int64. Zero significa "não veio".
func inteiroDe(v any) int64 {
	switch t := v.(type) {
	case string:
		n, _ := strconv.ParseInt(strings.TrimSpace(t), 10, 64)
		return n
	case float64:
		return int64(t)
	case int64:
		return t
	case []any:
		if len(t) == 1 {
			return inteiroDe(t[0])
		}
	case []string:
		if len(t) == 1 {
			return inteiroDe(t[0])
		}
	}
	return 0
}
