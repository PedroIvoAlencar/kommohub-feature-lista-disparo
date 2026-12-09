// Command primeiroacesso cria o super admin inicial do painel.
//
// Existe por um problema de ovo e galinha: a criação de logins exige um super
// admin (ver internal/transport/http/handlers/membros.go) e não há rota pública
// de registro — de propósito. Numa instalação nova, então, não há por onde
// entrar. Este comando resolve isso UMA vez, direto no banco.
//
// A senha vem por variável de ambiente (SENHA), que o ECS resolve a partir de um
// segredo do SSM: assim ela não aparece em linha de comando, em task definition
// nem no CloudTrail.
//
// É idempotente: rodar de novo com o mesmo e-mail troca a senha em vez de
// falhar, o que também o torna a saída para "perdi o acesso".
package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/agenciabs7/kommohub/internal/platform/auth"
)

func main() {
	if err := run(); err != nil {
		slog.Error("primeiro acesso falhou", slog.Any("err", err))
		os.Exit(1)
	}
}

func run() error {
	url := os.Getenv("DATABASE_URL")
	email := strings.TrimSpace(strings.ToLower(os.Getenv("EMAIL")))
	nome := strings.TrimSpace(os.Getenv("NOME"))
	senha := os.Getenv("SENHA")
	remover := strings.TrimSpace(strings.ToLower(os.Getenv("REMOVER")))

	if url == "" {
		return fmt.Errorf("DATABASE_URL é obrigatória")
	}
	// REMOVER sozinho: só tira o acesso, sem criar nada. Serve para revogar um
	// login de bootstrap depois que o definitivo já está de pé.
	if remover != "" && email == "" {
		return removerAcesso(url, remover)
	}
	switch {
	case email == "":
		return fmt.Errorf("EMAIL é obrigatório")
	case len(senha) < 8:
		return fmt.Errorf("SENHA precisa ter ao menos 8 caracteres")
	}
	if nome == "" {
		nome = email
	}

	hash, err := auth.HashPassword(senha)
	if err != nil {
		return fmt.Errorf("gerando o hash da senha: %w", err)
	}

	ctx, cancelar := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancelar()

	db, err := pgxpool.New(ctx, url)
	if err != nil {
		return fmt.Errorf("conectando no banco: %w", err)
	}
	defer db.Close()

	// ON CONFLICT pelo e-mail: repetir troca a senha e garante o super admin.
	var id string
	err = db.QueryRow(ctx, `
		INSERT INTO users (email, name, password_hash, is_super_admin)
		VALUES ($1, $2, $3, true)
		ON CONFLICT (email) DO UPDATE
		   SET password_hash = EXCLUDED.password_hash,
		       is_super_admin = true,
		       updated_at = now()
		RETURNING id`, email, nome, hash).Scan(&id)
	if err != nil {
		return fmt.Errorf("gravando o usuário: %w", err)
	}

	// A senha NUNCA vai para o log — só a confirmação de que o acesso existe.
	slog.Info("super admin pronto", slog.String("email", email), slog.String("id", id))
	fmt.Println("ACESSO_CRIADO")
	return nil
}

// removerAcesso apaga o login e os vínculos dele com as contas.
//
// É destrutivo de propósito e por isso RECUSA apagar o último super admin: sem
// nenhum, ninguém entra no painel e a única saída volta a ser este comando.
func removerAcesso(url, email string) error {
	ctx, cancelar := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancelar()

	db, err := pgxpool.New(ctx, url)
	if err != nil {
		return fmt.Errorf("conectando no banco: %w", err)
	}
	defer db.Close()

	var id string
	var superAdmin bool
	if err := db.QueryRow(ctx,
		`SELECT id, is_super_admin FROM users WHERE lower(email) = lower($1)`, email).
		Scan(&id, &superAdmin); err != nil {
		return fmt.Errorf("usuário %s não encontrado: %w", email, err)
	}

	if superAdmin {
		var outros int
		if err := db.QueryRow(ctx,
			`SELECT count(*) FROM users WHERE is_super_admin AND id <> $1`, id).Scan(&outros); err != nil {
			return fmt.Errorf("contando super admins: %w", err)
		}
		if outros == 0 {
			return fmt.Errorf("%s é o ÚLTIMO super admin — crie outro antes de remover este", email)
		}
	}

	// Os vínculos primeiro: account_members referencia users.
	if _, err := db.Exec(ctx, `DELETE FROM account_members WHERE user_id = $1`, id); err != nil {
		return fmt.Errorf("removendo os vínculos de conta: %w", err)
	}
	if _, err := db.Exec(ctx, `DELETE FROM users WHERE id = $1`, id); err != nil {
		return fmt.Errorf("removendo o usuário: %w", err)
	}

	slog.Info("acesso removido", slog.String("email", email), slog.String("id", id))
	fmt.Println("ACESSO_REMOVIDO")
	return nil
}
