// Package postgres abre e configura a conexão com o banco.
package postgres

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Connect abre o pool e confere que o banco responde.
func Connect(ctx context.Context, url string) (*pgxpool.Pool, error) {
	return conectar(ctx, url, false)
}

// ConectarSomenteLeitura abre um pool em que TODA transação nasce somente
// leitura — o banco recusa INSERT, UPDATE e DELETE com erro, não com silêncio.
//
// É para o que roda em produção mas não pode escrever nada: a banca de modelos
// reencena conversas reais, e uma ferramenta que escapasse da simulação
// gravaria no banco do cliente. A trava fica no Postgres, abaixo de qualquer
// código nosso.
func ConectarSomenteLeitura(ctx context.Context, url string) (*pgxpool.Pool, error) {
	return conectar(ctx, url, true)
}

func conectar(ctx context.Context, url string, soLeitura bool) (*pgxpool.Pool, error) {
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, fmt.Errorf("lendo DATABASE_URL: %w", err)
	}
	if soLeitura {
		cfg.ConnConfig.RuntimeParams["default_transaction_read_only"] = "on"
	}

	// 20 é o pool de cada binário do núcleo. Um serviço de integração divide
	// o mesmo Postgres (max_connections=100) e pede menos no próprio endereço
	// (pool_max_conns=5) — então o que vier no DSN vale.
	if !strings.Contains(url, "pool_max_conns=") {
		cfg.MaxConns = 20
	}
	cfg.MinConns = min(2, cfg.MaxConns)
	cfg.MaxConnLifetime = time.Hour
	cfg.MaxConnIdleTime = 15 * time.Minute
	cfg.HealthCheckPeriod = 30 * time.Second

	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("abrindo pool: %w", err)
	}

	pingCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := pool.Ping(pingCtx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("banco não respondeu: %w", err)
	}

	return pool, nil
}

// InTenantTx roda fn dentro de uma transação com o Row-Level Security amarrado
// à conta informada.
//
// Este é o ponto que torna o isolamento multi-tenant estrutural em vez de
// disciplinar: a policy no Postgres compara account_id com app.current_account,
// então uma query que esqueça o WHERE não vaza dados de outro cliente — ela
// simplesmente não enxerga as linhas.
//
// O SET é LOCAL de propósito: vale só até o fim da transação, e a conexão volta
// limpa para o pool.
func InTenantTx(ctx context.Context, pool *pgxpool.Pool, accountID uuid.UUID, fn func(pgx.Tx) error) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("abrindo transação: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := tx.Exec(ctx, "SELECT set_config('app.current_account', $1, true)", accountID.String()); err != nil {
		return fmt.Errorf("fixando a conta corrente na sessão: %w", err)
	}

	if err := fn(tx); err != nil {
		return err
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("confirmando transação: %w", err)
	}
	return nil
}

// InTx roda fn numa transação sem escopo de conta.
// Use apenas onde a operação é legitimamente cross-tenant: login, listagem das
// contas de um usuário, jobs de plataforma.
func InTx(ctx context.Context, pool *pgxpool.Pool, fn func(pgx.Tx) error) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("abrindo transação: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if err := fn(tx); err != nil {
		return err
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("confirmando transação: %w", err)
	}
	return nil
}

// InUserTx roda fn numa transação com o RLS amarrado ao usuário autenticado,
// sem escopo de conta.
//
// Existe para as perguntas que são legitimamente cross-tenant mas ainda assim
// privadas: "quais contas este usuário enxerga", "qual o papel dele em cada
// uma". Elas acontecem ANTES de haver conta corrente — é justamente a resposta
// delas que define qual conta será a corrente.
//
// A policy de memberships prevê os dois caminhos:
//
//	account_id = app_current_account() OR user_id = app_current_user()
//
// Sem o SET LOCAL daqui, o segundo ramo nunca vale e a listagem volta vazia —
// silenciosamente, porque zero linhas é uma resposta válida.
func InUserTx(ctx context.Context, pool *pgxpool.Pool, usuarioID uuid.UUID, fn func(pgx.Tx) error) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("abrindo transação: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := tx.Exec(ctx, "SELECT set_config('app.current_user_id', $1, true)", usuarioID.String()); err != nil {
		return fmt.Errorf("fixando o usuário corrente na sessão: %w", err)
	}

	if err := fn(tx); err != nil {
		return err
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("confirmando transação: %w", err)
	}
	return nil
}
