// Command uazapistub simula o servidor uazapi no ambiente de desenvolvimento.
//
// Sem ele, exercitar o pipeline de IA exigiria um servidor de WhatsApp real e um
// número de verdade — o que ninguém quer fazer para testar uma mudança de prompt.
// O stub aceita os envios, finge o fluxo de QR code e, principalmente, oferece um
// endpoint que injeta uma mensagem de lead na API como se tivesse vindo do
// WhatsApp. Com isso o fluxo completo roda na máquina do dev.
//
// Simular um lead escrevendo:
//
//	curl -X POST localhost:8090/_sim/inbound \
//	  -H 'content-type: application/json' \
//	  -d '{"account_id":"<uuid>","phone":"5511999998888","text":"Oi, queria um orçamento"}'
package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"sync"
	"time"

	"github.com/agenciabs7/kommohub/internal/platform/config"
	"github.com/agenciabs7/kommohub/internal/platform/telemetry"
)

type instancia struct {
	Status   string `json:"status"` // disconnected | waiting | connected
	Telefone string `json:"phone,omitempty"`
	QR       string `json:"qrcode,omitempty"`
}

type stub struct {
	log        *slog.Logger
	apiURL     string
	mu         sync.Mutex
	instancias map[string]*instancia
	enviadas   []map[string]any
}

func main() {
	cfg, err := config.Load()
	if err != nil {
		slog.Error("stub não subiu", slog.Any("err", err))
		os.Exit(1)
	}

	log := telemetry.NewLogger(cfg.LogLevel, cfg.Env, "uazapi-stub")

	s := &stub{
		log:        log,
		apiURL:     cfg.APIInternalDSN(),
		instancias: make(map[string]*instancia),
	}

	mux := http.NewServeMux()
	mux.HandleFunc("POST /instance/connect", s.conectar)
	mux.HandleFunc("GET /instance/status", s.status)
	mux.HandleFunc("POST /instance/disconnect", s.desconectar)
	mux.HandleFunc("POST /webhook", s.registrarWebhook)
	mux.HandleFunc("POST /send/text", s.enviar)
	mux.HandleFunc("GET /_sim/sent", s.listarEnviadas)
	mux.HandleFunc("POST /_sim/inbound", s.simularEntrada)
	mux.HandleFunc("POST /_sim/scan", s.simularLeitura)

	log.Info("stub do uazapi no ar",
		slog.String("addr", cfg.UazapiStubAddr),
		slog.String("api", cfg.APIInternalDSN()),
	)

	srv := &http.Server{
		Addr:              cfg.UazapiStubAddr,
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
	}
	if err := srv.ListenAndServe(); err != nil {
		log.Error("stub caiu", slog.Any("err", err))
		os.Exit(1)
	}
}

func (s *stub) inst(token string) *instancia {
	if _, ok := s.instancias[token]; !ok {
		s.instancias[token] = &instancia{Status: "disconnected"}
	}
	return s.instancias[token]
}

// conectar devolve um QR falso e passa a instância para "aguardando leitura".
func (s *stub) conectar(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()

	i := s.inst(r.Header.Get("token"))
	i.Status = "waiting"
	// Um PNG 1x1 transparente serve: o painel só precisa de algo que renderize.
	i.QR = "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg=="

	s.log.Info("conexão pedida — QR emitido")
	writeJSON(w, http.StatusOK, i)
}

func (s *stub) status(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	writeJSON(w, http.StatusOK, s.inst(r.Header.Get("token")))
}

// simularLeitura faz o papel do celular escaneando o código.
func (s *stub) simularLeitura(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()

	i := s.inst(r.Header.Get("token"))
	i.Status = "connected"
	i.Telefone = "5511988887777"
	i.QR = ""

	s.log.Info("QR lido — instância conectada", slog.String("phone", i.Telefone))
	writeJSON(w, http.StatusOK, i)
}

// desconectar faz o logout da instância, como o servidor real: voltar exige
// novo QR.
func (s *stub) desconectar(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()

	i := s.inst(r.Header.Get("token"))
	i.Status = "disconnected"
	i.Telefone = ""
	i.QR = ""

	s.log.Info("instância desconectada")
	writeJSON(w, http.StatusOK, i)
}

// registrarWebhook aceita o registro e devolve eco, como o servidor real.
func (s *stub) registrarWebhook(w http.ResponseWriter, r *http.Request) {
	var body map[string]any
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "json inválido"})
		return
	}
	s.log.Info("webhook registrado", slog.Any("url", body["url"]))
	writeJSON(w, http.StatusOK, body)
}

// enviar registra a mensagem que a IA quis mandar, sem mandar nada a ninguém.
func (s *stub) enviar(w http.ResponseWriter, r *http.Request) {
	var body map[string]any
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "json inválido"})
		return
	}

	s.mu.Lock()
	body["_recebido_em"] = time.Now().Format(time.RFC3339)
	s.enviadas = append(s.enviadas, body)
	s.mu.Unlock()

	s.log.Info("mensagem de saída capturada",
		slog.Any("para", body["number"]),
		slog.Any("texto", body["text"]),
	)

	writeJSON(w, http.StatusOK, map[string]any{
		"id":     fmt.Sprintf("stub-%d", time.Now().UnixNano()),
		"status": "sent",
	})
}

// listarEnviadas mostra tudo que a IA tentou mandar — é a "caixa de saída" do dev.
func (s *stub) listarEnviadas(w http.ResponseWriter, _ *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"items": s.enviadas, "total": len(s.enviadas)})
}

// simularEntrada entrega um webhook de mensagem recebida na API, exatamente como
// o uazapi faria. É o gatilho de todo o pipeline.
func (s *stub) simularEntrada(w http.ResponseWriter, r *http.Request) {
	var in struct {
		AccountID string `json:"account_id"`
		Phone     string `json:"phone"`
		Text      string `json:"text"`
		Name      string `json:"name"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.AccountID == "" || in.Phone == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{
			"error": "informe account_id, phone e text",
		})
		return
	}
	if in.Name == "" {
		in.Name = "Lead de teste"
	}

	payload, _ := json.Marshal(map[string]any{
		"event": "messages.upsert",
		"message": map[string]any{
			"id":        fmt.Sprintf("stub-in-%d", time.Now().UnixNano()),
			"from":      in.Phone,
			"pushName":  in.Name,
			"text":      in.Text,
			"fromMe":    false,
			"timestamp": time.Now().Unix(),
			"type":      "text",
		},
	})

	url := fmt.Sprintf("%s/webhooks/whatsapp/%s", s.apiURL, in.AccountID)

	req, err := http.NewRequestWithContext(r.Context(), http.MethodPost, url, bytes.NewReader(payload))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "endereço do webhook inválido: " + err.Error()})
		return
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		s.log.Error("não consegui entregar o webhook", slog.String("url", url), slog.Any("err", err))
		writeJSON(w, http.StatusBadGateway, map[string]string{
			"error": "a API não respondeu: " + err.Error(),
		})
		return
	}
	defer func() { _ = resp.Body.Close() }()

	s.log.Info("webhook entregue",
		slog.String("url", url),
		slog.Int("status", resp.StatusCode),
	)

	writeJSON(w, http.StatusOK, map[string]any{
		"delivered_to": url,
		"api_status":   resp.StatusCode,
	})
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
