package migrador

import (
	"strings"
	"testing"
	"testing/fstest"
)

// As migrations embutidas são as que vão para produção: se uma delas tem nome
// torto, versão repetida ou BEGIN solto, isto quebra no CI e não no deploy.
func TestMigracoesEmbutidasSaoValidas(t *testing.T) {
	ms, err := Todas()
	if err != nil {
		t.Fatal(err)
	}
	if len(ms) < 12 {
		t.Fatalf("migrations embutidas = %d, queria ao menos as 12 do nascimento do migrador", len(ms))
	}
	for i, m := range ms {
		if i > 0 && m.Versao <= ms[i-1].Versao {
			t.Errorf("fora de ordem: %s depois de %s", m.Arquivo(), ms[i-1].Arquivo())
		}
		if len(m.Checksum) != 64 {
			t.Errorf("%s: checksum %q", m.Arquivo(), m.Checksum)
		}
	}
	if ms[0].Arquivo() != "001-multiplos-numeros.sql" {
		t.Errorf("a primeira é %s", ms[0].Arquivo())
	}
}

func TestCarregarRecusaOQueQuebrariaNoDeploy(t *testing.T) {
	casos := map[string]fstest.MapFS{
		"versão repetida": {
			"001-a.sql": {Data: []byte("SELECT 1;")},
			"001-b.sql": {Data: []byte("SELECT 1;")},
		},
		"nome fora do padrão": {"1-a.sql": {Data: []byte("SELECT 1;")}},
		"maiúscula no nome":   {"001-Ficha.sql": {Data: []byte("SELECT 1;")}},
		"BEGIN solto":         {"001-a.sql": {Data: []byte("BEGIN;\nSELECT 1;\nCOMMIT;")}},
		"COMMIT solto":        {"001-a.sql": {Data: []byte("SELECT 1;\ncommit;")}},
		"vazio":               {"001-a.sql": {Data: []byte("  \n")}},
		"versão zero":         {"000-a.sql": {Data: []byte("SELECT 1;")}},
	}
	for nome, dir := range casos {
		if _, err := Carregar(dir); err == nil {
			t.Errorf("%s: devia ser recusado", nome)
		}
	}

	// O BEGIN de um bloco plpgsql não é controle de transação.
	ok, err := Carregar(fstest.MapFS{
		"002-b.sql": {Data: []byte("DO $$\nBEGIN\n  RAISE NOTICE 'x';\nEND\n$$;")},
		"001-a.sql": {Data: []byte("-- migrador: fora-de-transacao\nCREATE INDEX CONCURRENTLY IF NOT EXISTS i ON t (c);")},
		"leia.md":   {Data: []byte("ignorado")},
	})
	if err != nil {
		t.Fatalf("plpgsql recusado por engano: %v", err)
	}
	if len(ok) != 2 || ok[0].Versao != 1 || !ok[0].ForaDeTransacao || ok[1].ForaDeTransacao {
		t.Errorf("carregadas = %+v", ok)
	}
}

func TestPlano(t *testing.T) {
	ms := []Migracao{
		{Versao: 1, Nome: "a", Checksum: "c1"},
		{Versao: 2, Nome: "b", Checksum: "c2"},
		{Versao: 3, Nome: "c", Checksum: "c3"},
	}
	p := Montar(ms, map[int]Registro{
		1: {Versao: 1, Checksum: "c1"},
		2: {Versao: 2, Checksum: "outro"}, // editada depois de aplicada
		9: {Versao: 9, Nome: "do-futuro"}, // banco já passou por migrador mais novo
	})
	var situacoes []string
	for _, it := range p.Itens {
		situacoes = append(situacoes, string(it.Situacao))
	}
	if got := strings.Join(situacoes, ","); got != "aplicada,alterada,pendente" {
		t.Errorf("situações = %s", got)
	}
	if len(p.Pendentes()) != 1 || p.Pendentes()[0].Versao != 3 {
		t.Errorf("pendentes = %+v", p.Pendentes())
	}
	if len(p.Alteradas()) != 1 || len(p.Desconhecidas) != 1 || p.Desconhecidas[0].Versao != 9 {
		t.Errorf("alteradas = %+v, desconhecidas = %+v", p.Alteradas(), p.Desconhecidas)
	}
}
