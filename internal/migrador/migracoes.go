// Package migrador aplica as migrations do schema de PRODUÇÃO — o banco do v1,
// que a v2 divide — e lembra, em cada banco, quais já rodaram.
//
// Antes dele havia três caminhos e nenhum registro: DDL em docs/ddl aplicada à
// mão por psql, DDL embutida em flags da varredura, e as migrations do schema
// ALVO da v2 (migrations/, goose), que nunca rodaram em produção. Com uma
// frota de instalações em contas AWS diferentes, ninguém sabia qual DDL tinha
// entrado em qual banco — e a ordem "DDL antes do deploy" dependia de alguém
// lembrar.
//
// As migrations moram em sql/, EMBUTIDAS no binário: a versão do migrador que
// roda carrega exatamente as migrations dela, e o deploy roda o migrador da
// mesma leva de código da API que vai subir.
//
// migrations/ (goose, schema alvo) continua fora daqui: é outro schema, para
// outra fase (ver docs/decisoes.md, decisão 8).
package migrador

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

//go:embed sql/*.sql
var arquivos embed.FS

// Migracao é um arquivo de sql/.
type Migracao struct {
	Versao int
	Nome   string // o que vem depois do número: "resposta-em-audio"
	SQL    string
	// Checksum do conteúdo. Migration aplicada não se edita: se o arquivo
	// mudou depois de rodar num banco, o migrador se recusa a seguir — o banco
	// tem o efeito da versão antiga, e a nova nunca vai rodar lá.
	Checksum string
	// ForaDeTransacao é para o que o Postgres não aceita dentro de transação
	// (CREATE INDEX CONCURRENTLY). Pede o marcador no próprio arquivo.
	ForaDeTransacao bool
}

// Arquivo é o nome do arquivo em sql/.
func (m Migracao) Arquivo() string { return fmt.Sprintf("%03d-%s.sql", m.Versao, m.Nome) }

var (
	reNomeDoArquivo = regexp.MustCompile(`^(\d{3})-([a-z0-9]+(?:-[a-z0-9]+)*)\.sql$`)
	// BEGIN/COMMIT soltos no arquivo fechariam a transação que o migrador abre
	// — e o registro da migration iria para uma transação e o efeito para
	// outra. O BEGIN de um bloco plpgsql não tem ponto e vírgula e passa.
	reControleDeTransacao   = regexp.MustCompile(`(?im)^\s*(begin|commit|rollback|start\s+transaction)\s*;`)
	marcadorForaDeTransacao = "-- migrador: fora-de-transacao"
)

// Todas devolve as migrations embutidas, em ordem.
func Todas() ([]Migracao, error) {
	sub, err := fs.Sub(arquivos, "sql")
	if err != nil {
		return nil, err
	}
	return Carregar(sub)
}

// Carregar lê as migrations de um diretório. Recusa — antes de tocar em banco
// nenhum — nome fora do padrão, versão repetida e controle de transação no
// arquivo: são os erros que só apareceriam no meio de um deploy.
func Carregar(dir fs.FS) ([]Migracao, error) {
	entradas, err := fs.ReadDir(dir, ".")
	if err != nil {
		return nil, fmt.Errorf("lendo as migrations: %w", err)
	}
	vistas := map[int]string{}
	var out []Migracao
	for _, e := range entradas {
		if e.IsDir() || path.Ext(e.Name()) != ".sql" {
			continue
		}
		partes := reNomeDoArquivo.FindStringSubmatch(e.Name())
		if partes == nil {
			return nil, fmt.Errorf("%s: o nome precisa ser NNN-nome-em-minusculas.sql", e.Name())
		}
		versao, _ := strconv.Atoi(partes[1])
		if versao == 0 {
			return nil, fmt.Errorf("%s: a numeração começa em 001", e.Name())
		}
		if outra, ja := vistas[versao]; ja {
			// Acontece quando duas pessoas criam a mesma próxima migration em
			// paralelo. Renumere a sua para depois da última.
			return nil, fmt.Errorf("%s e %s têm a mesma versão %03d — renumere a mais nova", outra, e.Name(), versao)
		}
		vistas[versao] = e.Name()

		conteudo, err := fs.ReadFile(dir, e.Name())
		if err != nil {
			return nil, err
		}
		sql := string(conteudo)
		if reControleDeTransacao.MatchString(sql) {
			return nil, fmt.Errorf("%s: tire o BEGIN/COMMIT — o migrador abre a transação de cada migration e grava o registro dentro dela", e.Name())
		}
		if strings.TrimSpace(sql) == "" {
			return nil, fmt.Errorf("%s: arquivo vazio", e.Name())
		}
		soma := sha256.Sum256(conteudo)
		out = append(out, Migracao{
			Versao: versao, Nome: partes[2], SQL: sql,
			Checksum:        hex.EncodeToString(soma[:]),
			ForaDeTransacao: strings.Contains(sql, marcadorForaDeTransacao),
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Versao < out[j].Versao })
	return out, nil
}
