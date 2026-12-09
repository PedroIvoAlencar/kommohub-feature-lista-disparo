// Command migrate aplica as migrations do banco.
//
// Uso: migrate [up|down|status|version|redo|reset]
//
// No ambiente local o docker-compose roda `migrate up` antes de subir a API.
// Em produção ele é uma task avulsa do ECS, disparada pelo deploy antes de
// trocar as tasks do serviço.
package main

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"os"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"github.com/agenciabs7/kommohub/internal/platform/config"
	"github.com/agenciabs7/kommohub/internal/platform/telemetry"
)

const dirPadrao = "migrations"

func main() {
	if err := run(); err != nil {
		slog.Error("migração falhou", slog.Any("err", err))
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}

	log := telemetry.NewLogger(cfg.LogLevel, cfg.Env, "migrate")

	comando := "up"
	if len(os.Args) > 1 {
		comando = os.Args[1]
	}
	args := os.Args[2:]

	dir := dirPadrao
	if d := os.Getenv("MIGRATIONS_DIR"); d != "" {
		dir = d
	}

	// Migration roda como o dono das tabelas, não como o role da aplicação —
	// kommohub_app não tem permissão para criar nem alterar nada, de propósito.
	db, err := sql.Open("pgx", cfg.MigrationsDSN())
	if err != nil {
		return fmt.Errorf("abrindo conexão: %w", err)
	}
	defer func() { _ = db.Close() }()

	// O compose sobe tudo junto; o Postgres pode ainda estar aceitando conexões.
	ctx := context.Background()
	if err := esperarBanco(ctx, db, 30*time.Second); err != nil {
		return err
	}

	goose.SetBaseFS(nil)
	goose.SetLogger(gooseSlog{log})
	if err := goose.SetDialect("postgres"); err != nil {
		return fmt.Errorf("configurando dialeto: %w", err)
	}

	// Um lock advisory impede que duas tasks do ECS apliquem a mesma migration
	// ao mesmo tempo durante um deploy.
	if _, err := db.ExecContext(ctx, "SELECT pg_advisory_lock(4919372)"); err != nil {
		return fmt.Errorf("obtendo lock de migração: %w", err)
	}
	defer func() { _, _ = db.ExecContext(ctx, "SELECT pg_advisory_unlock(4919372)") }()

	if err := goose.RunContext(ctx, comando, db, dir, args...); err != nil {
		return fmt.Errorf("executando %q: %w", comando, err)
	}
	return nil
}

func esperarBanco(ctx context.Context, db *sql.DB, prazo time.Duration) error {
	fim := time.Now().Add(prazo)
	for {
		if err := db.PingContext(ctx); err == nil {
			return nil
		}
		if time.Now().After(fim) {
			return fmt.Errorf("banco não respondeu em %s", prazo)
		}
		time.Sleep(time.Second)
	}
}

type gooseSlog struct{ l *slog.Logger }

func (g gooseSlog) Printf(format string, v ...any) { g.l.Info(fmt.Sprintf(format, v...)) }
func (g gooseSlog) Fatalf(format string, v ...any) {
	g.l.Error(fmt.Sprintf(format, v...))
	os.Exit(1)
}
