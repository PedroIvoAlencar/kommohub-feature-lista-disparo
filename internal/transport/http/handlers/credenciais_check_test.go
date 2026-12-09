package handlers

import (
	"context"
	"strings"
	"testing"

	"github.com/agenciabs7/kommohub/internal/domain/credencial"
)

// Todo tipo de credencial que o código grava precisa caber no CHECK de
// credentials.kind. O banco de teste é montado a partir do schema de produção
// (schema/producao), então este teste falha quando alguém cria um Tipo e
// esquece o DDL — antes que a conta de um cliente descubra isso com um 500 ao
// salvar a chave.
func TestTodoTipoDeCredencialCabeNoCheck(t *testing.T) {
	db := bancoDeTeste(t)
	var definicao string
	if err := db.QueryRow(context.Background(),
		`SELECT pg_get_constraintdef(oid) FROM pg_constraint WHERE conname = 'credentials_kind_check'`,
	).Scan(&definicao); err != nil {
		t.Fatalf("lendo o CHECK de credentials.kind: %v", err)
	}
	for _, tipo := range credencial.Tipos() {
		if !strings.Contains(definicao, "'"+string(tipo)+"'") {
			t.Errorf("o tipo %q não está no CHECK de credentials.kind — falta o DDL que o alarga.\n  CHECK atual: %s", tipo, definicao)
		}
	}
}
