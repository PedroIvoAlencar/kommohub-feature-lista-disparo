package handlers

import (
	"context"
	"testing"

	"github.com/google/uuid"
)

// TestEtapaCasaPeloParFunilEStatus_SimulacaoComBanco cobre a função com mais
// camadas e menos testes do módulo: montarContextoAutomacao, que reverte os
// ids externos do Kommo para os locais.
//
// O caso central é o dos status de fechamento: 142 (ganha) e 143 (perdida)
// repetem o MESMO id em todo funil da conta. Resolver a etapa pelo id sozinho
// acha a de um funil qualquer — e a condição de etapa da regra passa a casar
// com o funil errado. Foi um incidente real ("venda ganha sumiu de um funil"),
// e a correção foi casar pelo PAR (funil, status).
func TestEtapaCasaPeloParFunilEStatus_SimulacaoComBanco(t *testing.T) {
	s := novaSuite(t)
	ctx := context.Background()

	funilA, funilB := uuid.New(), uuid.New()
	mustExec(t, s.DB, `INSERT INTO pipelines (id, account_id, external_id, name) VALUES ($1,$2,10,'Funil Vendas')`, funilA, s.ContaID)
	mustExec(t, s.DB, `INSERT INTO pipelines (id, account_id, external_id, name) VALUES ($1,$2,20,'Funil Locacao')`, funilB, s.ContaID)

	etapa := func(funil uuid.UUID, externo int64, nome string) uuid.UUID {
		id := uuid.New()
		mustExec(t, s.DB, `INSERT INTO pipeline_stages (id, account_id, pipeline_id, external_id, name) VALUES ($1,$2,$3,$4,$5)`,
			id, s.ContaID, funil, externo, nome)
		return id
	}
	ganhoA := etapa(funilA, 142, "Venda ganha")
	ganhoB := etapa(funilB, 142, "Venda ganha")
	novoA := etapa(funilA, 101, "Novo lead")

	conv := uuid.New()
	mustExec(t, s.DB, `INSERT INTO conversations (id, account_id, name, phone) VALUES ($1,$2,'Marina','5583911115555')`,
		conv, s.ContaID)
	c := buscarConv(t, s.DB, conv)

	i64 := func(v int64) *int64 { return &v }

	// Camada 1 — o PAR decide: status 142 no funil externo 20 é o ganho do
	// funil de LOCAÇÃO, não o primeiro 142 que a busca achar.
	ctxA := s.Srv.montarContextoAutomacao(ctx, s.ContaID, c, contextoEvento{FunilExternoID: i64(20), EtapaExternaID: i64(142)})
	if ctxA.EtapaID != ganhoB {
		t.Errorf("par (funil 20, status 142) resolveu %s; queria o ganho da Locação (%s) — ganhoA=%s", ctxA.EtapaID, ganhoB, ganhoA)
	}

	// Camada 2 — sem o funil no evento, o id sozinho resolve quando é único.
	ctxB := s.Srv.montarContextoAutomacao(ctx, s.ContaID, c, contextoEvento{EtapaExternaID: i64(101)})
	if ctxB.EtapaID != novoA {
		t.Errorf("status 101 sozinho resolveu %s, queria %s", ctxB.EtapaID, novoA)
	}

	// Camada 3 — sem NADA no evento (o caso do tick periódico), a etapa vem do
	// estado gravado na conversa, por nome. Sem esta camada, "revalidar só os
	// leads na etapa X" era impossível de escrever numa regra periódica.
	mustExec(t, s.DB, `UPDATE conversations SET funnel='Funil Vendas', stage='Novo lead' WHERE id=$1`, conv)
	ctxC := s.Srv.montarContextoAutomacao(ctx, s.ContaID, buscarConv(t, s.DB, conv), contextoEvento{})
	if ctxC.EtapaID != novoA {
		t.Errorf("etapa por nome resolveu %s, queria %s", ctxC.EtapaID, novoA)
	}

	// E quando nada resolve, EtapaID fica NULO — e etapa nula não casa condição
	// de etapa, em vez de casar com qualquer coisa.
	mustExec(t, s.DB, `UPDATE conversations SET funnel='', stage='' WHERE id=$1`, conv)
	ctxD := s.Srv.montarContextoAutomacao(ctx, s.ContaID, buscarConv(t, s.DB, conv), contextoEvento{})
	if ctxD.EtapaID != uuid.Nil {
		t.Errorf("sem informação nenhuma, EtapaID devia ficar nulo; veio %s", ctxD.EtapaID)
	}
}
