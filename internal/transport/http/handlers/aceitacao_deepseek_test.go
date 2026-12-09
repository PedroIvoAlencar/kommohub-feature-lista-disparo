package handlers

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/agenciabs7/kommohub/api/gen"
	"github.com/agenciabs7/kommohub/internal/domain/agent"
	"github.com/agenciabs7/kommohub/internal/domain/conversation"
	"github.com/agenciabs7/kommohub/internal/domain/credencial"
)

// abridorQueFalha é a cifra que não abre: a chave existe e está corrompida.
type abridorQueFalha struct{}

func (abridorQueFalha) Abrir(string) (string, error)   { return "", errors.New("cifra corrompida") }
func (abridorQueFalha) Selar(c string) (string, error) { return c, nil }

// A conta que escolhe um modelo da DeepSeek, de ponta a ponta — e a que não
// escolhe, que não pode perceber diferença nenhuma.
//
// As duas suítes sobem os DOIS servidores (OpenAI e DeepSeek), cada um
// falando — e recusando — como o provedor de verdade. O que se afirma é para
// onde cada pedido SAIU: um provedor recebe, o outro fica em silêncio.

// contaNaDeepSeek semeia o agente num modelo da DeepSeek, com chave própria.
func contaNaDeepSeek(t *testing.T, s *suite) uuid.UUID {
	t.Helper()
	s.Creds.valores[credencial.TipoDeepSeekKey] = "ds-da-conta"
	mustExec(t, s.DB, `INSERT INTO ai_agents (account_id, model, system_prompt) VALUES ($1,'deepseek-flash','Você atende a loja.')`, s.ContaID)
	conv := uuid.New()
	mustExec(t, s.DB, `INSERT INTO conversations (id, account_id, name, phone) VALUES ($1,$2,'Marina','5583911200001')`, conv, s.ContaID)
	mustExec(t, s.DB, `INSERT INTO messages (account_id, conversation_id, direction, author, type, body)
		VALUES ($1,$2,'in','lead','text','quero comprar o colchão casal')`, s.ContaID, conv)
	return conv
}

func TestTurnoNaDeepSeek_Aceitacao(t *testing.T) {
	s := novaSuite(t, comWhatsApp(), comIA("NÃO devia ser chamada"), comDeepSeek("Temos o casal, Marina!"))
	conv := contaNaDeepSeek(t, s)

	if _, err := s.Srv.RodarTurnoAgente(context.Background(), s.ContaID, conv); err != nil {
		t.Fatalf("turno: %v", err)
	}
	pedido := s.DeepSeek.UmaEm(t, "/chat/completions")
	if pedido.Token != "Bearer ds-da-conta" {
		t.Errorf("Authorization = %q, queria a chave DeepSeek da conta", pedido.Token)
	}
	corpo := pedido.JSON(t)
	if corpo["model"] != "deepseek-flash" {
		t.Errorf("model = %v", corpo["model"])
	}
	if th, _ := corpo["thinking"].(map[string]any); th["type"] != "disabled" {
		t.Errorf("thinking = %v", corpo["thinking"])
	}
	s.OpenAI.NenhumaEm(t, "/chat/completions")
	envio := s.WhatsApp.UmaEm(t, "/send/text").JSON(t)
	if envio["text"] != "Temos o casal, Marina!" {
		t.Errorf("o lead recebeu %v", envio["text"])
	}
}

// A conta que ficou na OpenAI: mesma pilha, os dois servidores no ar, e a
// DeepSeek não ouve nada.
func TestTurnoNaOpenAIIntocado_Aceitacao(t *testing.T) {
	s := novaSuite(t, comWhatsApp(), comIA("Oi!"), comDeepSeek("NÃO devia ser chamada"))
	s.Creds.valores[credencial.TipoDeepSeekKey] = "ds-da-conta" // ter a chave não basta: é o modelo que decide
	mustExec(t, s.DB, `INSERT INTO ai_agents (account_id, model, system_prompt) VALUES ($1,'gpt-4o-mini','Você atende a loja.')`, s.ContaID)
	conv := uuid.New()
	mustExec(t, s.DB, `INSERT INTO conversations (id, account_id, name, phone) VALUES ($1,$2,'Lia','5583911200002')`, conv, s.ContaID)
	mustExec(t, s.DB, `INSERT INTO messages (account_id, conversation_id, direction, author, type, body)
		VALUES ($1,$2,'in','lead','text','oi')`, s.ContaID, conv)

	if _, err := s.Srv.RodarTurnoAgente(context.Background(), s.ContaID, conv); err != nil {
		t.Fatalf("turno: %v", err)
	}
	corpo := s.OpenAI.UmaEm(t, "/chat/completions").JSON(t)
	if corpo["prompt_cache_key"] != "conta-"+s.ContaID.String() {
		t.Errorf("prompt_cache_key = %v — o cache da conta da OpenAI se perdeu", corpo["prompt_cache_key"])
	}
	if s.DeepSeek.Total() != 0 {
		t.Errorf("a DeepSeek foi chamada numa conta da OpenAI: %s", s.DeepSeek.resumo())
	}
}

// O laço de ferramentas pela DeepSeek: a volta com o resultado passa pelas
// regras do servidor (content presente, raciocínio desligado).
func TestLacoDeFerramentasNaDeepSeek_Aceitacao(t *testing.T) {
	s := novaSuite(t, comWhatsApp(), comCatalogoMCP(catalogoDaSonhar), comDeepSeek(
		chamarFerramentas(chamadaRoteirizada{Nome: "buscar_produtos", Args: `{"consulta":"colchão casal"}`}),
		"O casal sai por R$ 1.599!",
	))
	conv := contaNaDeepSeek(t, s)

	resposta, err := s.Srv.RodarTurnoAgente(context.Background(), s.ContaID, conv)
	if err != nil {
		t.Fatalf("turno: %v", err)
	}
	if resposta != "O casal sai por R$ 1.599!" {
		t.Errorf("resposta = %q", resposta)
	}
	pedidos := s.DeepSeek.Em("/chat/completions")
	if len(pedidos) != 2 {
		t.Fatalf("voltas = %d, queria 2", len(pedidos))
	}
	if !strings.Contains(string(pedidos[1].Corpo), `"role":"tool"`) || !strings.Contains(string(pedidos[1].Corpo), "SC-101") {
		t.Errorf("a segunda volta não levou o resultado do catálogo: %s", pedidos[1].Corpo)
	}
}

func TestChaveDaDeepSeek(t *testing.T) {
	t.Run("sem chave nenhuma: o turno não sai e diz qual chave falta", func(t *testing.T) {
		ctx := context.Background()
		s := novaSuite(t, comWhatsApp(), comIA(), comDeepSeek())
		conv := contaNaDeepSeek(t, s)
		delete(s.Creds.valores, credencial.TipoDeepSeekKey)
		_, err := s.Srv.RodarTurnoAgente(ctx, s.ContaID, conv)
		if !errors.Is(err, agent.ErrSemChave) || !errors.Is(err, agent.ErrSemChaveDeepSeek) {
			t.Errorf("erro = %v, queria a falta da chave da DeepSeek", err)
		}
		if s.DeepSeek.Total()+len(s.OpenAI.Em("/chat/completions")) != 0 {
			t.Error("sem chave da DeepSeek, nenhum provedor podia ser chamado — muito menos a OpenAI no lugar")
		}
	})

	t.Run("sem chave da conta: a da plataforma atende", func(t *testing.T) {
		ctx := context.Background()
		s := novaSuite(t, comWhatsApp(), comIA(), comDeepSeek("Oi!"))
		conv := contaNaDeepSeek(t, s)
		delete(s.Creds.valores, credencial.TipoDeepSeekKey)
		s.Srv.chaveDeepSeekDaPlataforma = "ds-da-plataforma"
		if _, err := s.Srv.RodarTurnoAgente(ctx, s.ContaID, conv); err != nil {
			t.Fatalf("turno: %v", err)
		}
		if tok := s.DeepSeek.UmaEm(t, "/chat/completions").Token; tok != "Bearer ds-da-plataforma" {
			t.Errorf("Authorization = %q, queria a da plataforma", tok)
		}
	})

	t.Run("chave da conta que não decifra não cai na da plataforma", func(t *testing.T) {
		ctx := context.Background()
		s := novaSuite(t)
		srv := NovoServidor(Deps{Pool: s.DB, Log: s.Srv.log, ChaveDeepSeekPlataforma: "ds-da-plataforma",
			Credenciais: credencial.NovoServico(&credenciaisEmMemoria{valores: map[credencial.Tipo]string{
				credencial.TipoDeepSeekKey: "cifra-corrompida",
			}}, abridorQueFalha{})})
		if _, _, err := srv.chaveDeepSeek(ctx, s.ContaID); err == nil || errors.Is(err, agent.ErrSemChave) {
			t.Errorf("erro = %v, queria a falha de decifra — nunca a chave da plataforma", err)
		}
	})
}

// A mensagem com IA das automações fala com o mesmo provedor do turno.
func TestMensagemIANaDeepSeek_Aceitacao(t *testing.T) {
	s := novaSuite(t, comWhatsApp(), comIA(), comDeepSeek("Oi Marina, ainda te ajudo com o casal?"))
	conv := contaNaDeepSeek(t, s)
	acao := acaoDoContrato(t, map[string]any{"type": "enviar_mensagem_ia", "instruction": "Retome a conversa."})

	if res, ok := s.Srv.executarAcao(context.Background(), s.ContaID, buscarConv(t, s.DB, conv), nil, acao); !ok {
		t.Fatalf("a mensagem devia sair; veio %q", res)
	}
	corpo := s.DeepSeek.UmaEm(t, "/chat/completions").JSON(t)
	if _, temTools := corpo["tools"]; temTools {
		t.Error("a mensagem da automação não oferece ferramentas")
	}
	s.OpenAI.NenhumaEm(t, "/chat/completions")
	esvaziarFila(t, s, quintaDezHoras)
	s.WhatsApp.UmaEm(t, "/send/text")
}

// Resumo e intenção: o modelo pequeno do provedor da conta — e a intenção
// continua com os cinco tokens de SIM/NAO (que só funcionam com o raciocínio
// desligado).
func TestResumoEIntencaoNaDeepSeek_Aceitacao(t *testing.T) {
	s := novaSuite(t, comIA(), comDeepSeek(
		`{"intent":"comprar colchão casal","objections":[],"next_steps":["enviar proposta"],"sentiment":"pos","audit_status":"ok","audit_notes":[]}`,
		"SIM",
	))
	conv := contaNaDeepSeek(t, s)
	// O agente no modelo GRANDE: é o que prova que o resumo e a intenção vão
	// para o pequeno por tarefa, e não herdam o do agente.
	mustExec(t, s.DB, `UPDATE ai_agents SET model='deepseek-v4-pro' WHERE account_id=$1`, s.ContaID)
	ctx := context.Background()

	if _, err := s.Srv.GerarResumo(ctx, s.ContaID, conv); err != nil {
		t.Fatalf("resumo: %v", err)
	}
	mustExec(t, s.DB, `INSERT INTO automation_rules (account_id, name, trigger_type, trigger_desc, conditions, actions)
		VALUES ($1,'quer comprar','mensagem_recebida','{"trigger_type":"mensagem_recebida"}',
		'[{"field":"intencao","operator":"eq","value":"fechamento"}]','[{"type":"toggle_agente","enabled":false}]')`, s.ContaID)
	if n, err := s.Srv.AvaliarAutomacoes(ctx, s.ContaID, gen.TriggerTypeMensagemRecebida,
		buscarConv(t, s.DB, conv), contextoAutomacao{Mensagem: "fechado, vou levar"}); err != nil || n != 1 {
		t.Fatalf("intenção: disparos=%d err=%v", n, err)
	}

	pedidos := s.DeepSeek.Em("/chat/completions")
	if len(pedidos) != 2 {
		t.Fatalf("pedidos à DeepSeek = %d, queria 2 (resumo e intenção)", len(pedidos))
	}
	for _, p := range pedidos {
		if m := p.JSON(t)["model"]; m != modeloDeTarefasDeepSeek {
			t.Errorf("model = %v, queria o pequeno da DeepSeek (%s)", m, modeloDeTarefasDeepSeek)
		}
	}
	if mt := pedidos[1].JSON(t)["max_tokens"]; mt != float64(tetoDeTokensDaIntencao) {
		t.Errorf("max_tokens da intenção = %v", mt)
	}
	s.OpenAI.NenhumaEm(t, "/chat/completions")
}

// A ficha: o modelo de extração da DeepSeek, e o campo gravado.
func TestFichaNaDeepSeek_Aceitacao(t *testing.T) {
	campo := uuid.New()
	s := novaSuite(t, comIA(), comDeepSeek(`{"campos":{"`+campo.String()+`":{"valor":"casal","trecho":"quero comprar o colchão casal"}}}`))
	conv := contaNaDeepSeek(t, s)
	mustExec(t, s.DB, `INSERT INTO custom_fields (id, account_id, entity, name, field_type, ai_fill_enabled, sort)
		VALUES ($1,$2,'lead','Tamanho','text',true,1)`, campo, s.ContaID)

	if res, ok := s.Srv.reavaliarFicha(context.Background(), s.ContaID, buscarConv(t, s.DB, conv), nil, false); !ok {
		t.Fatalf("reavaliação: %q", res)
	}
	if m := s.DeepSeek.UmaEm(t, "/chat/completions").JSON(t)["model"]; m != modeloDeExtracaoDeepSeek {
		t.Errorf("model = %v, queria o de extração da DeepSeek (%s)", m, modeloDeExtracaoDeepSeek)
	}
	var valor string
	if err := s.DB.QueryRow(context.Background(), `SELECT value FROM custom_field_values WHERE conversation_id=$1 AND field_id=$2`,
		conv, campo).Scan(&valor); err != nil || valor != "casal" {
		t.Errorf("campo gravado = %q (err %v)", valor, err)
	}
	s.OpenAI.NenhumaEm(t, "/chat/completions")
}

// O áudio continua na OpenAI: a DeepSeek não transcreve.
func TestTranscricaoContinuaNaOpenAI(t *testing.T) {
	s := novaSuite(t, comIA(), comDeepSeek())
	conv := contaNaDeepSeek(t, s)
	texto := s.Srv.transcrever(context.Background(), s.ContaID, buscarConv(t, s.DB, conv), conversation.EventoEntrada{MidiaID: "midia-de-teste"}, oggDeTeste(2), "audio/ogg")
	if texto != "transcrição de teste" {
		t.Errorf("transcrição = %q", texto)
	}
	s.OpenAI.UmaEm(t, "/audio/transcriptions")
	if s.DeepSeek.Total() != 0 {
		t.Errorf("a DeepSeek recebeu o áudio: %s", s.DeepSeek.resumo())
	}
}
