package uazapi

import (
	"context"
	"encoding/base64"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/agenciabs7/kommohub/internal/domain/conversation"
)

// Estes testes travam o caminho que faltava para o agente reconhecer áudio:
// o webhook precisa marcar MidiaID para mensagem de mídia, e BaixarMidia
// precisa devolver o BINÁRIO do áudio — não o texto base64 que o provedor
// manda por cima dele. Um `[]byte(resp.File)` sem decodificar passava no
// build e falhava sempre na chamada de transcrição, sem nenhuma pista do
// motivo: o corpo parecia um arquivo e não era.

func TestInterpretarWebhookAudioTemMidiaID(t *testing.T) {
	p := New(slog.New(slog.DiscardHandler))
	corpo := []byte(`{"EventType":"messages","message":{"id":"3AB9","sender":"5511999@s.whatsapp.net","messageType":"audioMessage","fromMe":false}}`)
	eventos, err := p.InterpretarWebhook(corpo, "", "")
	if err != nil {
		t.Fatalf("erro inesperado: %v", err)
	}
	if len(eventos) != 1 {
		t.Fatalf("esperava 1 evento, veio %d", len(eventos))
	}
	ev := eventos[0]
	if ev.MidiaID != "3AB9" {
		t.Errorf("MidiaID deveria ser o id da mensagem para poder baixar depois; veio %q", ev.MidiaID)
	}
}

func TestInterpretarWebhookTextoNaoGanhaMidiaID(t *testing.T) {
	// Mensagem de texto não tem o que baixar — MidiaID vazio é o sinal para
	// processarAudioDeEntrada nem tentar.
	p := New(slog.New(slog.DiscardHandler))
	corpo := []byte(`{"EventType":"messages","message":{"id":"3AB8","sender":"5511999@s.whatsapp.net","text":"oi","messageType":"text","fromMe":false}}`)
	eventos, err := p.InterpretarWebhook(corpo, "", "")
	if err != nil {
		t.Fatalf("erro inesperado: %v", err)
	}
	if eventos[0].MidiaID != "" {
		t.Errorf("mensagem de texto não deveria ganhar MidiaID; veio %q", eventos[0].MidiaID)
	}
}

func TestDecodificarMidiaBase64Puro(t *testing.T) {
	original := []byte("conteudo binario de audio, com bytes quaisquer \x00\x01\xff")
	codificado := base64.StdEncoding.EncodeToString(original)

	bin, err := decodificarMidia(codificado)
	if err != nil {
		t.Fatalf("erro inesperado: %v", err)
	}
	if string(bin) != string(original) {
		t.Errorf("decodificação não bateu:\n  quer: %q\n  veio: %q", original, bin)
	}
}

func TestDecodificarMidiaDataURI(t *testing.T) {
	original := []byte("outro audio de teste")
	dataURI := "data:audio/ogg;base64," + base64.StdEncoding.EncodeToString(original)

	bin, err := decodificarMidia(dataURI)
	if err != nil {
		t.Fatalf("erro inesperado: %v", err)
	}
	if string(bin) != string(original) {
		t.Errorf("data URI não decodificou certo:\n  quer: %q\n  veio: %q", original, bin)
	}
}

func TestDecodificarMidiaSemPadding(t *testing.T) {
	original := []byte("x") // gera base64 sem padding natural em RawStdEncoding
	semPadding := base64.RawStdEncoding.EncodeToString(original)

	bin, err := decodificarMidia(semPadding)
	if err != nil {
		t.Fatalf("erro inesperado: %v", err)
	}
	if string(bin) != string(original) {
		t.Errorf("base64 sem padding não decodificou certo: quer %q, veio %q", original, bin)
	}
}

func TestDecodificarMidiaLixoDaErro(t *testing.T) {
	// Não é o caso feliz que importa aqui — é que lixo vira ERRO, não um
	// fallback silencioso que devolveria o próprio texto base64 como se fosse
	// o binário. Foi exatamente esse fallback que quebrava a transcrição antes.
	if _, err := decodificarMidia("isto não é base64 nenhum!!! ###"); err == nil {
		t.Error("esperava erro para entrada que não decodifica, não veio nenhum")
	}
}

func TestBaixarMidiaDecodificaAntesDeDevolver(t *testing.T) {
	original := []byte("bytes reais do audio, indistinguiveis de texto por acidente")
	codificado := base64.StdEncoding.EncodeToString(original)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/message/download" {
			t.Errorf("rota inesperada: %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"mimetype":"audio/ogg; codecs=opus","file":"`+codificado+`"}`)
	}))
	t.Cleanup(srv.Close)

	p := New(slog.New(slog.DiscardHandler))
	creds := conversation.Credenciais{URLServidor: srv.URL, InstanceToken: "tok"}

	bin, mime, err := p.BaixarMidia(context.Background(), creds, "3AB9")
	if err != nil {
		t.Fatalf("erro inesperado: %v", err)
	}
	if string(bin) != string(original) {
		t.Errorf("BaixarMidia devolveu o base64 cru em vez do binário decodificado:\n  quer: %q\n  veio: %q", original, bin)
	}
	if mime != "audio/ogg; codecs=opus" {
		t.Errorf("mimetype não repassado: %q", mime)
	}
}

func TestBaixarMidiaPropagaErroDeDecodificacao(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"mimetype":"audio/ogg","file":"### não decodifica ###"}`)
	}))
	t.Cleanup(srv.Close)

	p := New(slog.New(slog.DiscardHandler))
	creds := conversation.Credenciais{URLServidor: srv.URL, InstanceToken: "tok"}

	if _, _, err := p.BaixarMidia(context.Background(), creds, "3AB9"); err == nil {
		t.Error("esperava erro quando o campo file não decodifica, não veio nenhum")
	}
}
