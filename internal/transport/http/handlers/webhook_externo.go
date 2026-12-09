package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"time"

	"github.com/google/uuid"

	"github.com/agenciabs7/kommohub/api/gen"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
)

// A ação chamar_webhook_externo: uma chamada HTTP configurada pelo cliente para
// o sistema dele. A URL é dado de usuário apontado para fora — o clássico vetor
// de SSRF — então o contrato promete e este arquivo cumpre: só HTTPS, e nenhum
// endereço privado (o metadata da AWS, o RDS, o localhost do container).

// clienteWebhookExterno tem timeout curto: a automação roda em linha e um
// endpoint lento do cliente não pode segurar o motor.
var clienteWebhookExterno = &http.Client{Timeout: 10 * time.Second}

func (s *Servidor) acaoChamarWebhookExterno(ctx context.Context, contaID uuid.UUID, conv dbv1.Conversation, ac gen.AutomationAction) (string, bool) {
	a, err := ac.AsActionChamarWebhookExterno()
	if err != nil {
		return "chamar_webhook_externo malformada", false
	}
	if err := validarURLWebhookExternoCtx(ctx, a.URL); err != nil {
		return "URL recusada: " + err.Error(), false
	}

	metodo := http.MethodPost
	if a.Method != nil {
		metodo = string(*a.Method)
	}

	// O contexto vai por padrão: é o que torna a chamada útil do outro lado.
	var corpo []byte
	if a.IncludeContext == nil || *a.IncludeContext {
		leadID := int64(0)
		if conv.ExternalLeadID != nil {
			leadID = *conv.ExternalLeadID
		}
		corpo, _ = json.Marshal(map[string]any{
			"account_id": contaID,
			"conversation": map[string]any{
				"id": conv.ID, "name": conv.Name, "phone": conv.Phone,
				"funnel": conv.Funnel, "stage": conv.Stage, "lead_id": leadID,
			},
		})
	}

	req, err := http.NewRequestWithContext(ctx, metodo, a.URL, bytes.NewReader(corpo))
	if err != nil {
		return "não consegui montar a chamada: " + err.Error(), false
	}
	req.Header.Set("Content-Type", "application/json")
	for nome, valor := range a.Headers {
		req.Header.Set(nome, valor)
	}

	resp, err := clienteWebhookExterno.Do(req)
	if err != nil {
		return "o webhook externo não respondeu: " + err.Error(), false
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= 300 {
		return fmt.Sprintf("o webhook externo respondeu HTTP %d", resp.StatusCode), false
	}
	return fmt.Sprintf("webhook externo chamado (HTTP %d)", resp.StatusCode), true
}

// validarURLWebhookExterno é a proteção contra SSRF que o contrato promete:
// só HTTPS, e o host não pode resolver para endereço privado, de loopback ou
// de link-local — é o que impede uma automação de bater no metadata da nuvem
// ou num serviço interno da VPC. (A checagem é na resolução; DNS que muda
// entre a checagem e a chamada é um risco aceito e documentado.)
func validarURLWebhookExterno(bruta string) error {
	return validarURLWebhookExternoCtx(context.Background(), bruta)
}

func validarURLWebhookExternoCtx(ctx context.Context, bruta string) error {
	u, err := url.Parse(bruta)
	if err != nil {
		return fmt.Errorf("endereço ilegível")
	}
	if u.Scheme != "https" {
		return fmt.Errorf("apenas HTTPS é aceito")
	}
	host := u.Hostname()
	if host == "" {
		return fmt.Errorf("endereço sem host")
	}

	enderecos, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil || len(enderecos) == 0 {
		return fmt.Errorf("host não resolve")
	}
	for _, e := range enderecos {
		ip := e.IP
		if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() ||
			ip.IsLinkLocalMulticast() || ip.IsUnspecified() {
			return fmt.Errorf("endereços privados são recusados")
		}
	}
	return nil
}
