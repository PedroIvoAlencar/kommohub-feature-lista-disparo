package postgres

import (
	"context"
	"os"
	"strings"
	"testing"
)

// O pool da banca não escreve — e quem garante é o Postgres, não o código.
func TestPoolSomenteLeituraRecusaEscrita(t *testing.T) {
	url := os.Getenv("VARREDURA_TEST_DB")
	if url == "" {
		if testing.Short() {
			t.Skip("teste de banco: rode sem -short, ou defina VARREDURA_TEST_DB")
		}
		t.Fatal("teste de banco sem VARREDURA_TEST_DB definida")
	}
	ctx := context.Background()
	pool, err := ConectarSomenteLeitura(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()

	var n int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM accounts`).Scan(&n); err != nil {
		t.Fatalf("a leitura falhou no pool somente leitura: %v", err)
	}
	_, err = pool.Exec(ctx, `INSERT INTO accounts (name, subdomain) VALUES ('nao-pode-existir','')`)
	if err == nil {
		// A trava falhou: limpa com um pool normal para não sujar o próximo teste.
		if escrita, e := Connect(ctx, url); e == nil {
			_, _ = escrita.Exec(ctx, `DELETE FROM accounts WHERE name='nao-pode-existir'`)
			escrita.Close()
		}
	}
	if err == nil || !strings.Contains(err.Error(), "read-only") {
		t.Fatalf("o pool somente leitura aceitou escrita: err=%v", err)
	}
	// "BEGIN READ WRITE" explícito ainda escreveria — é decisão consciente. O
	// que a trava impede é a escrita acidental, que é a que uma ferramenta
	// escapada da simulação faria.
}
