package handlers

import (
	"context"
	"net/http"
	"testing"

	"github.com/google/uuid"
)

// TestAdminNaoTomaLoginAlheio_Aceitacao: o login é global. Até 26/10 o admin
// de qualquer conta — e qualquer pessoa vira admin pelo cadastro aberto —
// vinculava o e-mail de um usuário de outra organização à própria conta e
// trocava a senha "do membro", que é a senha de todas as contas dele.
func TestAdminNaoTomaLoginAlheio_Aceitacao(t *testing.T) {
	s := novaSuite(t, comHTTP())
	ctx := context.Background()
	conta := s.ContaID.String()
	membros := "/accounts/" + conta + "/members"

	// A vítima administra a conta de outra organização.
	outra := uuid.New()
	mustExec(t, s.DB, `INSERT INTO accounts (id, name, subdomain) VALUES ($1,'Conta da Vítima','')`, outra)
	t.Cleanup(func() { _, _ = s.DB.Exec(ctx, `DELETE FROM accounts WHERE id=$1`, outra) })
	vitima := uuid.New()
	emailVitima := "vitima-" + vitima.String()[:8] + "@outra.teste"
	mustExec(t, s.DB, `INSERT INTO users (id, email, name, password_hash) VALUES ($1,$2,'Vítima','hash-original')`, vitima, emailVitima)
	t.Cleanup(func() { _, _ = s.DB.Exec(ctx, `DELETE FROM users WHERE id=$1`, vitima) })
	mustExec(t, s.DB, `INSERT INTO account_members (account_id, user_id, role) VALUES ($1,$2,'admin')`, outra, vitima)

	senhaDaVitima := func() string {
		var h string
		if err := s.DB.QueryRow(ctx, `SELECT password_hash FROM users WHERE id=$1`, vitima).Scan(&h); err != nil {
			t.Fatal(err)
		}
		return h
	}
	membroAqui := func(u uuid.UUID) bool {
		var ok bool
		if err := s.DB.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM account_members WHERE account_id=$1 AND user_id=$2)`, s.ContaID, u).Scan(&ok); err != nil {
			t.Fatal(err)
		}
		return ok
	}

	executar := func(t *testing.T, sql string, args ...any) {
		t.Helper()
		if _, err := s.DB.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}

	t.Run("vincular o e-mail de outra organização é recusado", func(t *testing.T) {
		st, corpo := chamarCom(t, s, s.Token, http.MethodPost, membros, map[string]any{"email": emailVitima, "role": "viewer"})
		if st != http.StatusForbidden {
			t.Fatalf("vincular login alheio: %d — %s", st, corpo)
		}
		if membroAqui(vitima) {
			t.Fatal("a recusa deixou o vínculo gravado")
		}
	})

	t.Run("trocar a senha de quem também acessa outra organização é recusado", func(t *testing.T) {
		// Vínculo legítimo pré-existente (feito pela plataforma): ainda assim o
		// admin daqui não administra o resto do login dela.
		executar(t, `INSERT INTO account_members (account_id, user_id, role) VALUES ($1,$2,'viewer')`, s.ContaID, vitima)
		t.Cleanup(func() {
			_, _ = s.DB.Exec(ctx, `DELETE FROM account_members WHERE account_id=$1 AND user_id=$2`, s.ContaID, vitima)
		})
		st, corpo := chamarCom(t, s, s.Token, http.MethodPut, membros+"/"+vitima.String()+"/password", map[string]any{"password": "senha-do-atacante"})
		if st != http.StatusForbidden {
			t.Fatalf("trocar senha de login alheio: %d — %s", st, corpo)
		}
		if senhaDaVitima() != "hash-original" {
			t.Fatal("a recusa trocou a senha mesmo assim")
		}
	})

	t.Run("login novo e login inteiro sob sua administração seguem funcionando", func(t *testing.T) {
		email := "novo-" + uuid.NewString()[:8] + "@suite.teste"
		st, corpo := chamarCom(t, s, s.Token, http.MethodPost, membros, map[string]any{"email": email, "role": "operator", "password": "senha-inicial"})
		if st != http.StatusCreated {
			t.Fatalf("criar acesso novo: %d — %s", st, corpo)
		}
		novo := lerJSON[struct {
			UserID string `json:"user_id"`
		}](t, corpo)
		t.Cleanup(func() { _, _ = s.DB.Exec(ctx, `DELETE FROM users WHERE id=$1`, novo.UserID) })
		if st, corpo := chamarCom(t, s, s.Token, http.MethodPut, membros+"/"+novo.UserID+"/password", map[string]any{"password": "outra-senha"}); st != http.StatusNoContent {
			t.Fatalf("redefinir a senha de quem só está aqui: %d — %s", st, corpo)
		}

		// O admin que também administra a segunda conta leva o funcionário dela
		// para cá — o caso da agência com vários clientes.
		segunda := uuid.New()
		executar(t, `INSERT INTO accounts (id, name, subdomain) VALUES ($1,'Segundo Cliente','')`, segunda)
		t.Cleanup(func() { _, _ = s.DB.Exec(ctx, `DELETE FROM accounts WHERE id=$1`, segunda) })
		executar(t, `INSERT INTO account_members (account_id, user_id, role) VALUES ($1,$2,'admin')`, segunda, s.UsuarioID)
		funcionario := uuid.New()
		emailFuncionario := "func-" + funcionario.String()[:8] + "@suite.teste"
		executar(t, `INSERT INTO users (id, email, name, password_hash) VALUES ($1,$2,'Funcionário','x')`, funcionario, emailFuncionario)
		t.Cleanup(func() { _, _ = s.DB.Exec(ctx, `DELETE FROM users WHERE id=$1`, funcionario) })
		executar(t, `INSERT INTO account_members (account_id, user_id, role) VALUES ($1,$2,'operator')`, segunda, funcionario)
		if st, corpo := chamarCom(t, s, s.Token, http.MethodPost, membros, map[string]any{"email": emailFuncionario, "role": "viewer"}); st != http.StatusCreated {
			t.Fatalf("vincular login inteiro sob sua administração: %d — %s", st, corpo)
		}
	})
}
