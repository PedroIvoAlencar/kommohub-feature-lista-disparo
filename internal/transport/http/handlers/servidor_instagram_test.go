package handlers

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
)

// A conta do Instagram que o servidor falso conecta. Tem 17 dígitos, como as
// de verdade: não cabe num float64, e o teste pega quem ler como número.
const igDaLoja = "17841400000000001"

// servidorInstagram fala o protocolo da Meta — o OAuth (api.instagram.com) e a
// Graph API (graph.instagram.com) — num endereço só, que o adapter de produção
// recebe por instagram.ComBase. Cenários pelo próprio pedido:
//   - código "codigo-bom" troca; qualquer outro é recusado;
//   - renovar "token-morto" é token inválido (190); "token-instavel", erro 500;
//   - mensagem para "igsid-recusa" é recusada pela Meta;
//   - o perfil de "igsid-so-comentou…" é recusado: quem só comentou ainda não
//     deu à empresa o consentimento que a leitura do perfil exige.
func servidorInstagram(t *testing.T) (string, *gravadorDeChamadas) {
	t.Helper()
	g := &gravadorDeChamadas{cabecalhos: []string{"Authorization"}}
	var ids atomic.Int64
	erro := func(w http.ResponseWriter, st, codigo int, msg string) {
		w.WriteHeader(st)
		_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"message": msg, "code": codigo}})
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		corpo, _ := io.ReadAll(r.Body)
		g.registrar(r, corpo)
		q := r.URL.Query()
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/oauth/access_token":
			f, _ := url.ParseQuery(string(corpo))
			if f.Get("code") != "codigo-bom" || f.Get("client_id") == "" || f.Get("client_secret") == "" {
				erro(w, 400, 100, "Invalid authorization code")
				return
			}
			_, _ = fmt.Fprintf(w, `{"data":[{"access_token":"curto-1","user_id":%s,"permissions":"instagram_business_basic"}]}`, igDaLoja)
		case r.Method == http.MethodGet && r.URL.Path == "/access_token":
			_, _ = io.WriteString(w, `{"access_token":"longo-1","token_type":"bearer","expires_in":5184000}`)
		case r.Method == http.MethodGet && r.URL.Path == "/refresh_access_token":
			switch tok := q.Get("access_token"); tok {
			case "token-morto":
				erro(w, 400, 190, "Error validating access token: the session has been invalidated")
			case "token-instavel":
				erro(w, 500, 2, "An unexpected error has occurred")
			default:
				_, _ = fmt.Fprintf(w, `{"access_token":"renovado-%s","expires_in":5184000}`, tok)
			}
		case r.Method == http.MethodGet && r.URL.Path == "/v25.0/me":
			_, _ = fmt.Fprintf(w, `{"id":"id-do-app","user_id":%s,"username":"loja","name":"Loja"}`, igDaLoja)
		case r.Method == http.MethodPost && r.URL.Path == "/v25.0/me/subscribed_apps":
			_, _ = io.WriteString(w, `{"success":true}`)
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/messages"):
			var p struct {
				Para struct {
					ID string `json:"id"`
				} `json:"recipient"`
				Msg struct {
					Anexo *struct {
						Carga struct {
							URL string `json:"url"`
						} `json:"payload"`
					} `json:"attachment"`
				} `json:"message"`
			}
			_ = json.Unmarshal(corpo, &p)
			if p.Para.ID == "igsid-recusa" {
				erro(w, 400, 100, "(#100) No matching user found")
				return
			}
			// A Meta baixa o anexo antes de responder.
			if p.Msg.Anexo != nil && !g.buscarMidiaComoProvedor(p.Msg.Anexo.Carga.URL) {
				erro(w, 400, 100, "(#100) Upload attachment failure.")
				return
			}
			_, _ = fmt.Fprintf(w, `{"recipient_id":%q,"message_id":"ig-mid-%d"}`, p.Para.ID, ids.Add(1))
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/v25.0/midia-"):
			// A publicação comentada: o permalink de um reels.
			_, _ = io.WriteString(w, `{"permalink":"https://www.instagram.com/reel/ABC123xyz/"}`)
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/v25.0/igsid-so-comentou"):
			erro(w, 400, 230, "(#230) User consent is required to access user profile")
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/v25.0/"):
			_, _ = io.WriteString(w, `{"name":"Maria Souza","username":"maria.souza","profile_pic":"https://cdn.teste/maria.jpg"}`)
		default:
			t.Errorf("o Instagram falso recebeu uma rota que não conhece: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	return srv.URL, g
}
