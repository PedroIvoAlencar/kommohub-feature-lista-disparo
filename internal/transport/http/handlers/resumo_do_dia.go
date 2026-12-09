package handlers

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/agenciabs7/kommohub/api/gen"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
	transport "github.com/agenciabs7/kommohub/internal/transport/http"
)

// Resumo e auditoria SOB DEMANDA.
//
// Nada de resumo nasce sozinho: ou o gestor pede de UM lead (generateSummary),
// ou pede o DIA inteiro aqui. Resumir tudo automaticamente gastava IA em
// conversa que ninguém ia ler e enchia a tela de resumo sem dono — e resumo
// gerado sem pedido é auditoria sem leitor.

// RunSummaries gera os resumos (com auditoria) das conversas de um dia.
func (s *Servidor) RunSummaries(ctx context.Context, req gen.RunSummariesRequestObject) (gen.RunSummariesResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	if req.Body == nil {
		return nil, transport.BadRequest("Informe o dia a resumir.")
	}
	soFaltantes := req.Body.OnlyMissing == nil || *req.Body.OnlyMissing

	r, err := s.RodarResumosDoDia(ctx, req.AccountID, req.Body.Date.Time, soFaltantes)
	if err != nil {
		return nil, err
	}
	return gen.RunSummaries200JSONResponse(r), nil
}

// RodarResumosDoDia é o núcleo: acha as conversas com mensagem no dia e gera o
// resumo de cada uma. O dia é lido no fuso da CONTA — "ontem" para a loja é o
// dia dela, não o do servidor.
//
// Uma conversa que falha não derruba o lote: o gestor prefere 30 resumos e um
// erro a nenhum resumo.
func (s *Servidor) RodarResumosDoDia(ctx context.Context, contaID uuid.UUID, dia time.Time, soFaltantes bool) (gen.SummariesRunResponse, error) {
	local := s.localDaConta(ctx, contaID)
	inicio := time.Date(dia.Year(), dia.Month(), dia.Day(), 0, 0, 0, 0, local)
	fim := inicio.AddDate(0, 0, 1)

	linhas, err := s.q().ConversasComMensagemNoDiaV1(ctx, dbv1.ConversasComMensagemNoDiaV1Params{
		AccountID: contaID,
		Inicio:    pgTimestamptz(inicio),
		Fim:       pgTimestamptz(fim),
	})
	if err != nil {
		return gen.SummariesRunResponse{}, transport.Interno(err)
	}

	r := gen.SummariesRunResponse{
		Date:          openapiData(inicio),
		Conversations: len(linhas),
	}
	for _, l := range linhas {
		if soFaltantes && l.JaTemResumo {
			r.Skipped++
			continue
		}
		if _, err := s.GerarResumo(ctx, contaID, l.ID); err != nil {
			// Conversa sem mensagem para resumir é pulo, não erro: acontece quando
			// a única mensagem do dia é mídia sem texto.
			if transport.EhBadRequest(err) {
				r.Skipped++
				continue
			}
			s.log.WarnContext(ctx, "resumo do dia falhou numa conversa",
				"conta", contaID, "conversa", l.ID, "err", err)
			r.Failed++
			continue
		}
		r.Generated++
	}
	return r, nil
}
