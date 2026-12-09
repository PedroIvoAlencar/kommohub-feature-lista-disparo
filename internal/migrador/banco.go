package migrador

import (
	"context"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// Banco é UMA conexão, e não um pool, de propósito: o cadeado advisory é da
// sessão, e um pool poderia pegá-lo numa conexão e aplicar a migration em
// outra — que é o mesmo que não ter cadeado.
type Banco struct {
	conn    *pgx.Conn
	destino Destino

	mu     sync.Mutex
	avisos []string
}

// Destino diz em que schema o migrador guarda o registro do que rodou e qual
// cadeado ele segura. Produção é o schema da v1 (public). Cada serviço de
// integração é dono de um schema próprio, com registro e cadeado próprios:
// donos diferentes não precisam se excluir — só não podem dividir o registro,
// senão a 001 de um serviço passaria por aplicada por causa da 001 de outro.
type Destino struct {
	Schema  string
	Cadeado int64
}

// chaveDoCadeado é o advisory lock do migrador de produção. Diferente do
// 4919372 do cmd/migrate (o goose do schema alvo): são migradores de schemas
// diferentes e não precisam se excluir. Os serviços de integração usam outros
// (docs/integracoes.md lista os que estão em uso).
const chaveDoCadeado = 7364501

// Producao é o destino de sempre: public.migracoes_aplicadas.
var Producao = Destino{Schema: "public", Cadeado: chaveDoCadeado}

var reNomeDeSchema = regexp.MustCompile(`^[a-z_][a-z0-9_]{0,62}$`)

func (d Destino) validar() error {
	if !reNomeDeSchema.MatchString(d.Schema) {
		return fmt.Errorf("schema %q inválido: use letras minúsculas, dígitos e _", d.Schema)
	}
	if d.Cadeado == 0 {
		return errors.New("o destino precisa de um cadeado próprio")
	}
	return nil
}

// registro é o nome qualificado da tabela que lembra o que rodou.
func (d Destino) registro() string { return d.Schema + ".migracoes_aplicadas" }

// Abrir conecta ao schema de produção. NOTICE e WARNING do Postgres são
// guardados: é por eles que uma migration diz "fiz, mas com ressalva" (a 012
// avisa de produto órfão), e isso tem de chegar ao log do deploy, não se
// perder no servidor.
func Abrir(ctx context.Context, dsn string) (*Banco, error) {
	return AbrirPara(ctx, dsn, Producao)
}

// AbrirPara conecta para migrar outro destino — o schema de um serviço.
func AbrirPara(ctx context.Context, dsn string, destino Destino) (*Banco, error) {
	if err := destino.validar(); err != nil {
		return nil, err
	}
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		return nil, fmt.Errorf("lendo o endereço do banco: %w", err)
	}
	// O mesmo endereço serve ao pool do serviço (pool_max_conns=5). Numa
	// conexão simples o pgx repassaria esses parâmetros ao servidor, que os
	// recusa — e o serviço não subiria por causa da migração.
	for k := range cfg.RuntimeParams {
		if strings.HasPrefix(k, "pool_") {
			delete(cfg.RuntimeParams, k)
		}
	}
	b := &Banco{destino: destino}
	cfg.OnNotice = func(_ *pgconn.PgConn, n *pgconn.Notice) {
		// NOTICE de "já existe, pulando" é o ruído normal de migration
		// idempotente; só WARNING para cima é ressalva de verdade.
		if n.Severity == "NOTICE" || n.Severity == "INFO" || n.Severity == "DEBUG" || n.Severity == "LOG" {
			return
		}
		b.mu.Lock()
		b.avisos = append(b.avisos, n.Severity+": "+n.Message)
		b.mu.Unlock()
	}
	conn, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("conectando no banco: %w", err)
	}
	b.conn = conn
	return b, nil
}

func (b *Banco) Close(ctx context.Context) { _ = b.conn.Close(ctx) }

func (b *Banco) colherAvisos() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := b.avisos
	b.avisos = nil
	return out
}

// ddlDoRegistro é a tabela que lembra o que rodou. Criada pelo próprio
// migrador, antes de tudo: ela é a pré-condição das outras, então não pode ser
// uma migration. Fora de account_id e fora de tudo que a v1 lê.
func (d Destino) ddlDoRegistro() string {
	return `
CREATE TABLE IF NOT EXISTS ` + d.registro() + ` (
    versao       integer PRIMARY KEY,
    nome         text NOT NULL,
    checksum     text NOT NULL,
    aplicada_em  timestamp with time zone DEFAULT now() NOT NULL,
    duracao_ms   integer NOT NULL,
    aplicada_por text DEFAULT ''::text NOT NULL
)`
}

// Aplicadas lê o que já rodou neste banco. Banco sem a tabela nunca viu o
// migrador: nada aplicado — e isso não é erro, é o primeiro deploy.
func (b *Banco) Aplicadas(ctx context.Context) (map[int]Registro, error) {
	var existe bool
	if err := b.conn.QueryRow(ctx, `SELECT to_regclass($1) IS NOT NULL`, b.destino.registro()).Scan(&existe); err != nil {
		return nil, err
	}
	out := map[int]Registro{}
	if !existe {
		return out, nil
	}
	rows, err := b.conn.Query(ctx, `SELECT versao, nome, checksum, aplicada_em, duracao_ms, aplicada_por
		FROM `+b.destino.registro())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var r Registro
		if err := rows.Scan(&r.Versao, &r.Nome, &r.Checksum, &r.AplicadaEm, &r.DuracaoMs, &r.AplicadaPor); err != nil {
			return nil, err
		}
		out[r.Versao] = r
	}
	return out, rows.Err()
}

// Status monta o plano sem mudar nada — nem a tabela de registro é criada.
func (b *Banco) Status(ctx context.Context, migracoes []Migracao) (Plano, error) {
	aplicadas, err := b.Aplicadas(ctx)
	if err != nil {
		return Plano{}, err
	}
	return Montar(migracoes, aplicadas), nil
}

// Opcoes de Aplicar. Os padrões são os de produção; os testes encurtam.
type Opcoes struct {
	// Origem vai para aplicada_por: qual deploy, de qual máquina.
	Origem string
	// EsperaDoCadeado é quanto esperar se outro migrador estiver rodando.
	EsperaDoCadeado time.Duration
	// TempoDeLock é o lock_timeout de cada migration. Um ALTER TABLE espera o
	// lock exclusivo na FILA — e, enquanto espera, toda consulta nova àquela
	// tabela entra na fila atrás dele. Numa tabela quente (messages), esperar
	// 30 s é parar o atendimento por 30 s. Melhor desistir rápido e tentar de
	// novo do que travar a API esperando.
	TempoDeLock time.Duration
	// Tentativas quando o lock não vem no tempo.
	Tentativas int
	// Saida recebe o andamento, linha a linha.
	Saida io.Writer
}

func (o *Opcoes) completar() {
	if o.EsperaDoCadeado <= 0 {
		o.EsperaDoCadeado = 2 * time.Minute
	}
	if o.TempoDeLock <= 0 {
		o.TempoDeLock = 5 * time.Second
	}
	if o.Tentativas <= 0 {
		o.Tentativas = 3
	}
	if o.Saida == nil {
		o.Saida = io.Discard
	}
}

// Resultado de uma migration aplicada.
type Resultado struct {
	Migracao
	Duracao time.Duration
	Avisos  []string
}

// ErrOutroMigrador: outro migrador segurou o cadeado além da espera.
var ErrOutroMigrador = errors.New("outro migrador está rodando neste banco")

// Aplicar roda as pendentes, em ordem, cada uma na sua transação junto com o
// próprio registro: ou a migration e a linha em migracoes_aplicadas entram
// juntas, ou nenhuma das duas. Para na primeira que falhar — as seguintes
// podem depender dela.
//
// Recusa começar se alguma migration aplicada foi editada depois: seguir
// deixaria o banco com um efeito que o repositório não descreve mais.
func (b *Banco) Aplicar(ctx context.Context, migracoes []Migracao, op Opcoes) ([]Resultado, error) {
	op.completar()
	// O schema de um serviço nasce aqui; o de produção existe desde sempre.
	if b.destino.Schema != Producao.Schema {
		if _, err := b.conn.Exec(ctx, `CREATE SCHEMA IF NOT EXISTS `+b.destino.Schema); err != nil {
			return nil, fmt.Errorf("criando o schema %s: %w", b.destino.Schema, err)
		}
	}
	if _, err := b.conn.Exec(ctx, b.destino.ddlDoRegistro()); err != nil {
		return nil, fmt.Errorf("criando migracoes_aplicadas: %w", err)
	}
	if err := b.pegarCadeado(ctx, op.EsperaDoCadeado); err != nil {
		return nil, err
	}
	defer func() {
		_, _ = b.conn.Exec(context.WithoutCancel(ctx), `SELECT pg_advisory_unlock($1)`, b.destino.Cadeado)
	}()

	// O plano é lido DEPOIS do cadeado: antes dele, outro migrador poderia
	// estar aplicando justamente o que este acharia pendente.
	plano, err := b.Status(ctx, migracoes)
	if err != nil {
		return nil, err
	}
	if alteradas := plano.Alteradas(); len(alteradas) > 0 {
		var nomes []string
		for _, a := range alteradas {
			nomes = append(nomes, a.Arquivo())
		}
		return nil, fmt.Errorf("%s mudou depois de aplicada neste banco — migration aplicada não se edita: desfaça a edição e crie uma migration nova", strings.Join(nomes, ", "))
	}

	var feitas []Resultado
	for _, m := range plano.Pendentes() {
		_, _ = fmt.Fprintf(op.Saida, "aplicando %s…\n", m.Arquivo())
		inicio := time.Now()
		if err := b.aplicarUma(ctx, m, op); err != nil {
			return feitas, fmt.Errorf("%s falhou (nada dela ficou no banco): %w", m.Arquivo(), err)
		}
		r := Resultado{Migracao: m, Duracao: time.Since(inicio), Avisos: b.colherAvisos()}
		_, _ = fmt.Fprintf(op.Saida, "  ok em %s\n", r.Duracao.Round(time.Millisecond))
		for _, a := range r.Avisos {
			_, _ = fmt.Fprintf(op.Saida, "  %s\n", a)
		}
		feitas = append(feitas, r)
	}
	return feitas, nil
}

func (b *Banco) pegarCadeado(ctx context.Context, espera time.Duration) error {
	limite := time.Now().Add(espera)
	for {
		var ok bool
		if err := b.conn.QueryRow(ctx, `SELECT pg_try_advisory_lock($1)`, b.destino.Cadeado).Scan(&ok); err != nil {
			return fmt.Errorf("pedindo o cadeado do migrador: %w", err)
		}
		if ok {
			return nil
		}
		if time.Now().After(limite) {
			return fmt.Errorf("%w (esperei %s) — dois deploys ao mesmo tempo? espere o outro terminar", ErrOutroMigrador, espera)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
}

// aplicarUma roda uma migration, repetindo quando o que falhou foi só o lock
// que não veio a tempo (55P03). Repetir é seguro porque nada ficou: a
// transação voltou inteira.
func (b *Banco) aplicarUma(ctx context.Context, m Migracao, op Opcoes) error {
	var err error
	for tentativa := 1; tentativa <= op.Tentativas; tentativa++ {
		inicio := time.Now()
		if m.ForaDeTransacao {
			err = b.aplicarForaDeTransacao(ctx, m, op, inicio)
		} else {
			err = b.aplicarNaTransacao(ctx, m, op, inicio)
		}
		var pgErr *pgconn.PgError
		if err == nil || !errors.As(err, &pgErr) || pgErr.Code != "55P03" {
			return err
		}
		_, _ = fmt.Fprintf(op.Saida, "  a tabela está ocupada (lock não veio em %s); tentativa %d de %d\n",
			op.TempoDeLock, tentativa, op.Tentativas)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Duration(tentativa) * 2 * time.Second):
		}
	}
	return fmt.Errorf("o lock da tabela não veio em %d tentativas de %s — tem transação longa segurando a tabela; rode de novo fora do pico: %w",
		op.Tentativas, op.TempoDeLock, err)
}

func (b *Banco) aplicarNaTransacao(ctx context.Context, m Migracao, op Opcoes, inicio time.Time) error {
	tx, err := b.conn.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	if _, err := tx.Exec(ctx, fmt.Sprintf("SET LOCAL lock_timeout = '%dms'", op.TempoDeLock.Milliseconds())); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, m.SQL); err != nil {
		return err
	}
	if err := registrar(ctx, tx, b.destino, m, op.Origem, inicio); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// aplicarForaDeTransacao é para CREATE INDEX CONCURRENTLY e afins. Sem a
// transação, o registro só entra se a migration inteira passou — e a
// migration precisa ser idempotente, porque uma falha no meio deixa metade
// feita.
func (b *Banco) aplicarForaDeTransacao(ctx context.Context, m Migracao, op Opcoes, inicio time.Time) error {
	if _, err := b.conn.Exec(ctx, fmt.Sprintf("SET lock_timeout = '%dms'", op.TempoDeLock.Milliseconds())); err != nil {
		return err
	}
	defer func() { _, _ = b.conn.Exec(context.WithoutCancel(ctx), "RESET lock_timeout") }()
	if _, err := b.conn.Exec(ctx, m.SQL); err != nil {
		return err
	}
	return registrar(ctx, b.conn, b.destino, m, op.Origem, inicio)
}

type executor interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

func registrar(ctx context.Context, e executor, d Destino, m Migracao, origem string, inicio time.Time) error {
	_, err := e.Exec(ctx, `INSERT INTO `+d.registro()+` (versao, nome, checksum, duracao_ms, aplicada_por)
		VALUES ($1, $2, $3, $4, $5)`,
		m.Versao, m.Nome, m.Checksum, int(time.Since(inicio).Milliseconds()), origem)
	if err != nil {
		return fmt.Errorf("registrando a migration: %w", err)
	}
	return nil
}
