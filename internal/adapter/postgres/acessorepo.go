package postgres

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/agenciabs7/kommohub/internal/adapter/postgres/db"
	"github.com/agenciabs7/kommohub/internal/domain/acesso"
)

// AcessoRepo implementa acesso.Repositorio sobre as queries geradas.
//
// Todas as operações aqui são cross-tenant por natureza — quem está logando
// ainda não tem conta corrente —, então usam o pool direto e não InTenantTx.
type AcessoRepo struct {
	q *db.Queries
}

func NovoAcessoRepo(pool *pgxpool.Pool) *AcessoRepo {
	return &AcessoRepo{q: db.New(pool)}
}

var _ acesso.Repositorio = (*AcessoRepo)(nil)

// semLinha traduz o "não achei" do pgx para o erro do domínio, para que o
// serviço não precise conhecer o driver.
func semLinha(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return acesso.ErrNaoEncontrado
	}
	return err
}

func paraUsuario(u db.User) acesso.Usuario {
	out := acesso.Usuario{
		ID:          u.ID,
		OrgID:       u.OrgID,
		Email:       u.Email,
		Nome:        u.Name,
		SenhaHash:   u.PasswordHash,
		SuperAdmin:  u.IsSuperAdmin,
		MFAAtivo:    u.MfaEnabled,
		MFASegredo:  u.MfaSecretEnc,
		FalhasLogin: int(u.FailedLogins),
		CriadoEm:    u.CreatedAt,
	}
	if u.LockedUntil.Valid {
		t := u.LockedUntil.Time
		out.TravadoAte = &t
	}
	return out
}

func (r *AcessoRepo) BuscarUsuarioPorEmail(ctx context.Context, email string) (acesso.Usuario, error) {
	u, err := r.q.BuscarUsuarioPorEmail(ctx, email)
	if err != nil {
		return acesso.Usuario{}, semLinha(err)
	}
	return paraUsuario(u), nil
}

func (r *AcessoRepo) BuscarUsuarioPorID(ctx context.Context, id uuid.UUID) (acesso.Usuario, error) {
	u, err := r.q.BuscarUsuarioPorID(ctx, id)
	if err != nil {
		return acesso.Usuario{}, semLinha(err)
	}
	return paraUsuario(u), nil
}

func (r *AcessoRepo) RegistrarLoginOk(ctx context.Context, id uuid.UUID) error {
	if err := r.q.RegistrarLoginOk(ctx, id); err != nil {
		return fmt.Errorf("registrando login: %w", err)
	}
	return nil
}

func (r *AcessoRepo) RegistrarLoginFalho(ctx context.Context, id uuid.UUID) (*time.Time, error) {
	row, err := r.q.RegistrarLoginFalho(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("registrando falha de login: %w", semLinha(err))
	}
	if row.LockedUntil.Valid {
		t := row.LockedUntil.Time
		return &t, nil
	}
	return nil, nil
}

func (r *AcessoRepo) AtualizarSenha(ctx context.Context, id uuid.UUID, hash string) error {
	if err := r.q.AtualizarSenha(ctx, db.AtualizarSenhaParams{ID: id, PasswordHash: hash}); err != nil {
		return fmt.Errorf("gravando senha: %w", err)
	}
	return nil
}

// ---------------------------------------------------------------- refresh

func (r *AcessoRepo) CriarRefresh(ctx context.Context, t acesso.RefreshToken) error {
	p := db.CriarRefreshTokenParams{
		ID:        t.ID,
		UserID:    t.UsuarioID,
		FamilyID:  t.FamiliaID,
		TokenHash: t.Hash,
		ExpiresAt: t.ExpiraEm,
	}
	if t.UserAgent != "" {
		ua := t.UserAgent
		p.UserAgent = &ua
	}
	if ip, err := netip.ParseAddr(t.IP); err == nil {
		p.Ip = &ip
	}

	if _, err := r.q.CriarRefreshToken(ctx, p); err != nil {
		return fmt.Errorf("gravando refresh token: %w", err)
	}
	return nil
}

func (r *AcessoRepo) BuscarRefreshPorHash(ctx context.Context, hash []byte) (acesso.RefreshToken, error) {
	t, err := r.q.BuscarRefreshTokenPorHash(ctx, hash)
	if err != nil {
		return acesso.RefreshToken{}, semLinha(err)
	}

	out := acesso.RefreshToken{
		ID:        t.ID,
		UsuarioID: t.UserID,
		FamiliaID: t.FamilyID,
		Hash:      t.TokenHash,
		ExpiraEm:  t.ExpiresAt,
	}
	if t.RevokedAt.Valid {
		x := t.RevokedAt.Time
		out.RevogadoEm = &x
	}
	if t.UserAgent != nil {
		out.UserAgent = *t.UserAgent
	}
	if t.Ip != nil {
		out.IP = t.Ip.String()
	}
	return out, nil
}

func (r *AcessoRepo) RotacionarRefresh(ctx context.Context, antigoID, novoID uuid.UUID) error {
	err := r.q.RotacionarRefreshToken(ctx, db.RotacionarRefreshTokenParams{
		ID:         antigoID,
		ReplacedBy: pgtype.UUID{Bytes: novoID, Valid: true},
	})
	if err != nil {
		return fmt.Errorf("rotacionando refresh token: %w", err)
	}
	return nil
}

func (r *AcessoRepo) RevogarFamilia(ctx context.Context, familiaID uuid.UUID) error {
	if _, err := r.q.RevogarFamilia(ctx, familiaID); err != nil {
		return fmt.Errorf("revogando família de refresh: %w", err)
	}
	return nil
}

// ---------------------------------------------------------------- reset

func (r *AcessoRepo) InvalidarResetsPendentes(ctx context.Context, usuarioID uuid.UUID) error {
	if err := r.q.InvalidarResetsPendentes(ctx, usuarioID); err != nil {
		return fmt.Errorf("invalidando resets pendentes: %w", err)
	}
	return nil
}

func (r *AcessoRepo) CriarReset(ctx context.Context, x acesso.ResetSenha) error {
	p := db.CriarResetDeSenhaParams{
		UserID:    x.UsuarioID,
		TokenHash: x.Hash,
		ExpiresAt: x.ExpiraEm,
	}
	if ip, err := netip.ParseAddr(x.IPSolicitante); err == nil {
		p.RequestedIp = &ip
	}

	if _, err := r.q.CriarResetDeSenha(ctx, p); err != nil {
		return fmt.Errorf("criando reset de senha: %w", err)
	}
	return nil
}

func (r *AcessoRepo) BuscarResetPorHash(ctx context.Context, hash []byte) (acesso.ResetSenha, error) {
	x, err := r.q.BuscarResetPorHash(ctx, hash)
	if err != nil {
		return acesso.ResetSenha{}, semLinha(err)
	}

	out := acesso.ResetSenha{
		ID:        x.ID,
		UsuarioID: x.UserID,
		Hash:      x.TokenHash,
		ExpiraEm:  x.ExpiresAt,
	}
	if x.UsedAt.Valid {
		t := x.UsedAt.Time
		out.UsadoEm = &t
	}
	return out, nil
}

func (r *AcessoRepo) MarcarResetUsado(ctx context.Context, id uuid.UUID) (bool, error) {
	linhas, err := r.q.MarcarResetUsado(ctx, id)
	if err != nil {
		return false, fmt.Errorf("marcando reset como usado: %w", err)
	}
	// Zero linhas significa que outra requisição consumiu o link primeiro.
	return linhas > 0, nil
}
