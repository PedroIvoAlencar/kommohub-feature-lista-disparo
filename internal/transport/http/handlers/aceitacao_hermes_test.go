package handlers

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/agenciabs7/kommohub/api/gen"
	"github.com/agenciabs7/kommohub/internal/domain/conversation"
	"github.com/agenciabs7/kommohub/internal/domain/credencial"
)

// O Hermes (os modelos da ZielHub no LiteLLM) como terceiro provedor, ligado
// pela página de integrações: o card, a chave da conta, o seletor de modelos,
// o turno e as tarefas internas indo para o Hermes — nunca para a OpenAI.

func (s *suite) contaPath(resto string) string {
	return "/accounts/" + s.ContaID.String() + resto
}

func (s *suite) estadoDoHermes() gen.HermesSettings {
	s.T.Helper()
	st, corpo := s.fazerJSON(http.MethodGet, s.contaPath("/integrations/hermes/settings"), nil)
	if st != http.StatusOK {
		s.T.Fatalf("estado do Hermes = %d %s", st, corpo)
	}
	var e gen.HermesSettings
	_ = json.Unmarshal(corpo, &e)
	return e
}

func (s *suite) modelosDoSeletor() []string {
	s.T.Helper()
	st, corpo := s.fazerJSON(http.MethodGet, s.contaPath("/agent/models"), nil)
	if st != http.StatusOK {
		s.T.Fatalf("modelos = %d %s", st, corpo)
	}
	var r gen.AgentModelsResponse
	_ = json.Unmarshal(corpo, &r)
	ids := make([]string, 0, len(r.Models))
	for _, m := range r.Models {
		ids = append(ids, m.ID)
	}
	return ids
}

func (s *suite) trocarModelo(modelo string) (int, string) {
	s.T.Helper()
	st, corpo := s.fazerJSON(http.MethodPatch, s.contaPath("/agent"), map[string]any{"model": modelo})
	return st, string(corpo)
}

func TestHermes_LigarChaveEModeloPelaPaginaDeIntegracoes(t *testing.T) {
	s := novaSuite(t, comHTTP(), comIA(), comHermes())
	mustExec(t, s.DB, `INSERT INTO ai_agents (account_id, model, system_prompt) VALUES ($1,'gpt-4o-mini','Você atende.')`, s.ContaID)

	// O card aparece porque a instalação tem o Hermes; desligado na conta.
	st, corpo := s.fazerJSON(http.MethodGet, s.contaPath("/integrations"), nil)
	var catalogo []gen.Integration
	_ = json.Unmarshal(corpo, &catalogo)
	i := slices.IndexFunc(catalogo, func(i gen.Integration) bool { return i.Slug == "hermes" })
	if st != http.StatusOK || i < 0 || catalogo[i].Enabled || catalogo[i].Capabilities.AiModels == nil || !*catalogo[i].Capabilities.AiModels {
		t.Fatalf("catálogo = %d %s", st, corpo)
	}

	// Desligado: nenhum modelo do Hermes no seletor, e escolher um é 409.
	if slices.ContainsFunc(s.modelosDoSeletor(), func(m string) bool { return strings.HasPrefix(m, "hermes/") }) {
		t.Errorf("modelos do Hermes no seletor com a integração desligada")
	}
	if st, corpo := s.trocarModelo("hermes/qwen3.6-35b"); st != http.StatusConflict || !strings.Contains(corpo, "hermes_not_enabled") {
		t.Errorf("modelo do Hermes sem ligar = %d %s", st, corpo)
	}

	if st, corpo := s.fazerJSON(http.MethodPost, s.contaPath("/integrations/hermes"), nil); st != http.StatusOK {
		t.Fatalf("ligar o Hermes = %d %s", st, corpo)
	}
	if e := s.estadoDoHermes(); !e.Available || !e.Enabled || e.KeySource != gen.HermesKeySourceNone {
		t.Errorf("estado depois de ligar = %+v", e)
	}
	// Ligado mas sem chave nenhuma: 409 com o caminho.
	if st, corpo := s.trocarModelo("hermes/qwen3.6-35b"); st != http.StatusConflict || !strings.Contains(corpo, "hermes_key_missing") {
		t.Errorf("modelo do Hermes sem chave = %d %s", st, corpo)
	}

	st, corpo = s.fazerJSON(http.MethodPut, s.contaPath("/integrations/hermes/settings"), map[string]any{"key": "sk-virtual-da-conta-1234"})
	var e gen.HermesSettings
	_ = json.Unmarshal(corpo, &e)
	if st != http.StatusOK || e.KeySource != gen.HermesKeySourceAccount || e.KeyHint == nil || strings.Contains(string(corpo), "sk-virtual-da-conta") {
		t.Fatalf("gravar a chave = %d %s", st, corpo)
	}

	// Os modelos de conversa do LiteLLM entram no seletor, com o prefixo; o de
	// embedding fica de fora.
	modelos := s.modelosDoSeletor()
	if !slices.Contains(modelos, "hermes/qwen3.6-35b") || !slices.Contains(modelos, "hermes/qwen-rapido") ||
		slices.ContainsFunc(modelos, func(m string) bool { return strings.Contains(m, "embedding") }) {
		t.Errorf("modelos = %v", modelos)
	}
	if r := s.Hermes.UmaEm(t, "/models"); r.Token != "Bearer sk-virtual-da-conta-1234" {
		t.Errorf("a lista foi pedida com %q", r.Token)
	}
	if st, corpo := s.trocarModelo("hermes/qwen3.6-35b"); st != http.StatusOK {
		t.Fatalf("escolher o modelo do Hermes = %d %s", st, corpo)
	}

	// Com o agente no Hermes, nem a integração sai nem a chave (a instalação
	// não tem uma): o agente ficaria mudo.
	if st, corpo := s.fazerJSON(http.MethodDelete, s.contaPath("/integrations/hermes"), nil); st != http.StatusConflict ||
		!strings.Contains(string(corpo), "hermes_in_use") {
		t.Errorf("desligar com o agente no Hermes = %d %s", st, corpo)
	}
	if st, corpo := s.fazerJSON(http.MethodPut, s.contaPath("/integrations/hermes/settings"), map[string]any{"key": ""}); st != http.StatusConflict ||
		!strings.Contains(string(corpo), "hermes_key_in_use") {
		t.Errorf("remover a chave com o agente no Hermes = %d %s", st, corpo)
	}

	// De volta à OpenAI, desligar pode.
	if st, corpo := s.trocarModelo("gpt-4o-mini"); st != http.StatusOK {
		t.Fatalf("voltar para a OpenAI = %d %s", st, corpo)
	}
	if st, corpo := s.fazerJSON(http.MethodDelete, s.contaPath("/integrations/hermes"), nil); st != http.StatusNoContent {
		t.Errorf("desligar = %d %s", st, corpo)
	}
}

// contaNoHermes semeia a conta com o Hermes ligado, chave própria e o agente
// num modelo do Hermes, mais uma conversa com uma fala do lead.
func contaNoHermes(t *testing.T, s *suite) uuid.UUID {
	t.Helper()
	s.Creds.valores[credencial.TipoHermesKey] = "sk-virtual-da-conta"
	mustExec(t, s.DB, `INSERT INTO integracoes_ativas (account_id, integracao) VALUES ($1,'hermes')`, s.ContaID)
	mustExec(t, s.DB, `INSERT INTO ai_agents (account_id, model, system_prompt) VALUES ($1,'hermes/qwen3.6-35b','Você atende a loja.')`, s.ContaID)
	conv := uuid.New()
	mustExec(t, s.DB, `INSERT INTO conversations (id, account_id, name, phone) VALUES ($1,$2,'Marina','5583911200009')`, conv, s.ContaID)
	mustExec(t, s.DB, `INSERT INTO messages (account_id, conversation_id, direction, author, type, body)
		VALUES ($1,$2,'in','lead','text','quero comprar o colchão casal')`, s.ContaID, conv)
	return conv
}

func TestHermes_RespostaCortadaNoTetoNaoChegaAoLead(t *testing.T) {
	// 27/10: o Qwen disparou até o teto e o lead da Sonhar recebeu o texto
	// cortado. Resposta pela metade não sai.
	s := novaSuite(t, comWhatsApp(), comHermes(prefixoDeCorte+"Okay, the user wants a mattress. Let me think about the"))
	conv := contaNoHermes(t, s)

	_, err := s.Srv.RodarTurnoAgente(context.Background(), s.ContaID, conv)
	if err == nil || !strings.Contains(err.Error(), "sem terminar a resposta") {
		t.Fatalf("err = %v; o turno com resposta cortada tem de falhar", err)
	}
	s.WhatsApp.NenhumaEm(t, "/send/text")
}

func TestHermes_AudioTranscritoNoWhisperDaZielHub(t *testing.T) {
	// 27/10: a Sonhar, no Hermes e sem chave da OpenAI, recebia todo áudio de
	// lead sem texto.
	transcrever := func(s *suite, conv uuid.UUID) string {
		return s.Srv.transcrever(context.Background(), s.ContaID, buscarConv(t, s.DB, conv),
			conversation.EventoEntrada{MidiaID: "midia-de-teste"}, oggDeTeste(2), "audio/ogg")
	}

	t.Run("conta no Hermes transcreve nele", func(t *testing.T) {
		s := novaSuite(t, comIA(), comHermes())
		conv := contaNoHermes(t, s)
		if texto := transcrever(s, conv); texto != "transcrição do Hermes" {
			t.Errorf("transcrição = %q", texto)
		}
		pedido := s.Hermes.UmaEm(t, "/audio/transcriptions")
		if pedido.Token != "Bearer sk-virtual-da-conta" || !strings.Contains(string(pedido.Corpo), "whisper-1") {
			t.Errorf("pedido ao Whisper: token %q, corpo sem whisper-1", pedido.Token)
		}
		s.OpenAI.NenhumaEm(t, "/audio/transcriptions")
	})

	t.Run("Hermes recusa e a OpenAI transcreve", func(t *testing.T) {
		s := novaSuite(t, comIA(), comHermes())
		conv := contaNoHermes(t, s)
		s.Creds.valores[credencial.TipoHermesKey] = "sk-sem-whisper"
		if texto := transcrever(s, conv); texto != "transcrição de teste" {
			t.Errorf("transcrição = %q; a OpenAI é a reserva", texto)
		}
		s.Hermes.UmaEm(t, "/audio/transcriptions")
		s.OpenAI.UmaEm(t, "/audio/transcriptions")
	})

	t.Run("conta fora do Hermes fica na OpenAI", func(t *testing.T) {
		s := novaSuite(t, comIA(), comHermes())
		conv := uuid.New()
		mustExec(t, s.DB, `INSERT INTO conversations (id, account_id, name, phone) VALUES ($1,$2,'Marina','5583911200009')`, conv, s.ContaID)
		if texto := transcrever(s, conv); texto != "transcrição de teste" {
			t.Errorf("transcrição = %q", texto)
		}
		s.Hermes.NenhumaEm(t, "/audio/transcriptions")
	})
}

func TestHermes_MarcaDoHistoricoNaoChegaAoLead(t *testing.T) {
	// 27/10: o Qwen da Sonhar copiou a fala da equipe que estava no histórico
	// e o lead recebeu "[atendente] [enviamos um áudio]".
	t.Run("só marca não sai", func(t *testing.T) {
		s := novaSuite(t, comWhatsApp(), comHermes("[atendente] [enviamos um áudio]"))
		conv := contaNoHermes(t, s)
		if _, err := s.Srv.RodarTurnoAgente(context.Background(), s.ContaID, conv); err != nil {
			t.Fatalf("turno: %v", err)
		}
		s.WhatsApp.NenhumaEm(t, "/send/text")
		contexto := s.Hermes.UmaEm(t, "/chat/completions").JSON(t)["messages"].([]any)
		if ultima, _ := contexto[len(contexto)-1].(map[string]any)["content"].(string); !strings.Contains(ultima, "Nunca escreva uma delas") {
			t.Errorf("o modelo não foi avisado das marcas: %q", ultima)
		}
	})
	t.Run("marca na frente sai, a resposta fica", func(t *testing.T) {
		s := novaSuite(t, comWhatsApp(), comHermes("[atendente] Temos o casal, Marina!"))
		conv := contaNoHermes(t, s)
		if _, err := s.Srv.RodarTurnoAgente(context.Background(), s.ContaID, conv); err != nil {
			t.Fatalf("turno: %v", err)
		}
		if envio := s.WhatsApp.UmaEm(t, "/send/text").JSON(t); envio["text"] != "Temos o casal, Marina!" {
			t.Errorf("o lead recebeu %q", envio["text"])
		}
	})
}

func TestHermes_TurnoETarefasInternasNuncaVaoParaAOpenAI(t *testing.T) {
	s := novaSuite(t, comWhatsApp(), comIA("NÃO devia ser chamada"), comHermes("Temos o casal, Marina!", "resumo da conversa"))
	s.Srv.modeloRapidoHermes = "qwen-rapido"
	conv := contaNoHermes(t, s)
	ctx := context.Background()

	if _, err := s.Srv.RodarTurnoAgente(ctx, s.ContaID, conv); err != nil {
		t.Fatalf("turno: %v", err)
	}
	pedido := s.Hermes.UmaEm(t, "/chat/completions")
	if pedido.Token != "Bearer sk-virtual-da-conta" {
		t.Errorf("Authorization = %q, queria a chave do Hermes da conta", pedido.Token)
	}
	corpo := pedido.JSON(t)
	if corpo["model"] != "qwen3.6-35b" {
		t.Errorf("model = %v; o LiteLLM conhece o apelido sem o prefixo", corpo["model"])
	}
	// O agente semeado não tem teto (0). Na GPU compartilhada, o turno vai
	// com teto e sem pensamento mesmo assim — sem isso, segurou a fila de
	// todo mundo por sete minutos em 27/10.
	if teto, _ := corpo["max_tokens"].(float64); teto <= 0 || corpo["reasoning_effort"] != "none" {
		t.Errorf("turno sem teto ou pensando: max_tokens=%v reasoning_effort=%v", corpo["max_tokens"], corpo["reasoning_effort"])
	}
	envio := s.WhatsApp.UmaEm(t, "/send/text").JSON(t)
	if envio["text"] != "Temos o casal, Marina!" {
		t.Errorf("o lead recebeu %q — o raciocínio do Qwen não pode chegar a ele", envio["text"])
	}

	// O resumo (tarefa mecânica) vai para o modelo rápido do Hermes — e não
	// para a OpenAI, que o "não é DeepSeek" mandaria.
	rota, err := s.Srv.rotaDaConta(ctx, s.ContaID, tarefaMecanica)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Srv.chatDireto(ctx, rota, 0.3, 200, []chatMsg{{Role: "system", Content: "Resuma."}, {Role: "user", Content: "conversa"}}); err != nil {
		t.Fatalf("chat direto: %v", err)
	}
	chamadas := s.Hermes.Em("/chat/completions")
	if len(chamadas) != 2 || chamadas[1].JSON(t)["model"] != "qwen-rapido" {
		t.Errorf("tarefa interna no Hermes = %d chamadas", len(chamadas))
	}
	s.OpenAI.NenhumaEm(t, "/chat/completions")
}

func TestHermes_TestarDizSeOModeloChamaFerramentas(t *testing.T) {
	t.Run("chama", func(t *testing.T) {
		s := novaSuite(t, comHTTP(), comHermes(chamarFerramentas(chamadaRoteirizada{Nome: "registrar_teste", Args: `{"numero":7}`}), "Registrado."))
		s.Creds.valores[credencial.TipoHermesKey] = "sk-virtual-da-conta"
		st, corpo := s.fazerJSON(http.MethodPost, s.contaPath("/integrations/hermes/test"), map[string]any{})
		var r gen.HermesTestResult
		_ = json.Unmarshal(corpo, &r)
		if st != http.StatusOK || !r.Ok || r.ToolCalling == nil || !*r.ToolCalling || r.TestedModel == nil || *r.TestedModel != "hermes/qwen3.6-35b" {
			t.Fatalf("teste = %d %s", st, corpo)
		}
		// A segunda volta leva o resultado da ferramenta amarrado à chamada.
		segunda := s.Hermes.Em("/chat/completions")[1].JSON(t)
		msgs, _ := segunda["messages"].([]any)
		if ultima, _ := msgs[len(msgs)-1].(map[string]any); ultima["role"] != "tool" || ultima["tool_call_id"] != "call_1" {
			t.Errorf("segunda volta = %v", msgs)
		}
	})
	t.Run("não chama", func(t *testing.T) {
		s := novaSuite(t, comHTTP(), comHermes("Registrado, número 7."))
		s.Creds.valores[credencial.TipoHermesKey] = "sk-virtual-da-conta"
		_, corpo := s.fazerJSON(http.MethodPost, s.contaPath("/integrations/hermes/test"), map[string]any{})
		var r gen.HermesTestResult
		_ = json.Unmarshal(corpo, &r)
		if !r.Ok || r.ToolCalling == nil || *r.ToolCalling || r.Detail == nil || !strings.Contains(*r.Detail, "tool calling") {
			t.Errorf("teste = %s", corpo)
		}
	})
	t.Run("sem chave", func(t *testing.T) {
		s := novaSuite(t, comHTTP(), comHermes())
		_, corpo := s.fazerJSON(http.MethodPost, s.contaPath("/integrations/hermes/test"), map[string]any{})
		var r gen.HermesTestResult
		_ = json.Unmarshal(corpo, &r)
		if r.Ok || r.Detail == nil || !strings.Contains(*r.Detail, "Nenhuma chave") {
			t.Errorf("teste sem chave = %s", corpo)
		}
	})
}

func TestHermes_InstalacaoSemHermesNaoMostraOCard(t *testing.T) {
	s := novaSuite(t, comHTTP())
	_, corpo := s.fazerJSON(http.MethodGet, s.contaPath("/integrations"), nil)
	if strings.Contains(string(corpo), `"hermes"`) {
		t.Errorf("o card do Hermes apareceu sem HERMES_BASE_URL: %s", corpo)
	}
	if st, _ := s.fazerJSON(http.MethodPost, s.contaPath("/integrations/hermes"), nil); st != http.StatusNotFound {
		t.Errorf("ligar sem o Hermes na instalação = %d", st)
	}
}
