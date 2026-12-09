package handlers

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/agenciabs7/kommohub/api/gen"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
	transport "github.com/agenciabs7/kommohub/internal/transport/http"
)

// O histórico de etapa é gravado por um trigger de conversations (migration
// 029), venha a mudança de onde vier. O que o trigger não sabe sozinho é QUEM
// moveu: isso chega pela transação, e é o que este arquivo carrega.

// autorDoMovimento é quem leva o lead de uma etapa a outra. A origem é uma das
// do CHECK de movimentos_de_etapa; o usuário só existe no movimento do painel.
type autorDoMovimento struct {
	origem  string
	usuario uuid.UUID
}

var (
	movidoPeloKommo      = autorDoMovimento{origem: "kommo"}
	movidoPelaIA         = autorDoMovimento{origem: "ia"}
	movidoPelaAutomacao  = autorDoMovimento{origem: "automacao"}
	movidoPelaImportacao = autorDoMovimento{origem: "importacao"}
	movidoPelaIntegracao = autorDoMovimento{origem: "integracao"}
)

func movidoPelaEquipe(usuario uuid.UUID) autorDoMovimento {
	return autorDoMovimento{origem: "painel", usuario: usuario}
}

// marcar avisa o trigger, na transação de q, quem está movendo. Só vale dentro
// de transação: com q do pool, o aviso morre antes da gravação da etapa.
func (a autorDoMovimento) marcar(ctx context.Context, q *dbv1.Queries) error {
	usuario := ""
	if a.usuario != uuid.Nil {
		usuario = a.usuario.String()
	}
	return q.DefinirAutorDoMovimentoV1(ctx, dbv1.DefinirAutorDoMovimentoV1Params{Origem: a.origem, Usuario: usuario})
}

// gravarEtapa grava funil e etapa da conversa dizendo ao histórico quem moveu.
// O aviso e a gravação precisam da mesma transação, por isso ela é aberta aqui.
func (s *Servidor) gravarEtapa(ctx context.Context, autor autorDoMovimento, p dbv1.AtualizarEtapaConversaV1Params) error {
	return postgres.InTenantTx(ctx, s.pool, p.AccountID, func(tx pgx.Tx) error {
		q := dbv1.New(tx)
		if err := autor.marcar(ctx, q); err != nil {
			return err
		}
		return q.AtualizarEtapaConversaV1(ctx, p)
	})
}

// espelharCardMovido grava aqui, na hora, o movimento que acabou de dar certo
// no Kommo, quando o card movido é o da conversa. Esperar o webhook voltar
// deixava o espelho defasado e registrava a IA e as automações como "kommo".
// O eco do webhook, depois, encontra a etapa igual e não grava de novo.
func (s *Servidor) espelharCardMovido(ctx context.Context, contaID uuid.UUID, conv dbv1.Conversation, card int64, funil, etapa string, autor autorDoMovimento) {
	if conv.ExternalLeadID == nil || *conv.ExternalLeadID != card {
		return
	}
	if err := s.gravarEtapa(ctx, autor, dbv1.AtualizarEtapaConversaV1Params{
		ID: conv.ID, AccountID: contaID, Funnel: funil, Stage: etapa,
	}); err != nil {
		s.log.WarnContext(ctx, "card movido no Kommo, mas o espelho local não acompanhou",
			"conta", contaID, "conversa", conv.ID, "err", err)
	}
}

// ListConversationStageHistory devolve o caminho do lead no funil.
func (s *Servidor) ListConversationStageHistory(ctx context.Context, req gen.ListConversationStageHistoryRequestObject) (gen.ListConversationStageHistoryResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	var linhas []dbv1.ListarMovimentosDaConversaV1Row
	err := postgres.InTenantTx(ctx, s.pool, req.AccountID, func(tx pgx.Tx) error {
		q := dbv1.New(tx)
		if _, err := q.BuscarConversaV1(ctx, dbv1.BuscarConversaV1Params{ID: req.ConversationID, AccountID: req.AccountID}); err != nil {
			return err
		}
		var err error
		linhas, err = q.ListarMovimentosDaConversaV1(ctx, dbv1.ListarMovimentosDaConversaV1Params{
			AccountID: req.AccountID, ConversationID: req.ConversationID,
		})
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, transport.NotFound("Conversa não encontrada.")
	}
	if err != nil {
		return nil, transport.Interno(err)
	}

	itens := make([]gen.StageMovement, 0, len(linhas))
	for _, l := range linhas {
		m := gen.StageMovement{
			ID:           l.ID,
			FromPipeline: l.FunilDe,
			FromStage:    l.EtapaDe,
			ToPipeline:   l.FunilPara,
			ToStage:      l.EtapaPara,
			Origin:       gen.StageMovementOrigin(l.Origem),
			MovedAt:      l.Em.Time,
		}
		if l.UsuarioNome != "" {
			nome := l.UsuarioNome
			m.UserName = &nome
		}
		itens = append(itens, m)
	}
	return gen.ListConversationStageHistory200JSONResponse(gen.StageMovementList{Items: itens}), nil
}
