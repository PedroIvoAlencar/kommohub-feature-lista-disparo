package elevenlabs

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// servidorFalso fala o protocolo da ElevenLabs e asserta a requisição DENTRO
// do próprio servidor — o idioma de mcp/cliente_test.go: o que se prova é o
// que saiu do processo.
func servidorFalso(t *testing.T, chaveEsperada string, audio []byte) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("xi-api-key") != chaveEsperada {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/voices":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"voices": []any{map[string]any{"voice_id": "a"}, map[string]any{"voice_id": "b"}},
			})
		case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/text-to-speech/"):
			if got := r.URL.Query().Get("output_format"); got != formatoOpus48k64 {
				t.Errorf("output_format = %q, queria %q", got, formatoOpus48k64)
			}
			var corpo struct {
				Text    string `json:"text"`
				ModelID string `json:"model_id"`
			}
			if err := json.NewDecoder(r.Body).Decode(&corpo); err != nil || corpo.Text == "" {
				t.Errorf("corpo da síntese ilegível ou sem texto: %v", err)
			}
			if corpo.ModelID != modeloFlashV25 {
				t.Errorf("model_id = %q, queria o flash (%s)", corpo.ModelID, modeloFlashV25)
			}
			w.Header().Set("Content-Type", "audio/ogg")
			_, _ = w.Write(audio)
		default:
			t.Errorf("rota inesperada no servidor da ElevenLabs: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestSintetizarMontaARequisicaoDoProtocolo(t *testing.T) {
	audio := []byte("OggS-bytes-de-teste")
	srv := servidorFalso(t, "el-de-teste", audio)
	c := NovoCliente("el-de-teste", srv.URL)

	got, mime, err := c.Sintetizar(context.Background(), "Oi Marina, seu orçamento está pronto!", "voz-da-conta")
	if err != nil {
		t.Fatalf("sintetizar: %v", err)
	}
	if string(got) != string(audio) {
		t.Errorf("áudio devolvido não é o que o servidor mandou")
	}
	if mime != "audio/ogg" {
		t.Errorf("mime = %q, queria audio/ogg (o formato pedido é Ogg Opus)", mime)
	}
}

// A voz padrão entra quando a conta não escolheu — vozID vazio não pode virar
// caminho vazio na URL (seria 404 no provedor).
func TestSintetizarUsaAVozPadraoQuandoVazia(t *testing.T) {
	var caminho string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		caminho = r.URL.Path
		_, _ = w.Write([]byte("ogg"))
	}))
	t.Cleanup(srv.Close)

	if _, _, err := NovoCliente("k", srv.URL).Sintetizar(context.Background(), "oi", "  "); err != nil {
		t.Fatalf("sintetizar: %v", err)
	}
	if caminho != "/text-to-speech/"+vozPadraoPTBR {
		t.Errorf("caminho = %q, queria a voz padrão %s", caminho, vozPadraoPTBR)
	}
}

// O erro é texto que um operador lê: 401 diz o que conferir, não "status 401".
func TestErrosViramTextoDeOperador(t *testing.T) {
	casos := []struct {
		status int
		quero  string
	}{
		{http.StatusUnauthorized, "chave da ElevenLabs foi recusada"},
		{http.StatusUnprocessableEntity, "não reconheceu a voz"},
		{http.StatusTooManyRequests, "cota da ElevenLabs esgotou"},
		{http.StatusBadGateway, "respondeu HTTP 502"},
	}
	for _, caso := range casos {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(caso.status)
		}))
		_, _, err := NovoCliente("k", srv.URL).Sintetizar(context.Background(), "oi", "v")
		srv.Close()
		if err == nil || !strings.Contains(err.Error(), caso.quero) {
			t.Errorf("status %d: erro = %v, queria mensagem com %q", caso.status, err, caso.quero)
		}
	}
}

func TestVerificarContaAsVozes(t *testing.T) {
	srv := servidorFalso(t, "el-de-teste", nil)
	n, err := NovoCliente("el-de-teste", srv.URL).Verificar(context.Background())
	if err != nil || n != 2 {
		t.Fatalf("verificar: n=%d err=%v, queria as 2 vozes do servidor", n, err)
	}
	// Chave errada é recusada com o texto de operador, não com contagem zero.
	if _, err := NovoCliente("errada", srv.URL).Verificar(context.Background()); err == nil ||
		!strings.Contains(err.Error(), "recusada") {
		t.Errorf("chave errada: err = %v, queria a recusa legível", err)
	}
}
