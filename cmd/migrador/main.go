// Command migrador aplica as migrations do schema de PRODUÇÃO e diz o estado
// de cada banco. Roda como tarefa que sobe, faz e sai — no deploy, ANTES da
// troca das tasks da API (deploy/economico/migrar.sh), ou à mão.
//
//	migrador status    o que já rodou e o que falta neste banco (não muda nada)
//	migrador aplicar   aplica as pendentes, em ordem; sai com erro na primeira que falhar
//	migrador lista     as migrations embutidas neste binário (não precisa de banco)
//
// Num banco virgem (instalação nova, sem nenhuma tabela), o aplicar carrega
// antes o retrato da v1 (docs/schema-producao-v1.sql, embutido) — as
// migrations são deltas sobre ele. Só com MIGRADOR_CRIAR_BASE=1: numa
// instalação que já existe, banco vazio é volume perdido ou endereço errado,
// e o certo é o deploy parar — não subir um sistema sem nenhum dado.
//
// O banco vem de MIGRATIONS_URL (o dono das tabelas, quando a instalação
// separa os papéis) ou DATABASE_URL. MIGRADOR_ORIGEM vai para aplicada_por —
// o deploy diz de onde veio.
//
// Não carrega a config da API de propósito: o migrador não precisa de JWT,
// chave mestra nem de nenhum outro segredo, e a task dele não deve recebê-los.
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/agenciabs7/kommohub/docs"
	"github.com/agenciabs7/kommohub/internal/migrador"
)

func main() {
	comando := "status"
	if len(os.Args) > 1 {
		comando = os.Args[1]
	}
	if err := rodar(comando); err != nil {
		fmt.Fprintln(os.Stderr, "migrador:", err)
		os.Exit(1)
	}
}

func rodar(comando string) error {
	migracoes, err := migrador.Todas()
	if err != nil {
		return err
	}
	if comando == "lista" {
		for _, m := range migracoes {
			marca := ""
			if m.ForaDeTransacao {
				marca = "  (fora de transação)"
			}
			fmt.Printf("%s  %s%s\n", m.Checksum[:12], m.Arquivo(), marca)
		}
		return nil
	}
	if comando != "status" && comando != "aplicar" {
		return fmt.Errorf("comando %q desconhecido — use status, aplicar ou lista", comando)
	}

	dsn := os.Getenv("MIGRATIONS_URL")
	if dsn == "" {
		dsn = os.Getenv("DATABASE_URL")
	}
	if dsn == "" {
		return errors.New("defina DATABASE_URL (ou MIGRATIONS_URL) com o endereço do banco")
	}

	// Teto da operação inteira: uma migration que espera lock para sempre não
	// pode segurar o deploy para sempre.
	ctx, cancelar := context.WithTimeout(context.Background(), 20*time.Minute)
	defer cancelar()

	banco, err := migrador.Abrir(ctx, dsn)
	if err != nil {
		return err
	}
	defer banco.Close(context.WithoutCancel(ctx))

	temBase, err := banco.TemBase(ctx)
	if err != nil {
		return err
	}

	if comando == "status" {
		if !temBase {
			fmt.Println("banco sem a base da v1 — o aplicar só carrega o retrato com MIGRADOR_CRIAR_BASE=1 (instalação nova)")
		}
		plano, err := banco.Status(ctx, migracoes)
		if err != nil {
			return err
		}
		imprimirStatus(plano)
		if n := len(plano.Alteradas()); n > 0 {
			return fmt.Errorf("%d migration(s) mudaram depois de aplicadas — o deploy vai parar nelas", n)
		}
		return nil
	}

	origem := os.Getenv("MIGRADOR_ORIGEM")
	if origem == "" {
		origem, _ = os.Hostname()
	}
	if !temBase {
		if os.Getenv("MIGRADOR_CRIAR_BASE") != "1" {
			return errors.New("o banco está vazio (sem a tabela accounts). Numa instalação que já existia isso é volume " +
				"perdido ou DATABASE_URL errado: confira antes de seguir. Se é mesmo uma instalação nova, " +
				"defina MIGRADOR_CRIAR_BASE=1 para carregar a base da v1")
		}
		fmt.Println("banco sem a base da v1 (instalação nova): carregando o retrato embutido antes das migrations…")
		if err := banco.AplicarBase(ctx, docs.SchemaProducaoV1); err != nil {
			return err
		}
		fmt.Println("base da v1 carregada")
	}
	antes, err := banco.Status(ctx, migracoes)
	if err != nil {
		return err
	}
	fmt.Printf("%d migration(s) no binário, %d pendente(s) neste banco\n", len(migracoes), len(antes.Pendentes()))
	feitas, err := banco.Aplicar(ctx, migracoes, migrador.Opcoes{Origem: origem, Saida: os.Stdout})
	if err != nil {
		return err
	}
	avisos := 0
	for _, f := range feitas {
		avisos += len(f.Avisos)
	}
	switch {
	case len(feitas) == 0:
		fmt.Println("nada a aplicar: o banco está em dia")
	case avisos > 0:
		fmt.Printf("%d migration(s) aplicada(s), com %d aviso(s) acima para ler\n", len(feitas), avisos)
	default:
		fmt.Printf("%d migration(s) aplicada(s)\n", len(feitas))
	}
	return nil
}

func imprimirStatus(p migrador.Plano) {
	for _, it := range p.Itens {
		switch it.Situacao {
		case migrador.Aplicada:
			fmt.Printf("  aplicada   %s  em %s por %s\n", it.Arquivo(),
				it.Registro.AplicadaEm.Local().Format("02/01/2006 15:04"), vazioComoTraco(it.Registro.AplicadaPor))
		case migrador.Pendente:
			fmt.Printf("  PENDENTE   %s\n", it.Arquivo())
		case migrador.Alterada:
			fmt.Printf("  ALTERADA   %s  — o arquivo mudou depois de aplicado neste banco\n", it.Arquivo())
		}
	}
	for _, r := range p.Desconhecidas {
		fmt.Printf("  a frente   %03d-%s.sql  — aplicada por um migrador mais novo que este\n", r.Versao, r.Nome)
	}
	fmt.Printf("%d pendente(s)\n", len(p.Pendentes()))
}

func vazioComoTraco(s string) string {
	if strings.TrimSpace(s) == "" {
		return "—"
	}
	return s
}
