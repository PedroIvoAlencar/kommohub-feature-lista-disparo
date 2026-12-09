package migrador

import (
	"context"
	"testing"

	"github.com/agenciabs7/kommohub/docs"
)

// O deploy numa instalação nova conecta num banco virgem: o aplicar carrega o
// retrato embutido da v1 e segue com as migrations. Este teste percorre esse
// caminho inteiro e confere que ele chega ao MESMO schema do caminho antigo
// (schema.sh carregando docs/schema-producao-v1.sql por fora).
func TestBancoVirgemGanhaABaseEDepoisAsMigrations(t *testing.T) {
	ctx := context.Background()

	virgem := bancoTemporario(t)
	b := abrir(t, virgem)
	tem, err := b.TemBase(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if tem {
		t.Fatal("banco recém-criado não devia ter a base da v1")
	}
	if err := b.AplicarBase(ctx, docs.SchemaProducaoV1); err != nil {
		t.Fatal(err)
	}
	if tem, err = b.TemBase(ctx); err != nil || !tem {
		t.Fatalf("depois de AplicarBase: tem=%v err=%v — a sentinela (accounts) devia existir", tem, err)
	}
	if _, err := b.Aplicar(ctx, todas(t), Opcoes{Origem: "teste"}); err != nil {
		t.Fatalf("migrations depois da base embutida: %v", err)
	}

	caminhoAntigo := bancoTemporario(t)
	carregarSchema(t, caminhoAntigo, baseAntiga)
	if _, err := abrir(t, caminhoAntigo).Aplicar(ctx, todas(t), Opcoes{Origem: "teste"}); err != nil {
		t.Fatal(err)
	}

	soNoVirgem, soNoAntigo := diferenca(catalogo(t, virgem), catalogo(t, caminhoAntigo))
	for _, s := range soNoVirgem {
		t.Errorf("o caminho embutido criou e o schema.sh não: %s", s)
	}
	for _, s := range soNoAntigo {
		t.Errorf("o schema.sh cria e o caminho embutido não: %s", s)
	}
}
