package handlers

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/agenciabs7/kommohub/internal/domain/credencial"
)

// O lead que já recebeu o link pergunta de novo sobre o item — o caso da
// conversa de teste da Sonhar em 23/09: o link do Orthosono às 12:26:32,
// "Ele é de molas?", e o mesmo link de novo às 12:27:08.
//
// Com a consulta obrigatória (o padrão), o catálogo volta em TODO turno com a
// página do item. O que se afirma é o que chegou ao modelo na volta em que ele
// escreve a resposta: a última palavra (o contexto final) lista o que o lead
// já recebeu — de quem quer que tenha saído — e a nota do catálogo não manda
// mais escrever o link sem ressalva. Nos dois provedores: a correção não pode
// depender de qual modelo a conta escolheu.

const catalogoComLink = `{"results":[{"sku":"OR-26","nome":"Colchão Orthosono solteiro","preco":1290.0,` +
	`"url":"https://loja.exemplo/produtos/orthosono"}]}`

func TestLinkJaEnviadoChegaAoModeloComARegra_Aceitacao(t *testing.T) {
	roteiro := []string{
		chamarFerramentas(chamadaRoteirizada{Nome: "buscar_produtos", Args: `{"consulta":"Orthosono molas"}`}),
		"Não, ele é de espuma D33.",
	}
	casos := []struct {
		provedor string
		montar   func(t *testing.T) (*suite, *gravadorDeChamadas)
		modelo   string
	}{
		{"openai", func(t *testing.T) (*suite, *gravadorDeChamadas) {
			s := novaSuite(t, comWhatsApp(), comCatalogoMCP(catalogoComLink), comIA(roteiro...))
			return s, s.OpenAI
		}, "gpt-4o-mini"},
		{"deepseek", func(t *testing.T) (*suite, *gravadorDeChamadas) {
			s := novaSuite(t, comWhatsApp(), comCatalogoMCP(catalogoComLink),
				comIA("NÃO devia ser chamada"), comDeepSeek(roteiro...))
			s.Creds.valores[credencial.TipoDeepSeekKey] = "ds-da-conta"
			return s, s.DeepSeek
		}, "deepseek-flash"},
	}
	for _, c := range casos {
		t.Run(c.provedor, func(t *testing.T) {
			s, provedor := c.montar(t)
			mustExec(t, s.DB, `INSERT INTO ai_agents (account_id, model, system_prompt) VALUES ($1,$2,'Você atende a loja.')`, s.ContaID, c.modelo)
			conv := uuid.New()
			mustExec(t, s.DB, `INSERT INTO conversations (id, account_id, name, phone) VALUES ($1,$2,'Karol','5583911210001')`, conv, s.ContaID)
			mustExec(t, s.DB, `INSERT INTO messages (account_id, conversation_id, direction, author, type, body, created_at) VALUES
				($1,$2,'in','lead','text','Procuro colchão firme', now() - interval '5 minutes'),
				($1,$2,'out','ai','text','Link e detalhes: https://loja.exemplo/produtos/orthosono Quer que eu te conte mais?', now() - interval '4 minutes'),
				($1,$2,'out','human','text','E o box que combina: www.loja.exemplo/box', now() - interval '3 minutes'),
				($1,$2,'in','lead','text','vi este no insta https://instagram.com/p/xyz', now() - interval '2 minutes'),
				($1,$2,'in','lead','text','Ele é de molas?', now() - interval '1 minute')`, s.ContaID, conv)

			if _, err := s.Srv.RodarTurnoAgente(context.Background(), s.ContaID, conv); err != nil {
				t.Fatalf("turno: %v", err)
			}
			pedidos := provedor.Em("/chat/completions")
			if len(pedidos) != 2 {
				t.Fatalf("voltas = %d, queria 2 (consulta forçada, depois a resposta)", len(pedidos))
			}
			msgs := mensagensDoPedido(t, pedidos[1].Corpo)

			ultima := msgs[len(msgs)-1]
			if ultima.Role != "system" {
				t.Fatalf("a última mensagem é %q; o contexto final tem de ser a última palavra", ultima.Role)
			}
			for _, quero := range []string{
				"https://loja.exemplo/produtos/orthosono", // da IA
				"www.loja.exemplo/box",                    // do atendente: o lead recebeu igual
				"Não mande nenhum deles de novo",
			} {
				if !strings.Contains(ultima.Content, quero) {
					t.Errorf("o contexto final não traz %q:\n%s", quero, ultima.Content)
				}
			}
			if strings.Contains(ultima.Content, "instagram.com") {
				t.Errorf("o link que o PRÓPRIO lead mandou entrou como recebido:\n%s", ultima.Content)
			}

			var nota string
			for _, m := range msgs {
				if m.Role == "tool" {
					nota = m.Content
				}
			}
			if !strings.Contains(nota, "OR-26") || !strings.Contains(nota, "ainda NÃO recebeu") {
				t.Errorf("a volta não levou o catálogo com a nota nova:\n%s", nota)
			}
			if strings.Contains(nota, "ESCREVA O LINK DELE") {
				t.Errorf("a nota do catálogo ainda manda escrever o link sem ressalva:\n%s", nota)
			}
		})
	}
}

type mensagemDoPedido struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

func mensagensDoPedido(t *testing.T, corpo []byte) []mensagemDoPedido {
	t.Helper()
	var c struct {
		Messages []mensagemDoPedido `json:"messages"`
	}
	if err := json.Unmarshal(corpo, &c); err != nil {
		t.Fatalf("corpo do pedido ilegível: %v", err)
	}
	return c.Messages
}

// A repetição que escapar da regra vira linha de log — a medida de quanto o
// contexto funciona, por conta, provedor e modelo. E SÓ log: a resposta chega
// ao lead como o modelo escreveu (cortar o link deixaria "Link e detalhes: "
// pendurado). Link novo não é repetição e não gera linha.
func TestRespostaQueRepeteLinkFicaNoLog_Aceitacao(t *testing.T) {
	const aviso = "resposta repetiu link que o lead já recebeu"
	casos := []struct {
		nome, resposta string
		loga           bool
	}{
		{"repete", "Não, é de espuma. Link: https://loja.exemplo/produtos/orthosono", true},
		{"link novo", "O casal é outro: https://loja.exemplo/produtos/orthosono-casal", false},
	}
	for _, c := range casos {
		t.Run(c.nome, func(t *testing.T) {
			s := novaSuite(t, comWhatsApp(), comCatalogoMCP(catalogoComLink), comIA(
				chamarFerramentas(chamadaRoteirizada{Nome: "buscar_produtos", Args: `{"consulta":"Orthosono"}`}),
				c.resposta,
			))
			mustExec(t, s.DB, `INSERT INTO ai_agents (account_id, model, system_prompt) VALUES ($1,'gpt-4o-mini','Você atende a loja.')`, s.ContaID)
			conv := uuid.New()
			mustExec(t, s.DB, `INSERT INTO conversations (id, account_id, name, phone) VALUES ($1,$2,'Karol','5583911210002')`, conv, s.ContaID)
			mustExec(t, s.DB, `INSERT INTO messages (account_id, conversation_id, direction, author, type, body, created_at) VALUES
				($1,$2,'out','ai','text','Link e detalhes: https://loja.exemplo/produtos/orthosono', now() - interval '2 minutes'),
				($1,$2,'in','lead','text','Ele é de molas?', now() - interval '1 minute')`, s.ContaID, conv)

			if _, err := s.Srv.RodarTurnoAgente(context.Background(), s.ContaID, conv); err != nil {
				t.Fatalf("turno: %v", err)
			}
			linhas := s.Log.Linhas(aviso)
			if c.loga && (len(linhas) != 1 || !strings.Contains(linhas[0], "loja.exemplo/produtos/orthosono") ||
				!strings.Contains(linhas[0], "tarefa=turno") || !strings.Contains(linhas[0], "modelo=gpt-4o-mini")) {
				t.Errorf("queria uma linha de aviso com o link, a tarefa e o modelo; veio %q", linhas)
			}
			if !c.loga && len(linhas) != 0 {
				t.Errorf("link novo acusado de repetição: %q", linhas)
			}
			if envio := s.WhatsApp.UmaEm(t, "/send/text").JSON(t); envio["text"] != c.resposta {
				t.Errorf("a resposta foi mexida antes de chegar ao lead: %q", envio["text"])
			}
		})
	}
}

// A mensagem de IA das automações lê o mesmo histórico do turno e repetiria o
// link do mesmo jeito: o contexto dela traz o mesmo bloco, e a instrução do
// operador continua sendo a última coisa que o modelo lê.
func TestMensagemIASabeOsLinksQueOLeadJaRecebeu_Aceitacao(t *testing.T) {
	s := novaSuite(t, comWhatsApp(), comIA("Oi Karol! Conseguiu ver o colchão? https://loja.exemplo/produtos/orthosono"))
	ctx := context.Background()
	mustExec(t, s.DB, `INSERT INTO ai_agents (account_id, model, system_prompt) VALUES ($1,'gpt-4o-mini','Você atende a loja.')`, s.ContaID)
	conv := uuid.New()
	mustExec(t, s.DB, `INSERT INTO conversations (id, account_id, name, phone) VALUES ($1,$2,'Karol','5583911210003')`, conv, s.ContaID)
	mustExec(t, s.DB, `INSERT INTO messages (account_id, conversation_id, direction, author, type, body, created_at) VALUES
		($1,$2,'in','lead','text','procuro colchão firme', now() - interval '2 hours'),
		($1,$2,'out','ai','text','Link e detalhes: https://loja.exemplo/produtos/orthosono', now() - interval '1 hour')`, s.ContaID, conv)

	acao := acaoDoContrato(t, map[string]any{"type": "enviar_mensagem_ia", "instruction": "Retome a conversa sem cobrar."})
	if res, ok := s.Srv.executarAcao(ctx, s.ContaID, buscarConv(t, s.DB, conv), nil, acao); !ok {
		t.Fatalf("a mensagem da IA devia sair; veio %q", res)
	}

	msgs := mensagensDoPedido(t, s.OpenAI.UmaEm(t, "/chat/completions").Corpo)
	final := msgs[len(msgs)-1].Content
	if !strings.Contains(final, "JÁ recebeu estes links") || !strings.Contains(final, "https://loja.exemplo/produtos/orthosono") {
		t.Errorf("o contexto da mensagem da automação não traz o link já enviado:\n%s", final)
	}
	if !strings.HasSuffix(final, "Instrução desta mensagem: Retome a conversa sem cobrar.") {
		t.Errorf("a instrução do operador tem de ser a última coisa que o modelo lê:\n%s", final)
	}
	if linhas := s.Log.Linhas("resposta repetiu link que o lead já recebeu"); len(linhas) != 1 ||
		!strings.Contains(linhas[0], "tarefa=automacao_enviar_mensagem_ia") {
		t.Errorf("a repetição na mensagem da automação devia ir para o log; veio %q", linhas)
	}
}
