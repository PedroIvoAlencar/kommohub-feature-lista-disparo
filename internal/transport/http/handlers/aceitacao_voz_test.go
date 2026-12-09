package handlers

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
)

// A resposta em áudio, de ponta a ponta: o lead manda nota de voz, o modelo
// escreve, a ElevenLabs REAL (adapter de produção contra servidor que fala o
// protocolo) sintetiza, e o uazapi recebe um PTT — não um texto. E o inverso,
// que é a alma da regra: TODA queda da síntese termina com o lead recebendo o
// texto de sempre.

// semeiaConversaComAudioDoLead monta o cenário mínimo do espelho: agente com a
// flag ligada e a última mensagem da conversa sendo um áudio do lead.
func semeiaConversaComAudioDoLead(t *testing.T, s *suite, flag bool) uuid.UUID {
	t.Helper()
	mustExec(t, s.DB, `INSERT INTO ai_agents (account_id, model, system_prompt, responder_com_audio)
		VALUES ($1,'gpt-4o-mini','Você atende a loja.',$2)`, s.ContaID, flag)
	conv := uuid.New()
	mustExec(t, s.DB, `INSERT INTO conversations (id, account_id, name, phone) VALUES ($1,$2,'Marina','5583911120000')`,
		conv, s.ContaID)
	mustExec(t, s.DB, `INSERT INTO messages (account_id, conversation_id, direction, author, type, body, transcription)
		VALUES ($1,$2,'in','lead','audio','','quero saber do box baú')`, s.ContaID, conv)
	return conv
}

func TestLeadDeAudioOuveARespostaDaIA_Aceitacao(t *testing.T) {
	s := novaSuite(t, comWhatsApp(), comIA("Temos o box baú king por R$ 2.400, com entrega grátis!"), comVoz())
	ctx := context.Background()
	conv := semeiaConversaComAudioDoLead(t, s, true)

	if _, err := s.Srv.RodarTurnoAgente(ctx, s.ContaID, conv); err != nil {
		t.Fatalf("turno: %v", err)
	}

	// 1. A síntese aconteceu de verdade, com o texto do modelo e a chave.
	pedido := s.Voz.UmaEm(t, "/text-to-speech/"+"21m00Tcm4TlvDq8ikWAM") // voz vazia na conta → a padrão
	if !strings.Contains(string(pedido.Corpo), "box baú king") {
		t.Errorf("o texto do modelo não chegou à síntese: %s", pedido.Corpo)
	}
	if pedido.Token != "el-de-teste" {
		t.Errorf("xi-api-key = %q, queria a chave da conta", pedido.Token)
	}

	// 2. O lead recebeu um PTT — e NÃO recebeu texto.
	envio := s.WhatsApp.UmaEm(t, "/send/media").JSON(t)
	if envio["type"] != "ptt" {
		t.Errorf("type = %v, queria ptt (nota de voz, não arquivo)", envio["type"])
	}
	s.WhatsApp.NenhumaEm(t, "/send/text")

	// 3. A thread guarda o áudio COM o conteúdo legível e o id do provedor —
	// é o que mantém o histórico do LLM inteiro e o eco casando.
	var tipo, transcricao string
	var externo *string
	if err := s.DB.QueryRow(ctx, `SELECT type, transcription, external_id FROM messages
		WHERE conversation_id=$1 AND author='ai' ORDER BY created_at DESC LIMIT 1`,
		conv).Scan(&tipo, &transcricao, &externo); err != nil {
		t.Fatalf("lendo a mensagem gravada: %v", err)
	}
	if tipo != "audio" || !strings.Contains(transcricao, "box baú king") {
		t.Errorf("gravado type=%q transcription=%q — queria audio com o texto do modelo", tipo, transcricao)
	}
	if externo == nil || !strings.HasPrefix(*externo, "wa-") {
		t.Error("a nota de voz ficou sem o id do provedor — o eco dela voltaria como fala humana")
	}
}

func TestEspelhoSoValeParaQuemFalouPorAudio_Aceitacao(t *testing.T) {
	s := novaSuite(t, comWhatsApp(), comIA("Oi! Como posso ajudar?"), comVoz())
	ctx := context.Background()
	conv := semeiaConversaComAudioDoLead(t, s, true)
	// A última fala do lead vira TEXTO: o espelho não pode falar com quem escreveu.
	mustExec(t, s.DB, `INSERT INTO messages (account_id, conversation_id, direction, author, type, body, created_at)
		VALUES ($1,$2,'in','lead','text','me manda por escrito', now() + interval '1 second')`, s.ContaID, conv)

	if _, err := s.Srv.RodarTurnoAgente(ctx, s.ContaID, conv); err != nil {
		t.Fatalf("turno: %v", err)
	}
	s.WhatsApp.UmaEm(t, "/send/text")
	s.WhatsApp.NenhumaEm(t, "/send/media")
	if s.Voz.Total() != 0 {
		t.Errorf("a síntese rodou para um lead que escreveu — %s", s.Voz.resumo())
	}
}

func TestFlagDesligadaMantemOTexto_Aceitacao(t *testing.T) {
	s := novaSuite(t, comWhatsApp(), comIA("Oi!"), comVoz())
	conv := semeiaConversaComAudioDoLead(t, s, false) // áudio do lead, flag desligada

	if _, err := s.Srv.RodarTurnoAgente(context.Background(), s.ContaID, conv); err != nil {
		t.Fatalf("turno: %v", err)
	}
	s.WhatsApp.UmaEm(t, "/send/text")
	s.WhatsApp.NenhumaEm(t, "/send/media")
}

// TestSinteseQuebradaNuncaCalaOLead_Aceitacao é a alma da regra: a ElevenLabs
// fora do ar não pode significar lead sem resposta.
func TestSinteseQuebradaNuncaCalaOLead_Aceitacao(t *testing.T) {
	s := novaSuite(t, comWhatsApp(), comIA("Temos sim, posso te mostrar!"), comVozQueFalha())
	conv := semeiaConversaComAudioDoLead(t, s, true)

	if _, err := s.Srv.RodarTurnoAgente(context.Background(), s.ContaID, conv); err != nil {
		t.Fatalf("turno: %v", err)
	}
	if s.Voz.Total() == 0 {
		t.Fatal("a síntese nem foi tentada — o teste não está provando a queda")
	}
	envio := s.WhatsApp.UmaEm(t, "/send/text").JSON(t)
	if texto, _ := envio["text"].(string); !strings.Contains(texto, "posso te mostrar") {
		t.Errorf("o texto que saiu não é a resposta do modelo: %q", texto)
	}
	s.WhatsApp.NenhumaEm(t, "/send/media")
}

// Resposta longa ou com link fica em texto — nota de voz de um minuto é
// hostil, e link falado não existe.
func TestRespostaLongaOuComLinkFicaEmTexto_Aceitacao(t *testing.T) {
	longa := strings.Repeat("Temos várias opções de colchão para você. ", 30) // ~1260 chars
	s := novaSuite(t, comWhatsApp(), comIA(longa, "Veja em https://sonharjp.com.br/produtos/sonhar-conforto"), comVoz())
	ctx := context.Background()

	conv := semeiaConversaComAudioDoLead(t, s, true)
	if _, err := s.Srv.RodarTurnoAgente(ctx, s.ContaID, conv); err != nil {
		t.Fatalf("turno (longa): %v", err)
	}
	s.WhatsApp.UmaEm(t, "/send/text")

	// Segunda rodada: outra mensagem de áudio arma o turno de novo, e o modelo
	// responde com link (a segunda resposta da fila do servidor de IA).
	mustExec(t, s.DB, `INSERT INTO messages (account_id, conversation_id, direction, author, type, body, transcription, created_at)
		VALUES ($1,$2,'in','lead','audio','','e o link?', now() + interval '2 seconds')`, s.ContaID, conv)
	if _, err := s.Srv.RodarTurnoAgente(ctx, s.ContaID, conv); err != nil {
		t.Fatalf("turno (link): %v", err)
	}
	if n := len(s.WhatsApp.Em("/send/text")); n != 2 {
		t.Errorf("envios de texto = %d, queria 2 — longa e com-link caem em texto\n%s", n, s.WhatsApp.resumo())
	}
	if s.Voz.Total() != 0 {
		t.Errorf("a síntese não podia ter sido chamada: %s", s.Voz.resumo())
	}
	s.WhatsApp.NenhumaEm(t, "/send/media")
}

// O link escrito sem http também fica em texto: a voz soletraria "sonharjp
// ponto com ponto br barra produtos", e o lead não teria o que tocar. Cada
// resposta da fila do servidor de IA é um jeito de escrever link sem esquema.
func TestRespostaComLinkSemHttpFicaEmTexto_Aceitacao(t *testing.T) {
	respostas := []string{
		"Dá uma olhada em sonharjp.com.br/produtos/sonhar-conforto",
		"O site é www.sonharjp.com.br, lá tem todos",
		"Tem tudo no nosso site: sonharjp.com.br",
	}
	s := novaSuite(t, comWhatsApp(), comIA(respostas...), comVoz())
	ctx := context.Background()
	conv := semeiaConversaComAudioDoLead(t, s, true)

	for i, r := range respostas {
		if i > 0 {
			// Cada rodada começa com outro áudio do lead, que arma o espelho de novo.
			mustExec(t, s.DB, `INSERT INTO messages (account_id, conversation_id, direction, author, type, body, transcription, created_at)
				VALUES ($1,$2,'in','lead','audio','','e o link?', now() + make_interval(secs => $3))`, s.ContaID, conv, i*2)
		}
		if _, err := s.Srv.RodarTurnoAgente(ctx, s.ContaID, conv); err != nil {
			t.Fatalf("turno %d: %v", i, err)
		}
		envios := s.WhatsApp.Em("/send/text")
		if len(envios) != i+1 {
			t.Fatalf("depois de %q: envios de texto = %d, queria %d\n%s", r, len(envios), i+1, s.WhatsApp.resumo())
		}
		if texto, _ := envios[i].JSON(t)["text"].(string); texto != r {
			t.Errorf("o texto que saiu = %q, queria a resposta do modelo %q", texto, r)
		}
	}
	if s.Voz.Total() != 0 {
		t.Errorf("a síntese não podia ter sido chamada: %s", s.Voz.resumo())
	}
	s.WhatsApp.NenhumaEm(t, "/send/media")
}

// TestConfiguracaoDaElevenLabsPeloContrato_Aceitacao percorre a pilha inteira
// da tela: gravar chave+voz+flag, ler o estado, testar a conexão de verdade
// (o adapter de produção contra o servidor de teste) e desconectar.
func TestConfiguracaoDaElevenLabsPeloContrato_Aceitacao(t *testing.T) {
	s := novaSuite(t, comHTTP(), comVoz())
	base := "/accounts/" + s.ContaID.String() + "/settings/elevenlabs"

	// Grava tudo de uma vez.
	status, corpo := s.fazerJSON(http.MethodPut, base, map[string]any{
		"key": "el-nova-chave", "voice_id": "voz-piloto", "responder_com_audio": true,
	})
	if status != http.StatusOK {
		t.Fatalf("PUT: status %d — %s", status, corpo)
	}
	var resp struct {
		Configured        bool    `json:"configured"`
		Source            *string `json:"source"`
		Hint              *string `json:"hint"`
		VoiceID           *string `json:"voice_id"`
		ResponderComAudio bool    `json:"responder_com_audio"`
	}
	if err := json.Unmarshal(corpo, &resp); err != nil {
		t.Fatalf("resposta ilegível: %v", err)
	}
	if !resp.Configured || resp.Source == nil || *resp.Source != "account" {
		t.Errorf("configured=%v source=%v — queria a chave DA CONTA valendo", resp.Configured, resp.Source)
	}
	if resp.Hint == nil || !strings.HasSuffix(*resp.Hint, "have") {
		t.Errorf("hint = %v — a dica nasce do valor recém-enviado", resp.Hint)
	}
	if resp.VoiceID == nil || *resp.VoiceID != "voz-piloto" || !resp.ResponderComAudio {
		t.Errorf("voz/flag não voltaram vigentes: %+v", resp)
	}

	// O GET de settings reflete o estado — é o que a tela lê ao abrir.
	status, corpo = s.fazerJSON(http.MethodGet, "/accounts/"+s.ContaID.String()+"/settings", nil)
	if status != http.StatusOK {
		t.Fatalf("GET settings: status %d", status)
	}
	var st struct {
		ElevenlabsConfigured *bool   `json:"elevenlabs_configured"`
		ElevenlabsVoiceID    *string `json:"elevenlabs_voice_id"`
		ResponderComAudio    *bool   `json:"responder_com_audio"`
	}
	if err := json.Unmarshal(corpo, &st); err != nil {
		t.Fatalf("settings ilegível: %v", err)
	}
	if st.ElevenlabsConfigured == nil || !*st.ElevenlabsConfigured ||
		st.ElevenlabsVoiceID == nil || *st.ElevenlabsVoiceID != "voz-piloto" ||
		st.ResponderComAudio == nil || !*st.ResponderComAudio {
		t.Errorf("settings não refletem a gravação: %s", corpo)
	}

	// O Testar fala com o servidor DE VERDADE, com a chave gravada.
	status, corpo = s.fazerJSON(http.MethodPost, base+"/test", nil)
	if status != http.StatusOK {
		t.Fatalf("POST test: status %d", status)
	}
	var teste struct {
		Ok     bool `json:"ok"`
		Voices *int `json:"voices"`
	}
	if err := json.Unmarshal(corpo, &teste); err != nil || !teste.Ok || teste.Voices == nil || *teste.Voices != 2 {
		t.Fatalf("teste = %s — queria ok com as 2 vozes do servidor", corpo)
	}
	if got := s.Voz.UmaEm(t, "/voices").Token; got != "el-nova-chave" {
		t.Errorf("o teste saiu com a chave %q, queria a recém-gravada", got)
	}

	// Chave vazia desconecta a conta (sem chave da plataforma na suíte, o
	// estado vira não-configurado).
	status, corpo = s.fazerJSON(http.MethodPut, base, map[string]any{"key": ""})
	if status != http.StatusOK {
		t.Fatalf("PUT remoção: status %d", status)
	}
	if err := json.Unmarshal(corpo, &resp); err != nil || resp.Configured {
		t.Errorf("depois de remover, configured = %v — queria falso (a suíte não tem chave de plataforma)", resp.Configured)
	}
}
