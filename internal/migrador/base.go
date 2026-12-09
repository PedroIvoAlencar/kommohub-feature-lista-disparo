package migrador

import (
	"context"
	"fmt"
	"strings"
)

// As migrations de sql/ são deltas sobre o schema da v1 — a 001 altera uma
// tabela que "JÁ EXISTE". Numa instalação nova o banco nasce sem nada, e o
// deploy pararia logo na primeira. Este arquivo cuida desse começo: detectar
// o banco virgem e carregar o retrato da v1 antes dos deltas.

// TemBase diz se o banco já carrega o schema da v1. A sentinela é accounts:
// toda instalação real a tem, e o dump de referência a cria. A tabela do
// próprio migrador não serve de sentinela — um aplicar que falhou na primeira
// migration a deixa para trás, sozinha.
func (b *Banco) TemBase(ctx context.Context) (bool, error) {
	var tem bool
	if err := b.conn.QueryRow(ctx, `SELECT to_regclass('public.accounts') IS NOT NULL`).Scan(&tem); err != nil {
		return false, fmt.Errorf("procurando a base da v1: %w", err)
	}
	return tem, nil
}

// AplicarBase roda um dump schema-only do pg_dump. As linhas que começam com
// barra invertida (\restrict, \unrestrict) ficam de fora: são meta-comando do
// psql, não SQL. O Exec único envia tudo numa só mensagem do protocolo
// simples, que o Postgres trata como uma transação implícita — ou a base
// inteira entra, ou nada fica pelo caminho.
func (b *Banco) AplicarBase(ctx context.Context, dump []byte) error {
	var sql strings.Builder
	for _, linha := range strings.Split(string(dump), "\n") {
		if strings.HasPrefix(linha, `\`) {
			continue
		}
		sql.WriteString(linha)
		sql.WriteByte('\n')
	}
	if _, err := b.conn.Exec(ctx, sql.String()); err != nil {
		return fmt.Errorf("carregando a base da v1: %w", err)
	}
	return nil
}
