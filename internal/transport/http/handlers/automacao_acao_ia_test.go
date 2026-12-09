package handlers

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"testing"

	"github.com/google/uuid"

	"github.com/agenciabs7/kommohub/api/gen"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
	"github.com/agenciabs7/kommohub/internal/domain/agent"
)

// Cobre os guardas de enviar_mensagem_ia que não precisam de banco nem de
// chave da OpenAI — a simulação de ponta a ponta (com LLM e WhatsApp de
// verdade) fica fora daqui pelo mesmo motivo de enviar_mensagem em
// acoes_restantes_test.go: nenhuma das duas tem um dublê de agent.LLM hoje.
func TestAcaoEnviarMensagemIA_Guardas(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	contaID := uuid.New()

	acao := func(js string) gen.AutomationAction {
		var ac gen.AutomationAction
		if err := json.Unmarshal([]byte(js), &ac); err != nil {
			t.Fatalf("ação de teste ilegível: %v", err)
		}
		return ac
	}
	valida := acao(`{"type":"enviar_mensagem_ia","instruction":"retome o contato"}`)

	t.Run("conversa sem telefone não chega a tentar gerar nada", func(t *testing.T) {
		s := NovoServidor(Deps{Log: log})
		res, ok := s.acaoEnviarMensagemIA(context.Background(), contaID, dbv1.Conversation{Phone: ""}, valida)
		if ok || res != "conversa sem telefone" {
			t.Errorf("res=%q ok=%v, queria \"conversa sem telefone\"/false", res, ok)
		}
	})

	t.Run("sem serviço de credenciais, a conta se comporta como solo — erro, não pânico", func(t *testing.T) {
		s := NovoServidor(Deps{Log: log}) // Credenciais e NovoLLM ausentes de propósito
		res, ok := s.acaoEnviarMensagemIA(context.Background(), contaID, dbv1.Conversation{Phone: "5511999999999"}, valida)
		if ok || res != "IA indisponível neste processo" {
			t.Errorf("res=%q ok=%v, queria \"IA indisponível neste processo\"/false", res, ok)
		}
	})
}

// A consulta obrigatória só força o que pode ser cumprido: flag ligada E
// ferramenta oferecida (catálogo conectado) — forçar ferramenta fora da lista
// é 400 na OpenAI.
func TestForcarBuscaDeProdutos(t *testing.T) {
	com := []agent.Ferramenta{{Nome: "mover_card"}, {Nome: "buscar_produtos"}}
	sem := []agent.Ferramenta{{Nome: "mover_card"}}

	if got := forcarBuscaDeProdutos(com, true); got != "buscar_produtos" {
		t.Errorf("flag ligada + ferramenta oferecida: %q, queria buscar_produtos", got)
	}
	if got := forcarBuscaDeProdutos(com, false); got != "" {
		t.Errorf("flag desligada devia devolver vazio, veio %q", got)
	}
	if got := forcarBuscaDeProdutos(sem, true); got != "" {
		t.Errorf("sem catálogo conectado devia devolver vazio, veio %q", got)
	}
}

// As travas de movimento comparam a etapa REAL do card (lida do Kommo na hora)
// com a de destino — a etapa local pode estar defasada, e foi assim que a
// regra "2h sem resposta" seguiu demovendo cards da frente do funil mesmo com
// a condição de etapa certa.
func TestRecusaMovimentoDoCard(t *testing.T) {
	funilA, funilB := uuid.New(), uuid.New()
	etapa := func(funil uuid.UUID, nome string, sort int32) dbv1.PipelineStage {
		return dbv1.PipelineStage{ID: uuid.New(), PipelineID: funil, Name: nome, Sort: sort}
	}

	casos := []struct {
		nota      string
		atual     dbv1.PipelineStage
		destino   dbv1.PipelineStage
		permitir  bool
		querVetar bool
	}{
		{"avançar no mesmo funil pode", etapa(funilA, "Entrada", 10), etapa(funilA, "Negociação", 100), false, false},
		{"retroceder é vedado por padrão", etapa(funilA, "Follow triagem", 110), etapa(funilA, "Contato inicial", 20), false, true},
		{"retroceder com permitir_retroceder pode", etapa(funilA, "Follow triagem", 110), etapa(funilA, "Contato inicial", 20), true, false},
		{"trocar de funil é vedado mesmo com permitir", etapa(funilA, "Entrada", 10), etapa(funilB, "Entrada", 10), true, true},
		{"mesmo sort não é retrocesso", etapa(funilA, "A", 50), etapa(funilA, "B", 50), false, false},
	}
	for _, c := range casos {
		motivo := recusaMovimentoDoCard(c.atual, c.destino, c.permitir)
		if (motivo != "") != c.querVetar {
			t.Errorf("%s: motivo=%q, queria vetar=%v", c.nota, motivo, c.querVetar)
		}
	}
}
