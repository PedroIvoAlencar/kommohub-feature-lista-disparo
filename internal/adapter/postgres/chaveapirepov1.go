package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
	"github.com/agenciabs7/kommohub/internal/domain/chaveapi"
	"github.com/agenciabs7/kommohub/internal/platform/auth"
)

// ChaveAPIRepoV1 guarda as chaves de API (migration 021).
type ChaveAPIRepoV1 struct {
	pool *pgxpool.Pool
}

func NovoChaveAPIRepoV1(pool *pgxpool.Pool) *ChaveAPIRepoV1 {
	return &ChaveAPIRepoV1{pool: pool}
}

var _ chaveapi.Repositorio = (*ChaveAPIRepoV1)(nil)

func (r *ChaveAPIRepoV1) Criar(ctx context.Context, n chaveapi.Nova) (chaveapi.Chave, error) {
	var c chaveapi.Chave
	err := InTenantTx(ctx, r.pool, n.ContaID, func(tx pgx.Tx) error {
		l, err := dbv1.New(tx).CriarChaveAPIV1(ctx, dbv1.CriarChaveAPIV1Params{
			AccountID: n.ContaID,
			Nome:      n.Nome,
			Papel:     string(n.Papel),
			Hash:      n.Hash,
			Dica:      n.Dica,
			CriadaPor: n.CriadaPor,
		})
		if err != nil {
			return err
		}
		c = paraChave(dbv1.ListarChavesAPIV1Row(l))
		return nil
	})
	return c, err
}

func (r *ChaveAPIRepoV1) Listar(ctx context.Context, contaID uuid.UUID) ([]chaveapi.Chave, error) {
	var chaves []chaveapi.Chave
	err := InTenantTx(ctx, r.pool, contaID, func(tx pgx.Tx) error {
		linhas, err := dbv1.New(tx).ListarChavesAPIV1(ctx, contaID)
		if err != nil {
			return err
		}
		chaves = make([]chaveapi.Chave, 0, len(linhas))
		for _, l := range linhas {
			chaves = append(chaves, paraChave(l))
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("listando chaves de API: %w", err)
	}
	return chaves, nil
}

func (r *ChaveAPIRepoV1) ContarAtivas(ctx context.Context, contaID uuid.UUID) (int, error) {
	var n int64
	err := InTenantTx(ctx, r.pool, contaID, func(tx pgx.Tx) error {
		var err error
		n, err = dbv1.New(tx).ContarChavesAPIAtivasV1(ctx, contaID)
		return err
	})
	return int(n), err
}

func (r *ChaveAPIRepoV1) Revogar(ctx context.Context, contaID, id uuid.UUID) (bool, error) {
	var linhas int64
	err := InTenantTx(ctx, r.pool, contaID, func(tx pgx.Tx) error {
		var err error
		linhas, err = dbv1.New(tx).RevogarChaveAPIV1(ctx, dbv1.RevogarChaveAPIV1Params{ID: id, AccountID: contaID})
		return err
	})
	return linhas > 0, err
}

// BuscarAtivaPorHash não usa InTenantTx: é a autenticação, e a conta só se
// conhece depois de achar a chave.
func (r *ChaveAPIRepoV1) BuscarAtivaPorHash(ctx context.Context, hash []byte) (chaveapi.Identidade, bool, error) {
	l, err := dbv1.New(r.pool).BuscarChaveAPIAtivaPorHashV1(ctx, hash)
	if errors.Is(err, pgx.ErrNoRows) {
		return chaveapi.Identidade{}, false, nil
	}
	if err != nil {
		return chaveapi.Identidade{}, false, err
	}
	return chaveapi.Identidade{
		ChaveID:   l.ID,
		ContaID:   l.AccountID,
		CriadaPor: l.CriadaPor,
		Papel:     auth.Role(l.Papel),
	}, true, nil
}

func (r *ChaveAPIRepoV1) RegistrarUso(ctx context.Context, contaID, id uuid.UUID) error {
	return InTenantTx(ctx, r.pool, contaID, func(tx pgx.Tx) error {
		return dbv1.New(tx).RegistrarUsoChaveAPIV1(ctx, id)
	})
}

func paraChave(l dbv1.ListarChavesAPIV1Row) chaveapi.Chave {
	return chaveapi.Chave{
		ID:            l.ID,
		ContaID:       l.AccountID,
		Nome:          l.Nome,
		Papel:         auth.Role(l.Papel),
		Dica:          l.Dica,
		CriadaPor:     l.CriadaPor,
		CriadaPorNome: l.CriadaPorNome,
		CriadaEm:      quando(l.CriadaEm),
		UltimoUsoEm:   quandoP(l.UltimoUsoEm),
	}
}

// quandoP é o quando das colunas anuláveis: nulo vira nil, não a data zero.
func quandoP(t pgtype.Timestamptz) *time.Time {
	if !t.Valid {
		return nil
	}
	return &t.Time
}
