package http

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
)

// Erro é o corpo de erro que a API devolve. É o mesmo schema Error do
// contrato OpenAPI, e é o único formato — o cliente gerado sabe lê-lo sempre.
type Erro struct {
	// Error é a mensagem em português, pronta para exibir ao usuário.
	Error string `json:"error"`
	// Code é o identificador estável, para o cliente decidir comportamento
	// sem depender do texto.
	Code string `json:"code"`
	// Details traz o detalhamento por campo nas falhas de validação.
	Details map[string]string `json:"details,omitempty"`
}

// ErroAPI carrega o status HTTP junto do erro de domínio, para que as camadas
// de baixo digam o que aconteceu sem importar net/http.
type ErroAPI struct {
	Status  int
	Code    string
	Msg     string
	Details map[string]string
	Wrapped error
}

func (e *ErroAPI) Error() string {
	if e.Wrapped != nil {
		return e.Msg + ": " + e.Wrapped.Error()
	}
	return e.Msg
}

func (e *ErroAPI) Unwrap() error { return e.Wrapped }

// Construtores dos erros que a API realmente devolve.
// As mensagens são as que o usuário lê, então dizem o que fazer, não só o que
// deu errado.

func BadRequest(msg string) *ErroAPI {
	return &ErroAPI{Status: http.StatusBadRequest, Code: "bad_request", Msg: msg}
}

// EhBadRequest diz se o erro é um 400 desta API. Serve a quem processa em LOTE:
// "esta conversa não tem o que resumir" é um pulo legítimo, não uma falha que
// mereça alarme.
func EhBadRequest(err error) bool {
	var e *ErroAPI
	return errors.As(err, &e) && e.Status == http.StatusBadRequest
}

func Unauthorized(msg string) *ErroAPI {
	return &ErroAPI{Status: http.StatusUnauthorized, Code: "unauthorized", Msg: msg}
}

func Forbidden(msg string) *ErroAPI {
	return &ErroAPI{Status: http.StatusForbidden, Code: "forbidden", Msg: msg}
}

// NotFound recebe a frase inteira porque português tem gênero: concatenar
// "não encontrado" a um substantivo produz "Conta não encontrado".
func NotFound(msg string) *ErroAPI {
	return &ErroAPI{Status: http.StatusNotFound, Code: "not_found", Msg: msg}
}

func Conflict(code, msg string) *ErroAPI {
	return &ErroAPI{Status: http.StatusConflict, Code: code, Msg: msg}
}

func Invalido(details map[string]string) *ErroAPI {
	return &ErroAPI{
		Status:  http.StatusUnprocessableEntity,
		Code:    "validation_failed",
		Msg:     "Alguns campos precisam ser corrigidos.",
		Details: details,
	}
}

// Indisponivel é o 503 de quando um serviço de que a operação depende não
// respondeu: diferente do 500, tentar de novo daqui a pouco costuma resolver.
func Indisponivel(msg string, err error) *ErroAPI {
	return &ErroAPI{Status: http.StatusServiceUnavailable, Code: "service_unavailable", Msg: msg, Wrapped: err}
}

func Interno(err error) *ErroAPI {
	return &ErroAPI{
		Status:  http.StatusInternalServerError,
		Code:    "internal_error",
		Msg:     "Algo falhou do nosso lado. Tente de novo em instantes.",
		Wrapped: err,
	}
}

// Erros de pré-condição que o v1 já sinaliza com 409 e que a UI trata:
// faltou a chave da OpenAI, faltaram as diretrizes de auditoria.

func SemChaveOpenAI() *ErroAPI {
	return Conflict("openai_key_missing",
		"Configure a chave da OpenAI desta conta em Configurações › Inteligência artificial para usar a IA.")
}

func SemDiretrizes() *ErroAPI {
	return Conflict("guidelines_missing",
		"Defina as diretrizes de auditoria antes de auditar as conversas.")
}

func OrcamentoExcedido() *ErroAPI {
	return Conflict("budget_exceeded",
		"A conta atingiu o orçamento mensal de IA. Ajuste o limite em Configurações para continuar.")
}

// EscreverErro serializa o erro para o cliente e registra o que for do servidor.
//
// Detalhe importante: só o 5xx vai para o log com a causa completa. Um 404 ou um
// 403 é operação normal e polui o log sem informar nada.
func EscreverErro(w http.ResponseWriter, r *http.Request, log *slog.Logger, err error) {
	var apiErr *ErroAPI
	if !errors.As(err, &apiErr) {
		apiErr = Interno(err)
	}

	if apiErr.Status >= http.StatusInternalServerError {
		log.ErrorContext(r.Context(), "falha no request",
			slog.String("path", r.URL.Path),
			slog.String("method", r.Method),
			slog.String("code", apiErr.Code),
			slog.Any("err", apiErr.Wrapped),
		)
	}

	EscreverJSON(w, apiErr.Status, Erro{
		Error:   apiErr.Msg,
		Code:    apiErr.Code,
		Details: apiErr.Details,
	})
}

// EscreverJSON serializa a resposta. Um 204 não leva corpo.
func EscreverJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if status == http.StatusNoContent || body == nil {
		return
	}
	_ = json.NewEncoder(w).Encode(body)
}
