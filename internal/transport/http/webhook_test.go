package http

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

// O middleware é a única linha de defesa dos webhooks (não há JWT ali), então
// cada recusa — assinatura errada, timestamp velho, corpo adulterado — precisa
// estar provada. E o corpo tem que chegar intacto ao próximo handler: é ele que
// o binding do contrato vai ler.

const segredoTeste = "segredo-de-teste"

func assinar(segredo string, corpo []byte) string {
	mac := hmac.New(sha256.New, []byte(segredo))
	mac.Write(corpo)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

func requisicaoAssinada(t *testing.T, path, corpo, assinatura string, ts int64) *httptest.ResponseRecorder {
	t.Helper()

	var corpoRecebido string
	proximo := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		corpoRecebido = string(b)
		w.WriteHeader(http.StatusAccepted)
	})

	mw := ValidarWebhook(segredoTeste, slog.New(slog.NewTextHandler(io.Discard, nil)))
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(corpo))
	req.Header.Set("X-KommoHub-Signature", assinatura)
	req.Header.Set("X-KommoHub-Timestamp", strconv.FormatInt(ts, 10))
	rec := httptest.NewRecorder()

	mw(proximo).ServeHTTP(rec, req)

	if rec.Code == http.StatusAccepted && corpoRecebido != corpo {
		t.Fatalf("o corpo chegou adulterado ao handler: %q != %q", corpoRecebido, corpo)
	}
	return rec
}

func TestWebhookAssinadoPassa(t *testing.T) {
	corpo := `{"id":"evt-1"}`
	rec := requisicaoAssinada(t, "/webhooks/kommo/abc", corpo, assinar(segredoTeste, []byte(corpo)), time.Now().Unix())
	if rec.Code != http.StatusAccepted {
		t.Fatalf("assinatura válida foi recusada: status %d, corpo %s", rec.Code, rec.Body.String())
	}
}

func TestWebhookAssinaturaErradaRecusa(t *testing.T) {
	corpo := `{"id":"evt-1"}`
	rec := requisicaoAssinada(t, "/webhooks/kommo/abc", corpo, assinar("outro-segredo", []byte(corpo)), time.Now().Unix())
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("assinatura errada passou: status %d", rec.Code)
	}
}

func TestWebhookSemAssinaturaPassa(t *testing.T) {
	// Nem o Kommo nem o uazapi assinam webhooks: exigir HMAC recusava todo
	// webhook legítimo de produção. SEM os headers, a requisição passa e a
	// autenticação é a URL-capacidade (UUID da conta), conferida no handler.
	// Com qualquer um dos headers presente, a conferência segue estrita.
	proximo := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusAccepted) })
	mw := ValidarWebhook(segredoTeste, slog.New(slog.NewTextHandler(io.Discard, nil)))

	for _, caminho := range []string{"/webhooks/whatsapp/abc", "/webhooks/kommo/abc"} {
		req := httptest.NewRequest(http.MethodPost, caminho, strings.NewReader(`{"id":"evt-1"}`))
		rec := httptest.NewRecorder()
		mw(proximo).ServeHTTP(rec, req)
		if rec.Code != http.StatusAccepted {
			t.Fatalf("webhook sem assinatura foi barrado em %s: status %d", caminho, rec.Code)
		}
	}

	// Só um dos headers (timestamp sem assinatura) NÃO é "não assinado": cai na
	// conferência estrita e é recusado — meio-assinado é suspeito, não isento.
	req := httptest.NewRequest(http.MethodPost, "/webhooks/kommo/abc", strings.NewReader(`{}`))
	req.Header.Set("X-KommoHub-Timestamp", strconv.FormatInt(time.Now().Unix(), 10))
	rec := httptest.NewRecorder()
	mw(proximo).ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("timestamp sem assinatura devia cair na conferência estrita: status %d", rec.Code)
	}
}

func TestWebhookCorpoAdulteradoRecusa(t *testing.T) {
	// Assinado sobre um corpo, entregue outro: o clássico man-in-the-middle.
	rec := requisicaoAssinada(t, "/webhooks/kommo/abc", `{"id":"evt-2"}`, assinar(segredoTeste, []byte(`{"id":"evt-1"}`)), time.Now().Unix())
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("corpo adulterado passou: status %d", rec.Code)
	}
}

func TestWebhookTimestampVelhoRecusa(t *testing.T) {
	corpo := `{"id":"evt-1"}`
	velho := time.Now().Add(-10 * time.Minute).Unix()
	rec := requisicaoAssinada(t, "/webhooks/kommo/abc", corpo, assinar(segredoTeste, []byte(corpo)), velho)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("timestamp de 10 minutos atrás passou: status %d", rec.Code)
	}
}

func TestWebhookAutomationNaoExigeAssinatura(t *testing.T) {
	// O gatilho de automação autentica pelo token na URL; assinatura não se aplica.
	rec := requisicaoAssinada(t, "/webhooks/automation/tok-123", `{}`, "", 0)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("gatilho de automação foi barrado pelo middleware de assinatura: status %d", rec.Code)
	}
}

func TestWebhookSemSegredoDesligaValidacao(t *testing.T) {
	// Sem WEBHOOK_SECRET (desenvolvimento), o middleware vira passagem direta.
	proximo := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusAccepted) })
	mw := ValidarWebhook("", slog.New(slog.NewTextHandler(io.Discard, nil)))
	req := httptest.NewRequest(http.MethodPost, "/webhooks/kommo/abc", strings.NewReader(`{}`))
	rec := httptest.NewRecorder()
	mw(proximo).ServeHTTP(rec, req)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("sem segredo deveria passar direto: status %d", rec.Code)
	}
}

func TestNormalizarFormWebhookViraJSON(t *testing.T) {
	// O Kommo entrega form-encoded com chaves de colchete. Sem normalizar, o
	// binding do contrato (map, não struct) recusa com 400 e o CRM lê a URL
	// como inválida. Aqui o corpo tem que chegar ao handler como JSON com as
	// mesmas chaves literais que o parser da ponte entende.
	var corpoRecebido, contentType string
	proximo := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		corpoRecebido = string(b)
		contentType = r.Header.Get("Content-Type")
		w.WriteHeader(http.StatusOK)
	})
	mw := NormalizarFormWebhook(slog.New(slog.NewTextHandler(io.Discard, nil)))

	form := "account[subdomain]=fox&leads[status][0][id]=999&leads[status][0][status_id]=42"
	req := httptest.NewRequest(http.MethodPost, "/webhooks/kommo/abc", strings.NewReader(form))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	mw(proximo).ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status %d, corpo %s", rec.Code, rec.Body.String())
	}
	if !strings.HasPrefix(contentType, "application/json") {
		t.Errorf("content-type não virou json: %q", contentType)
	}
	for _, trecho := range []string{`"leads[status][0][id]":"999"`, `"account[subdomain]":"fox"`, `"leads[status][0][status_id]":"42"`} {
		if !strings.Contains(corpoRecebido, trecho) {
			t.Errorf("json não contém %s\n  corpo: %s", trecho, corpoRecebido)
		}
	}
}

func TestNormalizarFormWebhookIgnoraJSON(t *testing.T) {
	// Corpo que já é JSON (a dupla entrega aninhada, o uazapi) passa intacto.
	corpo := `{"leads":{"status":[{"id":123}]}}`
	var recebido string
	proximo := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		recebido = string(b)
		w.WriteHeader(http.StatusOK)
	})
	mw := NormalizarFormWebhook(slog.New(slog.NewTextHandler(io.Discard, nil)))
	req := httptest.NewRequest(http.MethodPost, "/webhooks/kommo/abc", strings.NewReader(corpo))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	mw(proximo).ServeHTTP(rec, req)

	if recebido != corpo {
		t.Errorf("corpo JSON foi alterado: %q", recebido)
	}
}

// TestSufixoDoUazapiNaoPerdeMensagem trava o conserto do 404 silencioso: o
// provedor pode pendurar o tipo do evento no fim da URL, e mensagem de cliente
// não pode se perder por causa disso.
func TestSufixoDoUazapiNaoPerdeMensagem(t *testing.T) {
	const conta = "/webhooks/whatsapp/0b80f3ea-b864-47f8-9959-9bb44b52430b"
	casos := map[string]string{
		conta:                            conta,
		conta + "/messages/text":         conta,
		conta + "/messages/ImageMessage": conta,
		conta + "/connection":            conta,
		// O que não é webhook de WhatsApp passa intacto — inclusive caminhos
		// com mais segmentos, que são rotas legítimas de outras áreas.
		"/webhooks/kommo/abc":                  "/webhooks/kommo/abc",
		"/accounts/x/conversations/y/messages": "/accounts/x/conversations/y/messages",
		"/healthz":                             "/healthz",
	}
	for entrada, quer := range casos {
		if got := semSufixoDeTipo(entrada); got != quer {
			t.Errorf("semSufixoDeTipo(%q) = %q, queria %q", entrada, got, quer)
		}
	}
}
