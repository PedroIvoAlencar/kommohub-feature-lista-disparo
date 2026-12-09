package postgres

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
	"github.com/agenciabs7/kommohub/internal/domain/acesso"
	"github.com/agenciabs7/kommohub/internal/domain/conta"
	"github.com/agenciabs7/kommohub/internal/platform/auth"
)

// Os repositórios V1 falam com o banco que está em produção hoje.
//
// A tradução de vocabulário mora aqui e não vaza para o domínio: `cor` vira
// Cor, `ini` vira Iniciais, `account_members` vira vínculo. O que produção não
// tem — orgs, RLS, contabilidade de login — é tratado explicitamente, nunca
// fingido. Ver docs/decisoes.md, decisão 8.

// quando converte o timestamp do driver.
//
// O dump do pg_dump escreve "timestamp with time zone", que o sqlc não casa com
// o override de `timestamptz` — então as colunas chegam como pgtype mesmo sendo
// NOT NULL. Converter aqui é mais previsível que ajustar a config e torcer.
// uuidDeP traduz a coluna anulável para o uuid do domínio. Usuário anterior à
// tabela orgs tem org_id nulo e continua com uuid.Nil — é o que distingue quem
// já estava aqui de quem entrou pelo cadastro self-service.
func uuidDeP(u pgtype.UUID) uuid.UUID {
	if !u.Valid {
		return uuid.Nil
	}
	return uuid.UUID(u.Bytes)
}

func quando(t pgtype.Timestamptz) time.Time {
	if !t.Valid {
		return time.Time{}
	}
	return t.Time
}

// ---------------------------------------------------------------- usuários

type AcessoRepoV1 struct {
	q    *dbv1.Queries
	pool *pgxpool.Pool
}

func NovoAcessoRepoV1(pool *pgxpool.Pool) *AcessoRepoV1 {
	return &AcessoRepoV1{q: dbv1.New(pool), pool: pool}
}

var _ acesso.Usuarios = (*AcessoRepoV1)(nil)

func semLinhaAcesso(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return acesso.ErrNaoEncontrado
	}
	return err
}

func paraUsuarioV1(u dbv1.User) acesso.Usuario {
	return acesso.Usuario{
		ID:        u.ID,
		Email:     u.Email,
		Nome:      u.Name,
		SenhaHash: u.PasswordHash,
		// Antes daqui sair uuid.Nil fixo: o sistema inteiro já lia OrgID — JWT,
		// domínio de acesso, domínio de contas — e ninguém preenchia. Usuário
		// anterior à tabela orgs continua com Nil, e é o que o distingue de quem
		// entrou pelo cadastro self-service.
		OrgID:      uuidDeP(u.OrgID),
		SuperAdmin: u.IsSuperAdmin,
		CriadoEm:   quando(u.CreatedAt),
	}
}

func (r *AcessoRepoV1) BuscarUsuarioPorEmail(ctx context.Context, email string) (acesso.Usuario, error) {
	u, err := r.q.BuscarUsuarioPorEmailV1(ctx, email)
	if err != nil {
		return acesso.Usuario{}, semLinhaAcesso(err)
	}
	return paraUsuarioV1(u), nil
}

func (r *AcessoRepoV1) BuscarUsuarioPorID(ctx context.Context, id uuid.UUID) (acesso.Usuario, error) {
	u, err := r.q.BuscarUsuarioPorIDV1(ctx, id)
	if err != nil {
		return acesso.Usuario{}, semLinhaAcesso(err)
	}
	return paraUsuarioV1(u), nil
}

func (r *AcessoRepoV1) AtualizarSenha(ctx context.Context, id uuid.UUID, hash string) error {
	err := r.q.AtualizarSenhaV1(ctx, dbv1.AtualizarSenhaV1Params{ID: id, PasswordHash: hash})
	if err != nil {
		return fmt.Errorf("gravando senha: %w", err)
	}
	return nil
}

// RegistrarLoginOk e RegistrarLoginFalho são no-op: a tabela users de produção
// não tem last_login_at, failed_logins nem locked_until.
//
// A consequência precisa ficar dita: NÃO HÁ BLOQUEIO por tentativas nesta
// instalação. Força bruta contra o login só encontra o custo do argon2id.
// Resolver exige duas colunas — está no caminho da fase de melhoria.
func (r *AcessoRepoV1) RegistrarLoginOk(context.Context, uuid.UUID) error { return nil }

func (r *AcessoRepoV1) RegistrarLoginFalho(context.Context, uuid.UUID) (*time.Time, error) {
	return nil, nil
}

// ---------------------------------------------------------------- contas

type ContaRepoV1 struct {
	pool *pgxpool.Pool
	q    *dbv1.Queries
}

func NovoContaRepoV1(pool *pgxpool.Pool) *ContaRepoV1 {
	return &ContaRepoV1{pool: pool, q: dbv1.New(pool)}
}

var _ conta.Repositorio = (*ContaRepoV1)(nil)

func semContaV1(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return conta.ErrNaoEncontrada
	}
	return err
}

func (r *ContaRepoV1) paraConta(ctx context.Context, a dbv1.Account, papel auth.Role) conta.Conta {
	c := conta.Conta{
		ID:          a.ID,
		Nome:        a.Name,
		Subdominio:  a.Subdomain,
		Cor:         a.Cor,
		Iniciais:    a.Ini,
		CriadaEm:    quando(a.CreatedAt),
		Papel:       papel,
		StatusKommo: "not_configured",
		StatusZap:   "disconnected",
	}

	// Modo: produção não tem coluna. Subdomínio vazio é conta só de WhatsApp.
	c.Modo = conta.ModoKommo
	if a.Subdomain == "" {
		c.Modo = conta.ModoSolo
	}

	// Produção não guarda status na tabela accounts — o status real vive em
	// credentials (o token do Kommo) e whatsapp_instances (a sessão do canal).
	// Ler daqui é o que impede o painel de mostrar "não conectado" para conta
	// conectada. "connected" significa credencial presente; token recusado só
	// aparece quando alguma operação fala com o CRM (a listagem não decifra
	// nem chama o Kommo — seria uma chamada externa por conta, por render).
	if c.Modo == conta.ModoKommo {
		if tem, err := r.q.ExisteCredencialV1(ctx, dbv1.ExisteCredencialV1Params{
			AccountID: a.ID, Kind: "kommo_token",
		}); err == nil && tem {
			c.StatusKommo = "connected"
		}
	}
	if inst, err := r.q.BuscarInstanciaWhatsappV1(ctx, a.ID); err == nil && inst.Status != "" {
		c.StatusZap = inst.Status
	}

	// Agregados da tela de contas. Falha aqui não pode derrubar a listagem:
	// um contador ausente é menos grave que a página não abrir.
	if n, err := r.q.ContarConversasHojeV1(ctx, a.ID); err == nil {
		c.ConversasHoje = int(n)
	}
	if ativo, err := r.q.BuscarAgenteAtivoV1(ctx, a.ID); err == nil {
		c.AgenteAtivo = ativo
	}
	return c
}

func (r *ContaRepoV1) ListarDoUsuario(ctx context.Context, usuarioID uuid.UUID) ([]conta.Conta, error) {
	linhas, err := r.q.ListarContasDoUsuarioV1(ctx, usuarioID)
	if err != nil {
		return nil, fmt.Errorf("listando contas: %w", err)
	}

	out := make([]conta.Conta, 0, len(linhas))
	for _, l := range linhas {
		out = append(out, r.paraConta(ctx, dbv1.Account{
			ID: l.ID, Name: l.Name, Subdomain: l.Subdomain, Cor: l.Cor, Ini: l.Ini,
			CreatedAt: l.CreatedAt, UpdatedAt: l.UpdatedAt,
			RetentionDays: l.RetentionDays, AuditGuidelines: l.AuditGuidelines,
		}, auth.Role(l.Role)))
	}
	return out, nil
}

func (r *ContaRepoV1) Buscar(ctx context.Context, id uuid.UUID) (conta.Conta, error) {
	a, err := r.q.BuscarContaV1(ctx, id)
	if err != nil {
		return conta.Conta{}, semContaV1(err)
	}
	return r.paraConta(ctx, a, ""), nil
}

func (r *ContaRepoV1) PapelDoUsuario(ctx context.Context, usuarioID, contaID uuid.UUID) (auth.Role, error) {
	papel, err := r.q.BuscarPapelNaContaV1(ctx, dbv1.BuscarPapelNaContaV1Params{
		UserID:    usuarioID,
		AccountID: contaID,
	})
	if err != nil {
		return "", semContaV1(err)
	}
	return auth.Role(papel), nil
}

func (r *ContaRepoV1) PapeisDoUsuario(ctx context.Context, usuarioID uuid.UUID) ([]conta.Vinculo, error) {
	linhas, err := r.q.ListarPapeisDoUsuarioV1(ctx, usuarioID)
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

// CriarComAdmin grava conta e vínculo na mesma transação.
//
// O orgID chega e é ignorado: produção não tem a tabela orgs. O token cifrado
// também — as credenciais moram na tabela `credentials`, com secret_ref, e
// gravá-las é trabalho da fase que implementa Configurações.
func (r *ContaRepoV1) CriarComAdmin(ctx context.Context, _, criadorID uuid.UUID, n conta.NovaConta, _ []byte, _ string) (conta.Conta, error) {
	var out conta.Conta

	err := InTx(ctx, r.pool, func(tx pgx.Tx) error {
		q := dbv1.New(tx)

		a, err := q.CriarContaV1(ctx, dbv1.CriarContaV1Params{
			Name:      n.Nome,
			Subdomain: n.Subdominio,
			Cor:       n.Cor,
			Ini:       n.Iniciais,
		})
		if err != nil {
			return fmt.Errorf("gravando conta: %w", err)
		}

		err = q.CriarVinculoV1(ctx, dbv1.CriarVinculoV1Params{
			UserID:    criadorID,
			AccountID: a.ID,
			Role:      string(auth.RoleAdmin),
		})
		if err != nil {
			return fmt.Errorf("vinculando criador à conta: %w", err)
		}

		// A conta nasce com a linha do agente. Na v1 ela vinha pronta de fora, e
		// numa instalação nova a conta nascia sem — a tela do agente respondia 500
		// e nem salvar resolvia, porque toda escrita do agente é UPDATE.
		if _, err := q.GarantirAgenteV1(ctx, a.ID); err != nil {
			return fmt.Errorf("criando a configuração do agente: %w", err)
		}

		out = conta.Conta{
			ID: a.ID, Nome: a.Name, Subdominio: a.Subdomain,
			Cor: a.Cor, Iniciais: a.Ini, CriadaEm: quando(a.CreatedAt),
			StatusKommo: "not_configured", StatusZap: "disconnected",
			Modo: n.Modo,
		}
		return nil
	})
	if err != nil {
		return conta.Conta{}, err
	}
	return out, nil
}

func (r *ContaRepoV1) Vincular(ctx context.Context, usuarioID, contaID uuid.UUID, papel auth.Role) error {
	err := r.q.CriarVinculoV1(ctx, dbv1.CriarVinculoV1Params{
		UserID:    usuarioID,
		AccountID: contaID,
		Role:      string(papel),
	})
	if err != nil {
		return fmt.Errorf("vinculando usuário à conta: %w", err)
	}
	return nil
}

func (r *ContaRepoV1) Apagar(ctx context.Context, id uuid.UUID) error {
	linhas, err := r.q.ApagarContaV1(ctx, id)
	if err != nil {
		return fmt.Errorf("apagando conta: %w", err)
	}
	if linhas == 0 {
		return conta.ErrNaoEncontrada
	}
	return nil
}

// ---------------------------------------------------------------- cadastro

var _ acesso.Cadastros = (*AcessoRepoV1)(nil)

func (r *AcessoRepoV1) EmailEmUso(ctx context.Context, email string) (bool, error) {
	existe, err := r.q.ExisteEmailV1(ctx, email)
	if err != nil {
		return false, fmt.Errorf("conferindo e-mail: %w", err)
	}
	return existe, nil
}

// CriarOrganizacao grava organização, usuário, primeira conta e vínculo numa
// transação só.
//
// A ordem importa e a atomicidade mais ainda: uma organização sem usuário é
// lixo inacessível, e um usuário sem conta entra no painel e encontra o vazio.
// Qualquer erro no meio desfaz tudo e o cadastro pode ser refeito com o mesmo
// e-mail.
func (r *AcessoRepoV1) CriarOrganizacao(ctx context.Context, n acesso.NovaOrganizacao) (acesso.Usuario, error) {
	var out acesso.Usuario

	err := InTx(ctx, r.pool, func(tx pgx.Tx) error {
		q := dbv1.New(tx)

		org, err := q.CriarOrgV1(ctx, dbv1.CriarOrgV1Params{
			Name:        n.Empresa,
			Plan:        "trial",
			TrialEndsAt: pgtype.Timestamptz{Time: n.TrialAte, Valid: true},
		})
		if err != nil {
			return fmt.Errorf("gravando organização: %w", err)
		}
		orgID := pgtype.UUID{Bytes: org.ID, Valid: true}

		u, err := q.CriarUsuarioDaOrgV1(ctx, dbv1.CriarUsuarioDaOrgV1Params{
			Email:        n.Email,
			Name:         n.Nome,
			PasswordHash: n.SenhaHash,
			OrgID:        orgID,
		})
		if err != nil {
			// Corrida entre a conferência de e-mail e esta gravação: quem perde
			// bate na unicidade da tabela. Traduzir aqui é o que faz a rota
			// responder 409 em vez de 500.
			if ehViolacaoDeUnicidade(err) {
				return acesso.ErrEmailEmUso
			}
			return fmt.Errorf("gravando usuário: %w", err)
		}

		// A primeira conta nasce junto e com o nome da empresa. Sem ela o painel
		// abre num estado que não existe em nenhuma outra parte do produto: um
		// usuário sem nenhuma conta, com o seletor vazio.
		//
		// Subdomínio vazio de propósito: a unicidade de accounts.subdomain é
		// parcial (WHERE subdomain <> ''), então vazio não colide com nada.
		conta, err := q.CriarContaDaOrgV1(ctx, dbv1.CriarContaDaOrgV1Params{
			Name:      n.Empresa,
			Subdomain: "",
			Cor:       "#4F46E5",
			Ini:       iniciaisDe(n.Empresa),
			OrgID:     orgID,
		})
		if err != nil {
			return fmt.Errorf("gravando a primeira conta: %w", err)
		}

		if err := q.CriarVinculoV1(ctx, dbv1.CriarVinculoV1Params{
			UserID:    u.ID,
			AccountID: conta.ID,
			Role:      string(auth.RoleAdmin),
		}); err != nil {
			return fmt.Errorf("vinculando o usuário à conta: %w", err)
		}

		// A conta precisa da linha do agente para as telas de IA abrirem — sem
		// ela a tela do agente responde 500 e nem salvar resolve, porque toda
		// escrita do agente é UPDATE.
		if _, err := q.GarantirAgenteV1(ctx, conta.ID); err != nil {
			return fmt.Errorf("criando a configuração do agente: %w", err)
		}

		out = paraUsuarioV1(u)
		return nil
	})
	if err != nil {
		return acesso.Usuario{}, err
	}
	return out, nil
}

// iniciaisDe monta o rótulo curto que o seletor de contas mostra.
func iniciaisDe(nome string) string {
	campos := strings.Fields(nome)
	switch len(campos) {
	case 0:
		return "??"
	case 1:
		r := []rune(strings.ToUpper(campos[0]))
		if len(r) == 1 {
			return string(r)
		}
		return string(r[:2])
	default:
		return strings.ToUpper(string([]rune(campos[0])[:1]) + string([]rune(campos[1])[:1]))
	}
}

func ehViolacaoDeUnicidade(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}
