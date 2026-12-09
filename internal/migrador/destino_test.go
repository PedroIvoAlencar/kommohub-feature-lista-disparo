package migrador

import (
	"context"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/jackc/pgx/v5"
)

var destinoDeTeste = Destino{Schema: "servico_teste", Cadeado: 7364599}

// O schema de um serviço tem registro próprio: a 001 dele e a 001 de produção
// são coisas diferentes, e uma não pode passar por aplicada por causa da outra.
func TestDestinoDeServicoTemRegistroProprio(t *testing.T) {
	ctx := context.Background()
	dsn := bancoTemporario(t)

	servico, err := AbrirPara(ctx, dsn, destinoDeTeste)
	if err != nil {
		t.Fatal(err)
	}
	defer servico.Close(ctx)
	ms, _ := Carregar(fstest.MapFS{"001-base.sql": {Data: []byte("CREATE TABLE servico_teste.conexoes (id int);")}})
	if _, err := servico.Aplicar(ctx, ms, Opcoes{}); err != nil {
		t.Fatalf("aplicar no schema do serviço: %v", err)
	}

	c, _ := pgx.Connect(ctx, dsn)
	defer func() { _ = c.Close(ctx) }()
	var doServico, deProducao bool
	_ = c.QueryRow(ctx, `SELECT to_regclass('servico_teste.migracoes_aplicadas') IS NOT NULL,
		to_regclass('public.migracoes_aplicadas') IS NOT NULL`).Scan(&doServico, &deProducao)
	if !doServico || deProducao {
		t.Fatalf("registro do serviço=%v, de produção=%v; queria só o do serviço", doServico, deProducao)
	}

	// Produção, com a SUA 001, não enxerga a do serviço como aplicada.
	prod := abrir(t, dsn)
	pms, _ := Carregar(fstest.MapFS{"001-cria.sql": {Data: []byte("CREATE TABLE public.um (id int);")}})
	feitas, err := prod.Aplicar(ctx, pms, Opcoes{})
	if err != nil || len(feitas) != 1 {
		t.Fatalf("a 001 de produção devia rodar: feitas=%d err=%v", len(feitas), err)
	}
	if ap, _ := servico.Aplicadas(ctx); len(ap) != 1 || ap[1].Nome != "base" {
		t.Errorf("registro do serviço = %v, queria só a 001-base", ap)
	}
}

// O cadeado de produção preso não segura o migrador de um serviço — e o
// contrário também não: donos de schema diferentes não se excluem.
func TestDestinoDeServicoNaoEsperaOCadeadoDeProducao(t *testing.T) {
	ctx := context.Background()
	dsn := bancoTemporario(t)
	outro, _ := pgx.Connect(ctx, dsn)
	defer func() { _ = outro.Close(ctx) }()
	if _, err := outro.Exec(ctx, `SELECT pg_advisory_lock($1)`, chaveDoCadeado); err != nil {
		t.Fatal(err)
	}
	servico, err := AbrirPara(ctx, dsn, destinoDeTeste)
	if err != nil {
		t.Fatal(err)
	}
	defer servico.Close(ctx)
	ms, _ := Carregar(fstest.MapFS{"001-base.sql": {Data: []byte("CREATE TABLE servico_teste.conexoes (id int);")}})
	if _, err := servico.Aplicar(ctx, ms, Opcoes{EsperaDoCadeado: 1500 * time.Millisecond}); err != nil {
		t.Fatalf("o serviço esperou o cadeado de produção: %v", err)
	}
}

// O serviço passa ao migrador o mesmo endereço do pool dele, com
// pool_max_conns. Numa conexão simples isso iria ao servidor como parâmetro e
// derrubaria a partida do serviço.
func TestDestinoAceitaOEnderecoDoPool(t *testing.T) {
	dsn := bancoTemporario(t)
	sep := "?"
	if strings.Contains(dsn, "?") {
		sep = "&"
	}
	b, err := AbrirPara(context.Background(), dsn+sep+"pool_max_conns=5", destinoDeTeste)
	if err != nil {
		t.Fatalf("o endereço com pool_max_conns não abriu: %v", err)
	}
	b.Close(context.Background())
}

func TestDestinoRecusaSchemaInvalido(t *testing.T) {
	for _, d := range []Destino{
		{Schema: "Servico", Cadeado: 1},
		{Schema: "servico; DROP TABLE accounts", Cadeado: 1},
		{Schema: "", Cadeado: 1},
		{Schema: "servico", Cadeado: 0},
	} {
		if _, err := AbrirPara(context.Background(), "postgres://ninguem@127.0.0.1:1/x", d); err == nil {
			t.Errorf("destino %+v devia ser recusado antes de conectar", d)
		}
	}
}
