package handlers

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/agenciabs7/kommohub/internal/domain/credencial"
)

// O catálogo da Sonhar declara os tipos — categoria, tamanho, firmeza — como
// filtros com lista de valores, e o agente os jogava fora: o modelo só podia
// escrever "box baú casal" em texto livre, o servidor adivinhava do outro lado
// e o lead recebia o link de um colchão. Aqui se afirma o que o MODELO recebe
// (os filtros e a consulta de detalhe, com os valores que o servidor aceita) e
// o que o SERVIDOR recebe (os filtros intactos), nos dois provedores.

const resultadoDoCatalogoTipado = `{"results":[{"code":"SC-103","title":"Colchão Orthosono","category":"COLCHAO",` +
	`"sizeLabel":"SOLTEIRO","url":"https://loja.exemplo/produtos/sonhar-firme-ortopedico"}]}`

func TestTurnoOfereceOsFiltrosDoCatalogo_Aceitacao(t *testing.T) {
	roteiro := []string{
		chamarFerramentas(chamadaRoteirizada{Nome: "buscar_produtos",
			Args: `{"query":"box baú linho","categories":["CAMA_BOX"],"sizeLabel":"CASAL"}`}),
		"Vou confirmar o box baú casal com a equipe.",
	}
	casos := []struct {
		provedor string
		modelo   string
		montar   func(t *testing.T) (*suite, *gravadorDeChamadas)
	}{
		{"openai", "gpt-4o-mini", func(t *testing.T) (*suite, *gravadorDeChamadas) {
			s := novaSuite(t, comWhatsApp(), comCatalogoTipado(resultadoDoCatalogoTipado), comIA(roteiro...))
			return s, s.OpenAI
		}},
		{"deepseek", "deepseek-flash", func(t *testing.T) (*suite, *gravadorDeChamadas) {
			s := novaSuite(t, comWhatsApp(), comCatalogoTipado(resultadoDoCatalogoTipado),
				comIA("NÃO devia ser chamada"), comDeepSeek(roteiro...))
			s.Creds.valores[credencial.TipoDeepSeekKey] = "ds-da-conta"
			return s, s.DeepSeek
		}},
	}
	for _, c := range casos {
		t.Run(c.provedor, func(t *testing.T) {
			s, provedor := c.montar(t)
			conv := conversaDoCatalogo(t, s, c.modelo, "Tem box baú de linho casal?")

			if _, err := s.Srv.RodarTurnoAgente(context.Background(), s.ContaID, conv); err != nil {
				t.Fatalf("turno: %v", err)
			}
			pedidos := provedor.Em("/chat/completions")
			if len(pedidos) != 2 {
				t.Fatalf("voltas = %d, queria 2", len(pedidos))
			}

			// 1. O modelo recebeu os filtros do servidor — com a lista de valores —
			// e a consulta de detalhe; o papel do remetente não é dele.
			ferramentas := ferramentasDoPedido(t, pedidos[0].Corpo)
			busca := ferramentas["buscar_produtos"]
			for _, quero := range []string{`"CAMA_BOX"`, `"SUPER_KING"`, `"FIRME"`, `"priceMax"`, `"query"`} {
				if !strings.Contains(busca, quero) {
					t.Errorf("buscar_produtos sem %s nos parâmetros: %s", quero, busca)
				}
			}
			if strings.Contains(busca, "_senderRole") || strings.Contains(busca, `"consulta"`) {
				t.Errorf("buscar_produtos levou campo de controle ou o esquema genérico: %s", busca)
			}
			if det, ok := ferramentas["detalhes_do_produto"]; !ok || !strings.Contains(det, "codeOrSlug") {
				t.Errorf("detalhes_do_produto ausente ou sem o identificador do servidor: %q", det)
			}

			// 2. O servidor recebeu os filtros tipados intactos.
			chamada := chamadaAoCatalogo(t, s)
			queria := map[string]any{"query": "box baú linho", "categories": []any{"CAMA_BOX"}, "sizeLabel": "CASAL"}
			if chamada.Name != "search_products" || !reflect.DeepEqual(chamada.Arguments, queria) {
				t.Errorf("o catálogo recebeu %s %v, queria search_products %v", chamada.Name, chamada.Arguments, queria)
			}

			// 3. A volta leva o resultado com a regra de leitura dos itens.
			var nota string
			for _, m := range mensagensDoPedido(t, pedidos[1].Corpo) {
				if m.Role == "tool" {
					nota = m.Content
				}
			}
			if !strings.Contains(nota, "SC-103") || !strings.Contains(nota, "cada item acima traz os próprios atributos") {
				t.Errorf("a volta não levou o resultado com a regra de leitura:\n%s", nota)
			}
		})
	}
}

// A consulta de detalhe roda a ferramenta de detalhe DO SERVIDOR, com o
// identificador no nome que ele declarou.
func TestDetalheDoProdutoNoTurno_Aceitacao(t *testing.T) {
	s := novaSuite(t, comWhatsApp(), comCatalogoTipado(resultadoDoCatalogoTipado), comIA(
		chamarFerramentas(chamadaRoteirizada{Nome: "detalhes_do_produto", Args: `{"codeOrSlug":"SC-103"}`}),
		"O Orthosono é de espuma D33.",
	))
	conv := conversaDoCatalogo(t, s, "gpt-4o-mini", "O Orthosono tem em casal?")
	if _, err := s.Srv.RodarTurnoAgente(context.Background(), s.ContaID, conv); err != nil {
		t.Fatalf("turno: %v", err)
	}
	chamada := chamadaAoCatalogo(t, s)
	if chamada.Name != "get_product_details" || !reflect.DeepEqual(chamada.Arguments, map[string]any{"codeOrSlug": "SC-103"}) {
		t.Errorf("o catálogo recebeu %s %v, queria get_product_details {codeOrSlug:SC-103}", chamada.Name, chamada.Arguments)
	}
}

// Servidor fora do ar: o turno segue com a busca de sempre ({consulta}) e sem a
// consulta de detalhe, que não daria para anunciar — e o log diz por quê.
func TestCatalogoForaDoArMantemABuscaDeSempre_Aceitacao(t *testing.T) {
	s := novaSuite(t, comWhatsApp(), comCatalogoForaDoAr(), comIA("Oi! Já te ajudo."))
	conv := conversaDoCatalogo(t, s, "gpt-4o-mini", "Tem colchão casal?")
	if _, err := s.Srv.RodarTurnoAgente(context.Background(), s.ContaID, conv); err != nil {
		t.Fatalf("turno: %v", err)
	}
	ferramentas := ferramentasDoPedido(t, s.OpenAI.UmaEm(t, "/chat/completions").Corpo)
	if !strings.Contains(ferramentas["buscar_produtos"], `"consulta"`) {
		t.Errorf("buscar_produtos devia ficar com o esquema de sempre: %s", ferramentas["buscar_produtos"])
	}
	if _, ok := ferramentas["detalhes_do_produto"]; ok {
		t.Error("detalhes_do_produto oferecida sem o servidor ter se descrito")
	}
	if envio := s.WhatsApp.UmaEm(t, "/send/text").JSON(t); envio["text"] != "Oi! Já te ajudo." {
		t.Errorf("o lead recebeu %v", envio["text"])
	}
	if len(s.Log.Linhas("catálogo MCP não se descreveu")) == 0 {
		t.Error("a falha ao descrever o catálogo não foi para o log")
	}
}

// A descrição é guardada: dois turnos seguidos perguntam ao servidor o que
// ele aceita uma vez só — ela roda na montagem de todo turno, com o lead
// esperando.
func TestDescricaoDoCatalogoFicaGuardada_Aceitacao(t *testing.T) {
	s := novaSuite(t, comWhatsApp(), comCatalogoTipado(resultadoDoCatalogoTipado), comIA("Oi!"))
	conv := conversaDoCatalogo(t, s, "gpt-4o-mini", "oi")
	for i := 0; i < 2; i++ {
		if _, err := s.Srv.RodarTurnoAgente(context.Background(), s.ContaID, conv); err != nil {
			t.Fatalf("turno %d: %v", i+1, err)
		}
		mustExec(t, s.DB, `INSERT INTO messages (account_id, conversation_id, direction, author, type, body) VALUES ($1,$2,'in','lead','text','e aí?')`, s.ContaID, conv)
	}
	if n := len(s.MCP.Em("/tools/list")); n != 1 {
		t.Errorf("tools/list = %d em dois turnos, queria 1 (a descrição devia ficar guardada)", n)
	}
}

// conversaDoCatalogo semeia agente e conversa com a última fala do lead.
func conversaDoCatalogo(t *testing.T, s *suite, modelo, fala string) uuid.UUID {
	t.Helper()
	mustExec(t, s.DB, `INSERT INTO ai_agents (account_id, model, system_prompt) VALUES ($1,$2,'Você atende a loja.')`, s.ContaID, modelo)
	conv := uuid.New()
	mustExec(t, s.DB, `INSERT INTO conversations (id, account_id, name, phone) VALUES ($1,$2,'Karol','5583911220001')`, conv, s.ContaID)
	mustExec(t, s.DB, `INSERT INTO messages (account_id, conversation_id, direction, author, type, body) VALUES ($1,$2,'in','lead','text',$3)`,
		s.ContaID, conv, fala)
	return conv
}

// ferramentasDoPedido devolve, por nome, os parâmetros de cada ferramenta que
// saiu para o modelo (JSON cru, para o teste procurar trechos).
func ferramentasDoPedido(t *testing.T, corpo []byte) map[string]string {
	t.Helper()
	var c struct {
		Tools []struct {
			Function struct {
				Name       string          `json:"name"`
				Parameters json.RawMessage `json:"parameters"`
			} `json:"function"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(corpo, &c); err != nil {
		t.Fatalf("corpo do pedido ilegível: %v", err)
	}
	out := map[string]string{}
	for _, f := range c.Tools {
		out[f.Function.Name] = string(f.Function.Parameters)
	}
	return out
}

type chamadaMCP struct {
	Name      string         `json:"name"`
	Arguments map[string]any `json:"arguments"`
}

// chamadaAoCatalogo devolve a ÚNICA ferramenta chamada no servidor MCP.
func chamadaAoCatalogo(t *testing.T, s *suite) chamadaMCP {
	t.Helper()
	var c struct {
		Params chamadaMCP `json:"params"`
	}
	if err := json.Unmarshal(s.MCP.UmaEm(t, "/tools/call").Corpo, &c); err != nil {
		t.Fatalf("chamada ao catálogo ilegível: %v", err)
	}
	return c.Params
}
