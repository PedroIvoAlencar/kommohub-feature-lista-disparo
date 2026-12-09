package llm

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/agenciabs7/kommohub/internal/domain/agent"
)

// O cache de prompt da OpenAI casa o maior PREFIXO idêntico entre chamadas.
// Estes testes travam a única propriedade que faz o cache pegar: o começo do
// pedido não pode mudar entre uma conversa e outra da mesma conta.
//
// Antes deles, a data de hoje ia no fim do prompt do sistema — o prefixo mudava
// a cada minuto e nada dos ~9 mil tokens seguintes era reaproveitado.

func requisicaoDeExemplo(contexto string, historico ...string) agent.Requisicao {
	falas := make([]agent.Fala, 0, len(historico))
	for _, h := range historico {
		falas = append(falas, agent.Fala{Papel: agent.PapelLead, Texto: h})
	}
	return agent.Requisicao{
		Modelo:  "gpt-4o-mini",
		Sistema: "Você atende a Clínica Duarte no WhatsApp. Fale como a Camila fala.",
		Ferramentas: []agent.Ferramenta{
			{Nome: "mover_card", Descricao: "Move o lead de etapa."},
			{Nome: "enviar_produto", Descricao: "Manda foto do catálogo."},
		},
		Historico:     falas,
		ContextoFinal: contexto,
		ChaveDeCache:  "conta-abc",
	}
}

func TestPrefixoNaoMudaEntreConversas(t *testing.T) {
	a := mensagensParaOpenAI(requisicaoDeExemplo("HOJE é segunda-feira, 18/08/2026 09:14.", "oi"))
	b := mensagensParaOpenAI(requisicaoDeExemplo("HOJE é segunda-feira, 18/08/2026 09:15.", "boa tarde", "tudo bem?"))

	if a[0].Role != "system" || b[0].Role != "system" {
		t.Fatalf("a primeira mensagem precisa ser o prompt do sistema; veio %q e %q", a[0].Role, b[0].Role)
	}
	if a[0].Content != b[0].Content {
		t.Errorf("o prompt do sistema mudou entre chamadas — o cache não pega:\n  A: %q\n  B: %q", a[0].Content, b[0].Content)
	}
	if strings.Contains(a[0].Content, "HOJE é") {
		t.Error("a data voltou para o prompt do sistema: o prefixo passa a mudar a cada minuto")
	}
}

func TestContextoVariavelVaiParaOFim(t *testing.T) {
	msgs := mensagensParaOpenAI(requisicaoDeExemplo("HOJE é segunda-feira.", "oi", "quanto custa?"))
	ultima := msgs[len(msgs)-1]
	if !strings.Contains(ultima.Content, "HOJE é") {
		t.Errorf("o contexto variável deveria ser a última mensagem; veio %q", ultima.Content)
	}
	if len(msgs) != 4 {
		t.Errorf("esperava sistema + 2 falas + contexto = 4 mensagens, veio %d", len(msgs))
	}
}

func TestSemContextoFinalNadaEAcrescentado(t *testing.T) {
	msgs := mensagensParaOpenAI(requisicaoDeExemplo("", "oi"))
	if len(msgs) != 2 {
		t.Fatalf("esperava sistema + 1 fala = 2 mensagens, veio %d", len(msgs))
	}
}

// As ferramentas entram no prefixo cacheável junto do prompt do sistema. Se a
// serialização delas variar entre chamadas iguais, o cache também não pega.
func TestFerramentasSerializamIgual(t *testing.T) {
	req := requisicaoDeExemplo("qualquer coisa")
	primeira, err := json.Marshal(ferramentasParaOpenAI(req.Ferramentas))
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 20; i++ {
		outra, err := json.Marshal(ferramentasParaOpenAI(req.Ferramentas))
		if err != nil {
			t.Fatal(err)
		}
		if string(primeira) != string(outra) {
			t.Fatalf("as ferramentas serializaram diferente na volta %d:\n  %s\n  %s", i, primeira, outra)
		}
	}
}
