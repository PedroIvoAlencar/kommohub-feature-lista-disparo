package handlers

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/agenciabs7/kommohub/api/gen"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
	"github.com/agenciabs7/kommohub/internal/domain/account"
	transport "github.com/agenciabs7/kommohub/internal/transport/http"
)

// LGPD: direito ao esquecimento. Anonimizar preserva a conversa mas apaga o
// conteúdo pessoal; apagar remove tudo. As duas são definitivas e escopo de
// conta e conversa — nunca varrem a conta inteira.

// ErasePersonalData anonimiza uma conversa: substitui o conteúdo das mensagens,
// zera mídia e transcrição, apaga os resumos e despersonaliza o cabeçalho. A
// conversa continua existindo (para métricas), sem dado pessoal.
func (s *Servidor) ErasePersonalData(ctx context.Context, req gen.ErasePersonalDataRequestObject) (gen.ErasePersonalDataResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	conv, err := s.q().BuscarConversaV1(ctx, dbv1.BuscarConversaV1Params{ID: req.ConversationID, AccountID: req.AccountID})
	if err != nil {
		return nil, transport.NotFound("Conversa não encontrada.")
	}

	// As chaves saem antes do UPDATE: depois dele a coluna está zerada e não há
	// mais como saber o que remover do bucket.
	chaves := s.chavesDeMidiaDaConversa(ctx, req.AccountID, req.ConversationID)

	var msgs, resumos, midias int64
	err = postgres.InTenantTx(ctx, s.pool, req.AccountID, func(tx pgx.Tx) error {
		q := dbv1.New(tx)
		var err error
		midias, _ = q.ContarMidiaDaConversaV1(ctx, dbv1.ContarMidiaDaConversaV1Params{ConversationID: req.ConversationID, AccountID: req.AccountID})
		msgs, err = q.AnonimizarMensagensV1(ctx, dbv1.AnonimizarMensagensV1Params{ConversationID: req.ConversationID, AccountID: req.AccountID})
		if err != nil {
			return err
		}
		resumos, err = q.ApagarResumosDaConversaV1(ctx, dbv1.ApagarResumosDaConversaV1Params{ConversationID: pgUUID(req.ConversationID), AccountID: req.AccountID})
		if err != nil {
			return err
		}
		if err := apagarLinhasDaPlanilha(ctx, q, req.AccountID, conv); err != nil {
			return err
		}
		if err := q.ApagarEnviosDaConversaV1(ctx, dbv1.ApagarEnviosDaConversaV1Params{AccountID: req.AccountID, ConversationID: req.ConversationID}); err != nil {
			return err
		}
		return q.AnonimizarConversaV1(ctx, dbv1.AnonimizarConversaV1Params{ID: req.ConversationID, AccountID: req.AccountID})
	})
	if err != nil {
		return nil, transport.Interno(err)
	}
	s.apagarMidiaDoBucket(ctx, req.AccountID, chaves)

	nResumos, nMidias := int(resumos), int(midias)
	return gen.ErasePersonalData200JSONResponse(gen.PersonalDataErasureResponse{
		ConversationID:     req.ConversationID,
		ErasedAt:           time.Now(),
		MessagesAnonymized: int(msgs),
		SummariesDeleted:   &nResumos,
		MediaDeleted:       &nMidias,
	}), nil
}

// DeleteConversationData apaga por completo os dados de uma conversa: mensagens,
// resumos, inscrições e a própria conversa.
func (s *Servidor) DeleteConversationData(ctx context.Context, req gen.DeleteConversationDataRequestObject) (gen.DeleteConversationDataResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}

	chaves := s.chavesDeMidiaDaConversa(ctx, req.AccountID, req.ConversationID)

	var conversas int64
	err := postgres.InTenantTx(ctx, s.pool, req.AccountID, func(tx pgx.Tx) error {
		q := dbv1.New(tx)
		// O telefone é lido ANTES de apagar: é por ele que se acham as linhas
		// da planilha que nunca ganharam vínculo com a conversa.
		if conv, err := q.BuscarConversaV1(ctx, dbv1.BuscarConversaV1Params{ID: req.ConversationID, AccountID: req.AccountID}); err == nil {
			if err := apagarLinhasDaPlanilha(ctx, q, req.AccountID, conv); err != nil {
				return err
			}
		}
		if _, err := q.ApagarMensagensDaConversaV1(ctx, dbv1.ApagarMensagensDaConversaV1Params{ConversationID: req.ConversationID, AccountID: req.AccountID}); err != nil {
			return err
		}
		if _, err := q.ApagarResumosDaConversaV1(ctx, dbv1.ApagarResumosDaConversaV1Params{ConversationID: pgUUID(req.ConversationID), AccountID: req.AccountID}); err != nil {
			return err
		}
		if err := q.ApagarEnrollmentsDaConversaV1(ctx, dbv1.ApagarEnrollmentsDaConversaV1Params{ConversationID: pgUUID(req.ConversationID), AccountID: req.AccountID}); err != nil {
			return err
		}
		var err error
		conversas, err = q.ApagarConversaV1(ctx, dbv1.ApagarConversaV1Params{ID: req.ConversationID, AccountID: req.AccountID})
		return err
	})
	if err != nil {
		return nil, transport.Interno(err)
	}
	if conversas == 0 {
		return nil, transport.NotFound("Conversa não encontrada.")
	}
	s.apagarMidiaDoBucket(ctx, req.AccountID, chaves)
	return gen.DeleteConversationData204Response{}, nil
}

// chavesDeMidiaDaConversa lista os objetos que a conversa guarda no bucket.
// Erro aqui não interrompe o esquecimento: o dado no banco é o que a lei cobra
// primeiro, e a falha fica no log para alguém limpar o bucket à mão.
func (s *Servidor) chavesDeMidiaDaConversa(ctx context.Context, contaID, conversaID uuid.UUID) []string {
	if s.midia == nil {
		return nil
	}
	chaves, err := s.q().ListarChavesDeMidiaDaConversaV1(ctx, dbv1.ListarChavesDeMidiaDaConversaV1Params{
		ConversationID: conversaID, AccountID: contaID,
	})
	if err != nil {
		s.log.ErrorContext(ctx, "não consegui listar a mídia da conversa antes de apagar — confira o bucket à mão",
			"conta", contaID, "conversa", conversaID, "err", err)
		return nil
	}
	return chaves
}

// apagarMidiaDoBucket roda DEPOIS do commit, e de propósito: desfazer um
// DELETE no S3 não existe, então o arquivo só some quando o banco já concordou
// que a conversa foi esquecida. Cada falha vira ERROR com a chave — é o que
// permite terminar o pedido do titular à mão.
func (s *Servidor) apagarMidiaDoBucket(ctx context.Context, contaID uuid.UUID, chaves []string) {
	if s.midia == nil {
		return
	}
	for _, chave := range chaves {
		if chave == "" {
			continue
		}
		if err := s.midia.Apagar(ctx, contaID, chave); err != nil {
			s.log.ErrorContext(ctx, "mídia não removida do bucket no esquecimento — apague à mão",
				"conta", contaID, "chave", chave, "err", err)
		}
	}
}

// apagarLinhasDaPlanilha tira o titular das importações de planilha: as linhas
// ligadas à conversa e as do mesmo número (com e sem o nono dígito).
func apagarLinhasDaPlanilha(ctx context.Context, q *dbv1.Queries, contaID uuid.UUID, conv dbv1.Conversation) error {
	var fones []string
	if conv.Phone != "" {
		fones = append(account.VariantesDeConversa(conv.Phone), conv.Phone, account.ChaveTelefone(conv.Phone))
	}
	_, err := q.ApagarLinhasDeImportacaoDaConversaV1(ctx, dbv1.ApagarLinhasDeImportacaoDaConversaV1Params{
		AccountID: contaID, ConversationID: pgUUID(conv.ID), Fones: fones,
	})
	return err
}
