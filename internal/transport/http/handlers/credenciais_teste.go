package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/agenciabs7/kommohub/api/gen"
	"github.com/agenciabs7/kommohub/internal/domain/credencial"
	transport "github.com/agenciabs7/kommohub/internal/transport/http"
)

// Testes de integração: batem no serviço externo com a credencial (a gravada,
// ou uma passada no corpo) e relatam se responde. São chamadas de saída feitas
// em nome da conta — nunca devolvem o segredo, só o resultado.

// clienteTeste tem timeout curto: um teste que trava não pode segurar a tela.
var clienteTeste = &http.Client{Timeout: 8 * time.Second}

// TestOpenaiKey valida uma chave da OpenAI listando os modelos.
func (s *Servidor) TestOpenaiKey(ctx context.Context, req gen.TestOpenaiKeyRequestObject) (gen.TestOpenaiKeyResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}

	chave := ""
	if req.Body != nil && req.Body.Key != nil {
		chave = strings.TrimSpace(*req.Body.Key)
	}
	if chave == "" {
		guardada, err := s.credenciais.OpenAI(ctx, req.AccountID)
		if errors.Is(err, credencial.ErrNaoConfigurada) {
			return gen.TestOpenaiKey200JSONResponse(falhaOpenAI("Nenhuma chave da OpenAI configurada nesta conta.")), nil
		}
		if err != nil {
			return nil, transport.Interno(err)
		}
		chave = guardada
	}

	n, msg := contarModelosOpenAI(ctx, s.openaiBaseURL, chave)
	if msg != "" {
		return gen.TestOpenaiKey200JSONResponse(falhaOpenAI(msg)), nil
	}
	return gen.TestOpenaiKey200JSONResponse(gen.OpenaiTestResponse{Ok: true, ModelsAvailable: &n}), nil
}

// TestUazapiConnection verifica se o servidor uazapi responde ao admin token.
func (s *Servidor) TestUazapiConnection(ctx context.Context, req gen.TestUazapiConnectionRequestObject) (gen.TestUazapiConnectionResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}

	url, admin := "", ""
	if req.Body != nil {
		if req.Body.URL != nil {
			url = strings.TrimSpace(*req.Body.URL)
		}
		if req.Body.AdminToken != nil {
			admin = strings.TrimSpace(*req.Body.AdminToken)
		}
	}
	if url == "" || admin == "" {
		dados, err := s.credenciais.Uazapi(ctx, req.AccountID)
		if errors.Is(err, credencial.ErrNaoConfigurada) {
			return gen.TestUazapiConnection200JSONResponse(falhaUazapi("Servidor uazapi não configurado nesta conta.")), nil
		}
		if err != nil {
			return nil, transport.Interno(err)
		}
		if url == "" {
			url = dados.URL
		}
		if admin == "" {
			admin = dados.AdminToken
		}
	}
	if url == "" || admin == "" {
		return gen.TestUazapiConnection200JSONResponse(falhaUazapi("Informe o endereço e o admin token do servidor.")), nil
	}

	n, msg := contarInstanciasUazapi(ctx, url, admin)
	if msg != "" {
		return gen.TestUazapiConnection200JSONResponse(falhaUazapi(msg)), nil
	}
	return gen.TestUazapiConnection200JSONResponse(gen.UazapiTestResponse{Ok: true, Instances: &n}), nil
}

// ---------------------------------------------------------------- saída

// contarModelosOpenAI devolve o número de modelos e, em falha, uma mensagem de
// usuário ("" quando deu certo). A mensagem vira o campo Error da resposta.
func contarModelosOpenAI(ctx context.Context, base, chave string) (int, string) {
	// A mesma resolução de chamarChatOpenAI e de NovoOpenAI: vazia cai no
	// endpoint público. Era o último egresso à OpenAI com URL fixa — com um
	// gateway configurado, o botão "testar conexão" batia direto na OpenAI e
	// acusava "chave recusada" enquanto o resto da IA funcionava: o
	// diagnóstico mentia para o operador.
	if strings.TrimSpace(base) == "" {
		base = "https://api.openai.com/v1"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(base, "/")+"/models", nil)
	if err != nil {
		return 0, "Não foi possível montar a chamada à OpenAI."
	}
	req.Header.Set("Authorization", "Bearer "+chave)
	resp, err := clienteTeste.Do(req)
	if err != nil {
		return 0, "Não foi possível falar com a OpenAI."
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusUnauthorized {
		return 0, "Chave recusada pela OpenAI."
	}
	if resp.StatusCode != http.StatusOK {
		return 0, "A OpenAI respondeu com erro."
	}
	var corpo struct {
		Data []struct{} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&corpo); err != nil {
		return 0, "Resposta da OpenAI em formato inesperado."
	}
	return len(corpo.Data), ""
}

// contarInstanciasUazapi devolve o número de instâncias e, em falha, uma
// mensagem de usuário ("" quando deu certo).
func contarInstanciasUazapi(ctx context.Context, url, adminToken string) (int, string) {
	endereco := strings.TrimRight(url, "/") + "/instance/all"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endereco, nil)
	if err != nil {
		return 0, "Endereço do servidor uazapi inválido."
	}
	req.Header.Set("admintoken", adminToken)
	resp, err := clienteTeste.Do(req)
	if err != nil {
		return 0, "Não foi possível falar com o servidor uazapi."
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return 0, "Admin token recusado pelo servidor."
	}
	if resp.StatusCode != http.StatusOK {
		return 0, "O servidor uazapi respondeu com erro."
	}
	// GET /instance/all devolve um array de instâncias.
	var instancias []json.RawMessage
	if err := json.NewDecoder(resp.Body).Decode(&instancias); err != nil {
		return 0, "Resposta do servidor uazapi em formato inesperado."
	}
	return len(instancias), ""
}

func falhaOpenAI(msg string) gen.OpenaiTestResponse {
	return gen.OpenaiTestResponse{Ok: false, Error: &msg}
}

func falhaUazapi(msg string) gen.UazapiTestResponse {
	return gen.UazapiTestResponse{Ok: false, Error: &msg}
}
