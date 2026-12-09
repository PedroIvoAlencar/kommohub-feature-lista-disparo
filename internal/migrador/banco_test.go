package migrador

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// Os testes de banco criam um BANCO temporário por teste no Postgres de
// VARREDURA_TEST_DB, carregam nele um schema de verdade do repositório e rodam
// o migrador inteiro contra ele. Banco próprio, e não o de teste da suíte,
// porque as migrations mexem em tabela (DROP/ADD CONSTRAINT) e o banco da
// suíte é compartilhado.

const (
	baseAntiga       = "../../docs/schema-producao-v1.sql"       // o que uma instalação nova carrega
	schemaDeProducao = "../../schema/producao/001_schema_v1.sql" // o retrato do RDS real
)

// bancoTemporario cria um banco vazio e devolve o endereço dele.
func bancoTemporario(t *testing.T) string {
	t.Helper()
	base := os.Getenv("VARREDURA_TEST_DB")
	if base == "" {
		if testing.Short() {
			t.Skip("teste de banco: rode sem -short, ou defina VARREDURA_TEST_DB")
		}
		t.Fatal("teste de banco sem VARREDURA_TEST_DB definida")
	}
	ctx := context.Background()
	admin, err := pgx.Connect(ctx, base)
	if err != nil {
		t.Fatalf("conectando no banco de teste: %v", err)
	}
	defer func() { _ = admin.Close(ctx) }()

	nome := "migrador_" + strings.ReplaceAll(uuid.NewString()[:13], "-", "")
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+nome); err != nil {
		t.Fatalf("criando o banco temporário (o usuário do teste precisa de CREATEDB): %v", err)
	}
	t.Cleanup(func() {
		c, err := pgx.Connect(context.Background(), base)
		if err != nil {
			return
		}
		defer func() { _ = c.Close(context.Background()) }()
		_, _ = c.Exec(context.Background(), "DROP DATABASE IF EXISTS "+nome+" WITH (FORCE)")
	})
	u, err := url.Parse(base)
	if err != nil {
		t.Fatal(err)
	}
	u.Path = "/" + nome
	return u.String()
}

// carregarSchema roda um dump do pg_dump. As linhas de meta-comando do psql
// (\restrict) ficam de fora — elas não são SQL.
func carregarSchema(t *testing.T, dsn, arquivo string) {
	t.Helper()
	bruto, err := os.ReadFile(arquivo)
	if err != nil {
		t.Fatal(err)
	}
	var sql strings.Builder
	for _, linha := range strings.Split(string(bruto), "\n") {
		if strings.HasPrefix(linha, `\`) {
			continue
		}
		sql.WriteString(linha + "\n")
	}
	ctx := context.Background()
	c, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close(ctx) }()
	if _, err := c.Exec(ctx, sql.String()); err != nil {
		t.Fatalf("carregando %s: %v", arquivo, err)
	}
}

func abrir(t *testing.T, dsn string) *Banco {
	t.Helper()
	b, err := Abrir(context.Background(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.Close(context.Background()) })
	return b
}

// catalogo é o schema como o Postgres o vê: colunas (tipo, nulo, padrão),
// restrições, índices, triggers, funções e extensões. A tabela do próprio
// migrador fica de fora — ela só existe onde o migrador já rodou.
//
// A função entra pelo hash da definição inteira: corpo diferente entre a
// migration e schema/producao é um trigger que faz uma coisa numa instalação
// e outra na outra. As funções das extensões ficam de fora.
func catalogo(t *testing.T, dsn string) []string {
	t.Helper()
	ctx := context.Background()
	c, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close(ctx) }()
	rows, err := c.Query(ctx, `
		SELECT 'coluna '||table_name||'.'||column_name||' '||data_type||' nulo='||is_nullable||' padrao='||coalesce(column_default,'')
		  FROM information_schema.columns WHERE table_schema='public' AND table_name <> 'migracoes_aplicadas'
		UNION ALL
		SELECT 'restricao '||conrelid::regclass||' '||conname||' '||pg_get_constraintdef(oid)
		  FROM pg_constraint WHERE connamespace='public'::regnamespace AND conrelid::regclass::text <> 'migracoes_aplicadas'
		UNION ALL
		SELECT 'indice '||tablename||' '||indexname||' '||indexdef
		  FROM pg_indexes WHERE schemaname='public' AND tablename <> 'migracoes_aplicadas'
		UNION ALL
		SELECT 'gatilho '||tgrelid::regclass||' '||pg_get_triggerdef(oid)
		  FROM pg_trigger WHERE NOT tgisinternal
		UNION ALL
		SELECT 'funcao '||p.proname||' '||md5(pg_get_functiondef(p.oid))
		  FROM pg_proc p
		 WHERE p.pronamespace='public'::regnamespace
		   AND NOT EXISTS (SELECT 1 FROM pg_depend d WHERE d.objid = p.oid AND d.deptype = 'e')
		UNION ALL
		SELECT 'extensao '||extname FROM pg_extension
		ORDER BY 1`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		out = append(out, s)
	}
	return out
}

func diferenca(a, b []string) (soEmA, soEmB []string) {
	emA, emB := map[string]bool{}, map[string]bool{}
	for _, s := range a {
		emA[s] = true
	}
	for _, s := range b {
		emB[s] = true
	}
	for _, s := range a {
		if !emB[s] {
			soEmA = append(soEmA, s)
		}
	}
	for _, s := range b {
		if !emA[s] {
			soEmB = append(soEmB, s)
		}
	}
	return
}

func todas(t *testing.T) []Migracao {
	t.Helper()
	ms, err := Todas()
	if err != nil {
		t.Fatal(err)
	}
	return ms
}

// TestInstalacaoNovaFicaIgualAProducao é a garantia que o migrador existe para
// dar: uma instalação nova (a base antiga que o schema.sh carrega) mais todas
// as migrations chega EXATAMENTE ao schema de produção.
//
// É também a guarda do futuro. Mudou o banco de produção sem migration? Ou
// escreveu a migration e esqueceu de atualizar schema/producao (que o sqlc
// lê)? Este teste diz o que sobra de um lado e falta do outro.
func TestInstalacaoNovaFicaIgualAProducao(t *testing.T) {
	nova := bancoTemporario(t)
	carregarSchema(t, nova, baseAntiga)
	if _, err := abrir(t, nova).Aplicar(context.Background(), todas(t), Opcoes{Origem: "teste"}); err != nil {
		t.Fatalf("aplicando as migrations na instalação nova: %v", err)
	}

	producao := bancoTemporario(t)
	carregarSchema(t, producao, schemaDeProducao)

	soNaNova, soNaProducao := diferenca(catalogo(t, nova), catalogo(t, producao))
	for _, s := range soNaNova {
		t.Errorf("a instalação nova tem e a produção não: %s", s)
	}
	for _, s := range soNaProducao {
		t.Errorf("a produção tem e nenhuma migration cria: %s", s)
	}
}

// O primeiro deploy com o migrador roda TODAS as migrations num banco que já
// passou por elas à mão. Elas precisam ser inofensivas ali — inclusive com uma
// chave da DeepSeek já gravada, que é o caso em que a 004 (que ainda não
// conhece deepseek_key) recusaria a linha se validasse o CHECK.
func TestProducaoDeHojeAceitaTodasAsMigrations(t *testing.T) {
	ctx := context.Background()
	dsn := bancoTemporario(t)
	carregarSchema(t, dsn, schemaDeProducao)
	c, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	conta := uuid.New()
	for _, sql := range []string{
		fmt.Sprintf(`INSERT INTO public.accounts (id, name, subdomain) VALUES ('%s','Conta','')`, conta),
		fmt.Sprintf(`INSERT INTO public.credentials (account_id, kind, secret_ref) VALUES ('%s','deepseek_key','abc')`, conta),
	} {
		if _, err := c.Exec(ctx, sql); err != nil {
			t.Fatalf("semeando: %v", err)
		}
	}
	_ = c.Close(ctx)

	b := abrir(t, dsn)
	feitas, err := b.Aplicar(ctx, todas(t), Opcoes{Origem: "teste"})
	if err != nil {
		t.Fatalf("o primeiro deploy com o migrador falharia na produção de hoje: %v", err)
	}
	if len(feitas) != len(todas(t)) {
		t.Errorf("aplicadas = %d, queria todas (%d) registradas", len(feitas), len(todas(t)))
	}
	// E o CHECK final é o completo e validado — a 005 depois da 004.
	var def string
	c2, _ := pgx.Connect(ctx, dsn)
	defer func() { _ = c2.Close(ctx) }()
	if err := c2.QueryRow(ctx, `SELECT pg_get_constraintdef(oid) FROM pg_constraint WHERE conname='credentials_kind_check'`).Scan(&def); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(def, "deepseek_key") || strings.Contains(def, "NOT VALID") {
		t.Errorf("CHECK final = %s", def)
	}
}

func TestAplicarDeNovoNaoFazNada(t *testing.T) {
	ctx := context.Background()
	dsn := bancoTemporario(t)
	carregarSchema(t, dsn, baseAntiga)
	b := abrir(t, dsn)
	if _, err := b.Aplicar(ctx, todas(t), Opcoes{Origem: "primeiro"}); err != nil {
		t.Fatal(err)
	}
	feitas, err := b.Aplicar(ctx, todas(t), Opcoes{Origem: "segundo"})
	if err != nil || len(feitas) != 0 {
		t.Fatalf("segunda passada: %d aplicada(s), err %v", len(feitas), err)
	}
	plano, err := b.Status(ctx, todas(t))
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range plano.Itens {
		if it.Situacao != Aplicada || it.Registro == nil || it.Registro.AplicadaPor != "primeiro" {
			t.Errorf("%s: %s %+v", it.Arquivo(), it.Situacao, it.Registro)
		}
	}
}

// Uma migration que falha não deixa NADA dela no banco — nem efeito, nem
// registro — e as seguintes não rodam.
func TestMigrationQueFalhaNaoDeixaRastroEParaAsSeguintes(t *testing.T) {
	ctx := context.Background()
	dsn := bancoTemporario(t)
	ms, err := Carregar(fstest.MapFS{
		"001-cria.sql":   {Data: []byte("CREATE TABLE public.um (id int);")},
		"002-quebra.sql": {Data: []byte("CREATE TABLE public.dois (id int);\nSELECT coluna_que_nao_existe FROM public.um;")},
		"003-depois.sql": {Data: []byte("CREATE TABLE public.tres (id int);")},
	})
	if err != nil {
		t.Fatal(err)
	}
	b := abrir(t, dsn)
	feitas, err := b.Aplicar(ctx, ms, Opcoes{Origem: "teste"})
	if err == nil || !strings.Contains(err.Error(), "002-quebra.sql") {
		t.Fatalf("erro = %v, queria a 002 nomeada", err)
	}
	if len(feitas) != 1 {
		t.Errorf("feitas = %d, queria só a 001", len(feitas))
	}
	var dois, tres bool
	c, _ := pgx.Connect(ctx, dsn)
	defer func() { _ = c.Close(ctx) }()
	_ = c.QueryRow(ctx, `SELECT to_regclass('public.dois') IS NOT NULL, to_regclass('public.tres') IS NOT NULL`).Scan(&dois, &tres)
	if dois || tres {
		t.Errorf("sobrou rastro: tabela dois=%v tres=%v", dois, tres)
	}
	aplicadas, _ := b.Aplicadas(ctx)
	if len(aplicadas) != 1 {
		t.Errorf("registros = %v, queria só a 001", aplicadas)
	}
}

// Migration editada depois de aplicada trava tudo, antes de aplicar qualquer
// pendente.
func TestMigrationEditadaDepoisDeAplicadaTravaODeploy(t *testing.T) {
	ctx := context.Background()
	dsn := bancoTemporario(t)
	b := abrir(t, dsn)
	v1, _ := Carregar(fstest.MapFS{"001-cria.sql": {Data: []byte("CREATE TABLE public.um (id int);")}})
	if _, err := b.Aplicar(ctx, v1, Opcoes{}); err != nil {
		t.Fatal(err)
	}
	v2, _ := Carregar(fstest.MapFS{
		"001-cria.sql": {Data: []byte("CREATE TABLE public.um (id bigint);")}, // editada
		"002-nova.sql": {Data: []byte("CREATE TABLE public.dois (id int);")},
	})
	_, err := b.Aplicar(ctx, v2, Opcoes{})
	if err == nil || !strings.Contains(err.Error(), "001-cria.sql mudou depois de aplicada") {
		t.Fatalf("erro = %v", err)
	}
	if aplicadas, _ := b.Aplicadas(ctx); len(aplicadas) != 1 {
		t.Errorf("a 002 rodou mesmo com a 001 editada: %v", aplicadas)
	}
}

// Dois deploys ao mesmo tempo: o segundo espera o cadeado e desiste com uma
// mensagem que diz o que está acontecendo.
func TestDoisMigradoresAoMesmoTempo(t *testing.T) {
	ctx := context.Background()
	dsn := bancoTemporario(t)
	outro, _ := pgx.Connect(ctx, dsn)
	defer func() { _ = outro.Close(ctx) }()
	if _, err := outro.Exec(ctx, `SELECT pg_advisory_lock($1)`, chaveDoCadeado); err != nil {
		t.Fatal(err)
	}
	ms, _ := Carregar(fstest.MapFS{"001-cria.sql": {Data: []byte("CREATE TABLE public.um (id int);")}})
	_, err := abrir(t, dsn).Aplicar(ctx, ms, Opcoes{EsperaDoCadeado: 1500 * time.Millisecond})
	if !errors.Is(err, ErrOutroMigrador) {
		t.Fatalf("erro = %v, queria ErrOutroMigrador", err)
	}
}

// Uma tabela presa por uma transação longa não trava a migration para sempre
// — e, principalmente, a migration não fica na fila travando a API atrás
// dela: desiste em lock_timeout, tenta de novo, e explica.
func TestTabelaOcupadaNaoTravaODeploy(t *testing.T) {
	ctx := context.Background()
	dsn := bancoTemporario(t)
	c, _ := pgx.Connect(ctx, dsn)
	defer func() { _ = c.Close(ctx) }()
	if _, err := c.Exec(ctx, `CREATE TABLE public.quente (id int)`); err != nil {
		t.Fatal(err)
	}
	// A "API" com uma transação aberta lendo a tabela.
	tx, err := c.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `SELECT * FROM public.quente`); err != nil {
		t.Fatal(err)
	}

	ms, _ := Carregar(fstest.MapFS{"001-coluna.sql": {Data: []byte("ALTER TABLE public.quente ADD COLUMN nova int;")}})
	var saida bytes.Buffer
	inicio := time.Now()
	_, err = abrir(t, dsn).Aplicar(ctx, ms, Opcoes{TempoDeLock: 200 * time.Millisecond, Tentativas: 2, Saida: &saida})
	if err == nil || !strings.Contains(err.Error(), "lock da tabela não veio em 2 tentativas") {
		t.Fatalf("erro = %v", err)
	}
	if time.Since(inicio) > 20*time.Second {
		t.Errorf("demorou %s — o lock_timeout não está valendo", time.Since(inicio))
	}
	if !strings.Contains(saida.String(), "tentativa 1 de 2") {
		t.Errorf("o andamento não contou a tentativa:\n%s", saida.String())
	}
}

// O que a migration avisa (WARNING) chega ao resultado — é o que vai para o
// log do deploy.
func TestAvisoDaMigrationChegaAoDeploy(t *testing.T) {
	ctx := context.Background()
	dsn := bancoTemporario(t)
	// A segunda criação gera o NOTICE de "já existe, pulando" — o ruído que
	// NÃO pode chegar ao deploy; o WARNING do bloco é o aviso que tem de chegar.
	ms, _ := Carregar(fstest.MapFS{"001-avisa.sql": {Data: []byte(
		"CREATE TABLE public.um (id int);\nCREATE TABLE IF NOT EXISTS public.um (id int);\n" +
			"DO $$\nBEGIN\n  RAISE WARNING 'há órfãos a limpar';\nEND\n$$;")}})
	feitas, err := abrir(t, dsn).Aplicar(ctx, ms, Opcoes{})
	if err != nil {
		t.Fatal(err)
	}
	if len(feitas) != 1 || len(feitas[0].Avisos) != 1 || !strings.Contains(feitas[0].Avisos[0], "há órfãos a limpar") {
		t.Errorf("avisos = %+v (o NOTICE do IF NOT EXISTS não pode entrar, o WARNING tem de entrar)", feitas)
	}
}
