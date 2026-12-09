package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/agenciabs7/kommohub/internal/adapter/postgres/db"
	"github.com/agenciabs7/kommohub/internal/domain/conta"
	"github.com/agenciabs7/kommohub/internal/platform/auth"
)

// ContaRepo implementa conta.Repositorio.
//
// Tudo aqui é cross-tenant por natureza: resolver quais contas um usuário
// enxerga acontece antes de existir conta corrente, então usa o pool direto.
// O RLS entra depois, nas rotas com escopo, via InTenantTx.
type ContaRepo struct {
	pool *pgxpool.Pool
	q    *db.Queries
}

func NovoContaRepo(pool *pgxpool.Pool) *ContaRepo {
	return &ContaRepo{pool: pool, q: db.New(pool)}
}

// comoUsuario roda a query com o RLS amarrado ao usuário.
//
// memberships tem RLS: sem fixar app.current_user_id, a policy não casa e a
// consulta volta vazia — sem erro, o que é a pior forma de falhar.
func (r *ContaRepo) comoUsuario(ctx context.Context, usuarioID uuid.UUID, fn func(*db.Queries) error) error {
	return InUserTx(ctx, r.pool, usuarioID, func(tx pgx.Tx) error {
		return fn(db.New(tx))
	})
}

var _ conta.Repositorio = (*ContaRepo)(nil)

func semConta(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return conta.ErrNaoEncontrada
	}
	return err
}

func texto(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func ponteiro(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func (r *ContaRepo) ListarDoUsuario(ctx context.Context, usuarioID uuid.UUID) ([]conta.Conta, error) {
	var linhas []db.ListarContasDoUsuarioRow
	err := r.comoUsuario(ctx, usuarioID, func(q *db.Queries) error {
		var e error
		linhas, e = q.ListarContasDoUsuario(ctx, usuarioID)
		return e
	})
	if err != nil {
		return nil, fmt.Errorf("listando contas: %w", err)
	}

	out := make([]conta.Conta, 0, len(linhas))
	for _, l := range linhas {
		c := conta.Conta{
			ID:            l.ID,
			OrgID:         l.OrgID,
			Nome:          l.Name,
			Modo:          conta.Modo(l.Mode),
			Subdominio:    texto(l.Subdomain),
			Cor:           l.Color,
			Iniciais:      texto(l.Initials),
			StatusKommo:   string(l.KommoStatus),
			StatusZap:     string(l.WhatsappStatus),
			TokenHint:     texto(l.KommoTokenHint),
			CriadaEm:      l.CreatedAt,
			Papel:         auth.Role(l.Role),
			AgenteAtivo:   l.AgentActive,
			ConversasHoje: int(l.ConversationsToday),
		}
		if l.LastSyncAt.Valid {
			t := l.LastSyncAt.Time
			c.UltimoSync = &t
		}
		out = append(out, c)
	}
	return out, nil
}

func (r *ContaRepo) Buscar(ctx context.Context, id uuid.UUID) (conta.Conta, error) {
	l, err := r.q.BuscarConta(ctx, id)
	if err != nil {
		return conta.Conta{}, semConta(err)
	}

	c := conta.Conta{
		ID:            l.ID,
		OrgID:         l.OrgID,
		Nome:          l.Name,
		Modo:          conta.Modo(l.Mode),
		Subdominio:    texto(l.Subdomain),
		Cor:           l.Color,
		Iniciais:      texto(l.Initials),
		StatusKommo:   string(l.KommoStatus),
		StatusZap:     string(l.WhatsappStatus),
		TokenHint:     texto(l.KommoTokenHint),
		CriadaEm:      l.CreatedAt,
		AgenteAtivo:   l.AgentActive,
		ConversasHoje: int(l.ConversationsToday),
	}
	if l.LastSyncAt.Valid {
		t := l.LastSyncAt.Time
		c.UltimoSync = &t
	}
	return c, nil
}

func (r *ContaRepo) PapelDoUsuario(ctx context.Context, usuarioID, contaID uuid.UUID) (auth.Role, error) {
	var row db.BuscarPapelNaContaRow
	err := r.comoUsuario(ctx, usuarioID, func(q *db.Queries) error {
		var e error
		row, e = q.BuscarPapelNaConta(ctx, db.BuscarPapelNaContaParams{
			UserID:    usuarioID,
			AccountID: contaID,
		})
		return e
	})
	if err != nil {
		return "", semConta(err)
	}
	return auth.Role(row.Role), nil
}

func (r *ContaRepo) PapeisDoUsuario(ctx context.Context, usuarioID uuid.UUID) ([]conta.Vinculo, error) {
	var linhas []db.ListarPapeisDoUsuarioRow
	err := r.comoUsuario(ctx, usuarioID, func(q *db.Queries) error {
		var e error
		linhas, e = q.ListarPapeisDoUsuario(ctx, usuarioID)
		return e
	})
	if err != nil {
		return nil, fmt.Errorf("listando papéis: %w", err)
	}

	out := make([]conta.Vinculo, 0, len(linhas))
	for _, l := range linhas {
		out = append(out, conta.Vinculo{
			UsuarioID: usuarioID,
			ContaID:   l.AccountID,
			Papel:     auth.Role(l.Role),
			Nome:      l.Name,
		})
	}
	return out, nil
}

// CriarComAdmin grava a conta e o vínculo do criador numa transação só.
//
// O vínculo precisa do RLS com escopo da conta recém-criada (a policy de
// memberships só admite escrita com account_id = conta corrente), e o SET LOCAL
// vale para a transação inteira — então a mesma transação serve aos dois.
func (r *ContaRepo) CriarComAdmin(ctx context.Context, orgID, criadorID uuid.UUID, n conta.NovaConta, cifrado []byte, hint string) (conta.Conta, error) {
	var out conta.Conta

	err := InTx(ctx, r.pool, func(tx pgx.Tx) error {
		q := db.New(tx)

		c, err := criarConta(ctx, q, orgID, n, cifrado, hint)
		if err != nil {
			return err
		}

		// O escopo de conta só existe depois de a linha existir; por isso o
		// SET LOCAL vem aqui, no meio da transação, e não no começo.
		if _, err := tx.Exec(ctx, "SELECT set_config('app.current_account', $1, true)", c.ID.String()); err != nil {
			return fmt.Errorf("fixando a conta corrente: %w", err)
		}

		err = q.CriarVinculo(ctx, db.CriarVinculoParams{
			UserID:    criadorID,
			AccountID: c.ID,
			Role:      db.UserRole(auth.RoleAdmin),
		})
		if err != nil {
			return fmt.Errorf("vinculando criador à conta: %w", err)
		}

		out = c
		return nil
	})
	if err != nil {
		return conta.Conta{}, err
	}
	return out, nil
}

func criarConta(ctx context.Context, q *db.Queries, orgID uuid.UUID, n conta.NovaConta, cifrado []byte, hint string) (conta.Conta, error) {
	status := db.KommoStatusNotConfigured
	if n.Modo == conta.ModoKommo && len(cifrado) > 0 {
		// O token só chega aqui depois de ter sido aceito pelo Kommo.
		status = db.KommoStatusConnected
	}

	l, err := q.CriarConta(ctx, db.CriarContaParams{
		OrgID:          orgID,
		Name:           n.Nome,
		Mode:           db.AccountMode(n.Modo),
		Subdomain:      ponteiro(n.Subdominio),
		Color:          n.Cor,
		Initials:       ponteiro(n.Iniciais),
		KommoTokenEnc:  cifrado,
		KommoTokenHint: ponteiro(hint),
		KommoStatus:    status,
	})
	if err != nil {
		return conta.Conta{}, fmt.Errorf("gravando conta: %w", err)
	}

	return conta.Conta{
		ID:          l.ID,
		OrgID:       l.OrgID,
		Nome:        l.Name,
		Modo:        conta.Modo(l.Mode),
		Subdominio:  texto(l.Subdomain),
		Cor:         l.Color,
		Iniciais:    texto(l.Initials),
		StatusKommo: string(l.KommoStatus),
		StatusZap:   string(l.WhatsappStatus),
		TokenHint:   texto(l.KommoTokenHint),
		CriadaEm:    l.CreatedAt,
	}, nil
}

// Vincular grava a participação de um usuário numa conta.
//
// Roda com escopo de CONTA, não de usuário. A policy de memberships lê com
// `account_id = conta_corrente OR user_id = usuario_corrente`, mas escreve só
// com `account_id = conta_corrente` — e está certa: se bastasse o id do próprio
// usuário, qualquer um se concederia acesso a uma conta arbitrária.
func (r *ContaRepo) Vincular(ctx context.Context, usuarioID, contaID uuid.UUID, papel auth.Role) error {
	err := InTenantTx(ctx, r.pool, contaID, func(tx pgx.Tx) error {
		return db.New(tx).CriarVinculo(ctx, db.CriarVinculoParams{
			UserID:    usuarioID,
			AccountID: contaID,
			Role:      db.UserRole(papel),
		})
	})
	if err != nil {
		return fmt.Errorf("vinculando usuário à conta: %w", err)
	}
	return nil
}

func (r *ContaRepo) Apagar(ctx context.Context, id uuid.UUID) error {
	linhas, err := r.q.ApagarConta(ctx, id)
	if err != nil {
		return fmt.Errorf("apagando conta: %w", err)
	}
	if linhas == 0 {
		return conta.ErrNaoEncontrada
	}
	return nil
}
