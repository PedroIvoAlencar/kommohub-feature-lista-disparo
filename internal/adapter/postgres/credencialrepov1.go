package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
	"github.com/agenciabs7/kommohub/internal/domain/credencial"
)

// CredencialRepoV1 lê as credenciais cifradas do schema de produção.
type CredencialRepoV1 struct {
	q *dbv1.Queries
}

func NovoCredencialRepoV1(pool *pgxpool.Pool) *CredencialRepoV1 {
	return &CredencialRepoV1{q: dbv1.New(pool)}
}

var _ credencial.Repositorio = (*CredencialRepoV1)(nil)

func (r *CredencialRepoV1) BuscarCifrada(ctx context.Context, contaID uuid.UUID, tipo credencial.Tipo) (string, error) {
	ref, err := r.q.BuscarCredencialV1(ctx, dbv1.BuscarCredencialV1Params{
		AccountID: contaID,
		Kind:      string(tipo),
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return "", credencial.ErrNaoConfigurada
	}
	if err != nil {
		return "", fmt.Errorf("lendo credencial %s: %w", tipo, err)
	}
	return ref, nil
}

func (r *CredencialRepoV1) Subdominio(ctx context.Context, contaID uuid.UUID) (string, error) {
	a, err := r.q.BuscarContaV1(ctx, contaID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", credencial.ErrNaoConfigurada
	}
	if err != nil {
		return "", fmt.Errorf("lendo subdomínio: %w", err)
	}
	return a.Subdomain, nil
}

func (r *CredencialRepoV1) Guardar(ctx context.Context, contaID uuid.UUID, tipo credencial.Tipo, secretRefHex string) error {
	if err := r.q.SalvarCredencialV1(ctx, dbv1.SalvarCredencialV1Params{
		AccountID: contaID,
		Kind:      string(tipo),
		SecretRef: secretRefHex,
	}); err != nil {
		return fmt.Errorf("gravando credencial %s: %w", tipo, err)
	}
	return nil
}

func (r *CredencialRepoV1) Remover(ctx context.Context, contaID uuid.UUID, tipo credencial.Tipo) error {
	if err := r.q.RemoverCredencialV1(ctx, dbv1.RemoverCredencialV1Params{
		AccountID: contaID,
		Kind:      string(tipo),
	}); err != nil {
		return fmt.Errorf("removendo credencial %s: %w", tipo, err)
	}
	return nil
}
