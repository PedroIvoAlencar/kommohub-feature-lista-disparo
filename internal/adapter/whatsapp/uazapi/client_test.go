package uazapi

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/agenciabs7/kommohub/internal/domain/conversation"
)

func servidorDeTeste(t *testing.T, resposta string) conversation.Credenciais {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/webhook" || r.Method != http.MethodGet {
			t.Errorf("rota inesperada: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotImplemented)
			return
		}
		if r.Header.Get("token") == "" {
			t.Error("chamada sem o token da instância")
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, resposta)
	}))
	t.Cleanup(srv.Close)
	return conversation.Credenciais{URLServidor: srv.URL, InstanceToken: "tok"}
}

func TestConsultarWebhookArray(t *testing.T) {
	// docs/uazapi.md §5: GET /webhook devolve array sempre. É o caminho normal.
	p := New(slog.New(slog.DiscardHandler))
	creds := servidorDeTeste(t, `[{"url": "https://v1.exemplo/uazapi/x", "events": ["messages"], "enabled": true}]`)

	atuais, err := p.ConsultarWebhook(context.Background(), creds)
	if err != nil {
		t.Fatalf("erro inesperado: %v", err)
	}
	if len(atuais) != 1 || atuais[0].URL != "https://v1.exemplo/uazapi/x" || !atuais[0].Ativo {
		t.Errorf("estado = %+v", atuais)
	}
}

func TestConsultarWebhookObjetoSolto(t *testing.T) {
	// O formato já variou entre versões do servidor; objeto solto também entra.
	p := New(slog.New(slog.DiscardHandler))
	creds := servidorDeTeste(t, `{"url": "https://v1.exemplo/uazapi/x", "enabled": false}`)

	atuais, err := p.ConsultarWebhook(context.Background(), creds)
	if err != nil {
		t.Fatalf("erro inesperado: %v", err)
	}
	if len(atuais) != 1 || atuais[0].URL != "https://v1.exemplo/uazapi/x" || atuais[0].Ativo {
		t.Errorf("estado = %+v", atuais)
	}
}

// servidorDeEscrita captura o corpo do POST /webhook para inspeção.
func servidorDeEscrita(t *testing.T, corpos *[][]byte) conversation.Credenciais {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/webhook" || r.Method != http.MethodPost {
			t.Errorf("rota inesperada: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotImplemented)
			return
		}
		b, _ := io.ReadAll(r.Body)
		*corpos = append(*corpos, b)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{}`)
	}))
	t.Cleanup(srv.Close)
	return conversation.Credenciais{URLServidor: srv.URL, InstanceToken: "tok"}
}

func TestAdicionarWebhookUsaActionAdd(t *testing.T) {
	// O add explícito é o que torna o corte determinístico numa instância com
	// vários webhooks — o modo simples (sem action) faria upsert de um só.
	p := New(slog.New(slog.DiscardHandler))
	var corpos [][]byte
	creds := servidorDeEscrita(t, &corpos)

	if err := p.AdicionarWebhook(context.Background(), creds, "https://v2.exemplo/api/webhooks/whatsapp/abc"); err != nil {
		t.Fatalf("erro inesperado: %v", err)
	}
	corpo := string(corpos[0])
	for _, trecho := range []string{`"action":"add"`, `"enabled":true`, `"wasSentByApi"`, `"url":"https://v2.exemplo/api/webhooks/whatsapp/abc"`} {
		if !strings.Contains(corpo, trecho) {
			t.Errorf("corpo não contém %s\n  corpo: %s", trecho, corpo)
		}
	}
}

func TestAtualizarWebhookPreservaTudo(t *testing.T) {
	// O update do uazapi substitui o registro INTEIRO: desativar o v1 precisa
	// reenviar url/eventos/filtros lidos, senão a reversão perde a configuração.
	p := New(slog.New(slog.DiscardHandler))
	var corpos [][]byte
	creds := servidorDeEscrita(t, &corpos)

	err := p.AtualizarWebhook(context.Background(), creds, EstadoWebhook{
		ID: "w-1", URL: "https://v1.exemplo/uazapi/x", Eventos: []string{"messages"},
		ExcluiMensagens: []string{"wasSentByApi"}, Ativo: false,
	})
	if err != nil {
		t.Fatalf("erro inesperado: %v", err)
	}
	corpo := string(corpos[0])
	for _, trecho := range []string{`"action":"update"`, `"id":"w-1"`, `"enabled":false`, `"url":"https://v1.exemplo/uazapi/x"`, `"events":["messages"]`} {
		if !strings.Contains(corpo, trecho) {
			t.Errorf("corpo não contém %s\n  corpo: %s", trecho, corpo)
		}
	}

	if err := p.AtualizarWebhook(context.Background(), creds, EstadoWebhook{URL: "x"}); err == nil {
		t.Error("update sem id deveria falhar antes de chamar o servidor")
	}
}

func TestInterpretarWebhookDescartaGrupo(t *testing.T) {
	// Atendimento é 1:1: mensagem de grupo não pode virar conversa nem acordar
	// a IA, mesmo quando o webhook foi registrado sem o filtro isGroupYes.
	p := New(slog.New(slog.DiscardHandler))
	eventos, err := p.InterpretarWebhook([]byte(`{"message": {"id": "g1", "sender": "5511999@g.us", "text": "oi grupo", "isGroup": true}}`), "", "")
	if err != nil {
		t.Fatalf("erro inesperado: %v", err)
	}
	if len(eventos) != 0 {
		t.Errorf("mensagem de grupo virou %d evento(s); deveria ser descartada", len(eventos))
	}
}

func TestInterpretarWebhookIgnoraStatusUpdate(t *testing.T) {
	// O recibo de leitura/entrega (messages_update) dispara quando o lead ABRE
	// ou LÊ o chat. Sem gate ele entrava como mensagem do lead e acordava a IA
	// "como se abrisse o chat". Tem id, telefone e texto — e ainda assim NÃO
	// pode virar evento.
	p := New(slog.New(slog.DiscardHandler))
	corpo := []byte(`{"EventType":"messages_update","message":{"id":"3AB0","sender":"5511999@s.whatsapp.net","text":"oi","messageType":"text","fromMe":false}}`)
	eventos, err := p.InterpretarWebhook(corpo, "", "")
	if err != nil {
		t.Fatalf("erro inesperado: %v", err)
	}
	if len(eventos) != 0 {
		t.Errorf("status de entrega virou %d evento(s); deveria ser ignorado", len(eventos))
	}
}

func TestInterpretarWebhookAceitaMensagens(t *testing.T) {
	// EventType=messages (uazapi real) é o caminho que DEVE passar.
	p := New(slog.New(slog.DiscardHandler))
	corpo := []byte(`{"EventType":"messages","message":{"id":"3AB1","sender":"5511999@s.whatsapp.net","text":"quero um orçamento","messageType":"text","fromMe":false}}`)
	eventos, err := p.InterpretarWebhook(corpo, "", "")
	if err != nil {
		t.Fatalf("erro inesperado: %v", err)
	}
	if len(eventos) != 1 || eventos[0].Texto != "quero um orçamento" || eventos[0].DeNos {
		t.Errorf("mensagem nova não passou corretamente: %+v", eventos)
	}
}

func TestInterpretarWebhookAceitaStubUpsert(t *testing.T) {
	// O stub de desenvolvimento manda event=messages.upsert (estilo Baileys).
	p := New(slog.New(slog.DiscardHandler))
	corpo := []byte(`{"event":"messages.upsert","message":{"id":"3AB2","sender":"5511999@s.whatsapp.net","text":"olá","type":"text"}}`)
	eventos, err := p.InterpretarWebhook(corpo, "", "")
	if err != nil {
		t.Fatalf("erro inesperado: %v", err)
	}
	if len(eventos) != 1 {
		t.Errorf("upsert do stub deveria passar: %+v", eventos)
	}
}

func TestInterpretarWebhookIgnoraConexao(t *testing.T) {
	p := New(slog.New(slog.DiscardHandler))
	eventos, err := p.InterpretarWebhook([]byte(`{"EventType":"connection","message":{"status":"connected"}}`), "", "")
	if err != nil {
		t.Fatalf("erro inesperado: %v", err)
	}
	if len(eventos) != 0 {
		t.Errorf("connection virou %d evento(s)", len(eventos))
	}
}

func TestInterpretarWebhookResolveLIDPorSenderPN(t *testing.T) {
	// Entrada de contato @lid: o telefone real vem em sender_pn. A conversa NÃO
	// pode nascer chaveada no LID — é a origem das duplicatas pós-migração.
	p := New(slog.New(slog.DiscardHandler))
	corpo := []byte(`{"EventType":"messages","message":{
		"id":"3AL1","sender":"233826743746767@lid","sender_lid":"233826743746767@lid",
		"sender_pn":"558694461053@s.whatsapp.net","chatid":"558694461053@s.whatsapp.net",
		"text":"quero orçamento","messageType":"text","fromMe":false}}`)
	ev, err := p.InterpretarWebhook(corpo, "", "")
	if err != nil {
		t.Fatalf("erro inesperado: %v", err)
	}
	if len(ev) != 1 {
		t.Fatalf("esperava 1 evento, veio %d", len(ev))
	}
	if ev[0].Telefone != "558694461053@s.whatsapp.net" {
		t.Errorf("telefone = %q; devia ser o real (sender_pn), não o @lid", ev[0].Telefone)
	}
}

func TestInterpretarWebhookSaidaChaveiaNoDestinatario(t *testing.T) {
	// Saída (fromMe) pelo celular: o remetente é a PRÓPRIA conta (como @lid). A
	// conversa é com o DESTINATÁRIO (chatid), nunca com o número da empresa —
	// senão nasce a conversa-espelho da própria conta.
	p := New(slog.New(slog.DiscardHandler))
	corpo := []byte(`{"EventType":"messages","message":{
		"id":"3AL2","sender":"75475913306361@lid","sender_lid":"75475913306361@lid",
		"chatid":"557193780849@s.whatsapp.net",
		"text":"passando pra lembrar","messageType":"text","fromMe":true}}`)
	ev, err := p.InterpretarWebhook(corpo, "", "")
	if err != nil {
		t.Fatalf("erro inesperado: %v", err)
	}
	if len(ev) != 1 {
		t.Fatalf("esperava 1 evento, veio %d", len(ev))
	}
	if ev[0].Telefone != "557193780849@s.whatsapp.net" {
		t.Errorf("telefone = %q; saída devia chavear no destinatário (chatid)", ev[0].Telefone)
	}
	if !ev[0].DeNos {
		t.Error("fromMe devia marcar DeNos")
	}
}

func TestInterpretarWebhookLIDPuroComoUltimoRecurso(t *testing.T) {
	// Sem número real em lugar nenhum, ainda entregamos o evento (com o LID) —
	// melhor um LID do que perder a mensagem; o guard da ingestão evita criar
	// card nesse caso.
	p := New(slog.New(slog.DiscardHandler))
	corpo := []byte(`{"EventType":"messages","message":{
		"id":"3AL3","sender":"999888777@lid","text":"oi","messageType":"text","fromMe":false}}`)
	ev, err := p.InterpretarWebhook(corpo, "", "")
	if err != nil {
		t.Fatalf("erro inesperado: %v", err)
	}
	if len(ev) != 1 || ev[0].Telefone != "999888777@lid" {
		t.Errorf("último recurso devia manter o LID: %+v", ev)
	}
}

// TestRegistroDesligaOSufixoNaURL trava o conserto do 404 silencioso.
//
// O uazapi acrescenta o tipo do evento ao fim da URL quando addUrlEvents /
// addUrlTypesMessages estão ligados. Omitir os campos no registro PRESERVA o
// que a instância já tinha — e aí o provedor posta em
// /webhooks/whatsapp/<conta>/messages/text, que a API não serve.
func TestRegistroDesligaOSufixoNaURL(t *testing.T) {
	var enviado map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &enviado)
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()

	p := New(slog.New(slog.DiscardHandler))
	creds := conversation.Credenciais{URLServidor: srv.URL, InstanceToken: "t"}
	if err := p.RegistrarWebhook(context.Background(), creds, "https://exemplo/webhooks/whatsapp/abc", ""); err != nil {
		t.Fatalf("erro inesperado: %v", err)
	}

	for _, chave := range []string{"addUrlEvents", "addUrlTypesMessages"} {
		v, tem := enviado[chave]
		if !tem {
			t.Errorf("%s não foi enviado; omitir preserva o que a instância já tinha", chave)
			continue
		}
		if v != false {
			t.Errorf("%s = %v, tem de ir FALSE", chave, v)
		}
	}
}

// O uazapi de produção responde o download com um LINK (fileURL), não com o
// binário inline em `file` — e o código antigo só lia `file`, decodificava a
// string vazia em zero bytes e toda transcrição morria em "áudio baixado veio
// vazio". O link tem de ser buscado SEM token: é storage do provedor, e
// credencial em URL de resposta é vazamento.
func TestBaixarMidiaSegueOFileURL(t *testing.T) {
	conteudo := []byte("bytes-do-audio")
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/message/download":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"mimetype":"audio/ogg","fileURL":"`+srv.URL+`/media/f.ogg"}`)
		case "/media/f.ogg":
			if r.Header.Get("token") != "" {
				t.Error("o GET do fileURL não pode levar o token da instância")
			}
			_, _ = w.Write(conteudo)
		default:
			t.Errorf("rota inesperada: %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	p := New(slog.New(slog.DiscardHandler))
	creds := conversation.Credenciais{URLServidor: srv.URL, InstanceToken: "tok"}
	bin, mime, err := p.BaixarMidia(context.Background(), creds, "id-1")
	if err != nil {
		t.Fatalf("erro inesperado: %v", err)
	}
	if string(bin) != string(conteudo) {
		t.Errorf("bytes = %q, queria %q", bin, conteudo)
	}
	if mime != "audio/ogg" {
		t.Errorf("mimetype = %q", mime)
	}
}

// Sem file E sem fileURL a resposta é inútil — tem de virar ERRO explícito, não
// zero bytes silenciosos (era o sintoma que escondeu o bug por dias).
func TestBaixarMidiaSemConteudoEhErro(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"mimetype":"audio/ogg"}`)
	}))
	defer srv.Close()

	p := New(slog.New(slog.DiscardHandler))
	creds := conversation.Credenciais{URLServidor: srv.URL, InstanceToken: "tok"}
	if _, _, err := p.BaixarMidia(context.Background(), creds, "id-1"); err == nil {
		t.Fatal("resposta sem file nem fileURL devia dar erro")
	}
}

// O uazapi real manda o messageType em CamelCase ("AudioMessage"), não
// "audioMessage" como a cópia da doc dizia. A comparação era case-sensitive e
// nenhuma mídia casava: todo áudio entrava como texto de corpo vazio, invisível
// para a IA. Os valores daqui são os observados no webhook_events de produção.
func TestTipoDaMensagemAceitaCamelCaseDoUazapiReal(t *testing.T) {
	casos := []struct {
		bruto string
		quer  conversation.TipoMensagem
	}{
		{"AudioMessage", conversation.Audio},
		{"audioMessage", conversation.Audio},
		{"PttMessage", conversation.Audio},
		{"ptt", conversation.Audio},
		{"ImageMessage", conversation.Imagem},
		{"DocumentMessage", conversation.Documento},
		{"Conversation", conversation.Texto},
		{"ExtendedTextMessage", conversation.Texto},
		{"ReactionMessage", conversation.Texto},
	}
	for _, c := range casos {
		if got := tipoDaMensagem(c.bruto); got != c.quer {
			t.Errorf("tipoDaMensagem(%q) = %v, queria %v", c.bruto, got, c.quer)
		}
	}
}
