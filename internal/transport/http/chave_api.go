package http

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/agenciabs7/kommohub/api/gen"
	"github.com/agenciabs7/kommohub/internal/platform/auth"
	"github.com/agenciabs7/kommohub/internal/platform/telemetry"
)

// Chaves de API: o caminho de um sistema de fora, ao lado do JWT do painel.
//
// Autenticar troca a chave pela identidade, como faz com o JWT. Quem decide o
// que a chave pode é RestringirChave, o único ponto que conhece o operationID.
// Os handlers não sabem que a chave existe: recebem os claims de quem a criou.
// É deliberado — a verificação de papel nos handlers é desigual, e a chave não
// pode depender dela para ser só leitura ou só de uma conta.

const ctxChave ctxKey = "chave_api"

const prefixoDaChave = "kh_"

// IdentidadeDaChave é quem chama com chave. Espelha chaveapi.Identidade sem o
// transport importar o domínio — a mesma razão do AutorizarConta.
type IdentidadeDaChave struct {
	ChaveID   uuid.UUID
	ContaID   uuid.UUID
	UsuarioID uuid.UUID
	SoLeitura bool
}

// AutenticadorDeChave troca o segredo do header pela identidade. ok falso é
// chave inexistente ou revogada; erro é falha de infraestrutura.
type AutenticadorDeChave func(ctx context.Context, segredo string) (id IdentidadeDaChave, ok bool, err error)

// ChaveDo devolve a chave da requisição, quando ela veio com chave.
func ChaveDo(ctx context.Context) (IdentidadeDaChave, bool) {
	c, ok := ctx.Value(ctxChave).(IdentidadeDaChave)
	return c, ok
}

// autenticarComChave é o ramo do Autenticar para tokens kh_. Os claims levam
// o usuário que criou a chave e nunca o super admin: mesmo a chave de um super
// admin não sai da conta em que foi criada.
func autenticarComChave(w http.ResponseWriter, r *http.Request, next http.Handler, log *slog.Logger, chaves AutenticadorDeChave, segredo string) {
	if chaves == nil {
		EscreverErro(w, r, log, &ErroAPI{Status: http.StatusUnauthorized, Code: "invalid_api_key",
			Msg: "Esta instalação não aceita chave de API. Use o login do painel."})
		return
	}
	id, ok, err := chaves(r.Context(), segredo)
	if err != nil {
		EscreverErro(w, r, log, Interno(fmt.Errorf("autenticando chave de API: %w", err)))
		return
	}
	if !ok {
		EscreverErro(w, r, log, &ErroAPI{Status: http.StatusUnauthorized, Code: "invalid_api_key",
			Msg: "Chave de API inválida ou revogada. Gere outra em Configurações › Chaves de API."})
		return
	}
	ctx := context.WithValue(r.Context(), ctxClaims, &auth.Claims{UserID: id.UsuarioID})
	ctx = context.WithValue(ctx, ctxChave, id)
	ctx = telemetry.WithUserID(ctx, id.UsuarioID.String())
	next.ServeHTTP(w, r.WithContext(ctx))
}

// RestringirChave barra a chave fora do que ela pode: operação que o contrato
// não marca com apiKeyAuth, conta que não é a dela, e escrita com chave de
// leitura. Requisição com JWT passa direto.
func RestringirChave(permitidas map[string]bool) gen.StrictMiddlewareFunc {
	return func(f gen.StrictHandlerFunc, operationID string) gen.StrictHandlerFunc {
		aceita := permitidas[strings.ToLower(operationID)]
		return func(ctx context.Context, w http.ResponseWriter, r *http.Request, req any) (any, error) {
			chave, ok := ChaveDo(ctx)
			if !ok {
				return f(ctx, w, r, req)
			}
			if !aceita {
				return nil, &ErroAPI{Status: http.StatusForbidden, Code: "api_key_not_allowed",
					Msg: "Esta operação não aceita chave de API: ela é feita no painel, com login. As que aceitam estão em /docs."}
			}
			// Toda operação liberada vive sob /accounts/{account_id}; sem o
			// parâmetro, ou com outra conta, a resposta é a mesma de conta
			// inexistente — a chave não descobre que outras contas existem.
			conta, err := uuid.Parse(chi.URLParam(r, "account_id"))
			if err != nil || conta != chave.ContaID {
				return nil, NotFound("Conta não encontrada.")
			}
			if chave.SoLeitura && r.Method != http.MethodGet && r.Method != http.MethodHead {
				return nil, &ErroAPI{Status: http.StatusForbidden, Code: "api_key_read_only",
					Msg: "Esta chave é só de leitura. Para criar ou alterar dados, crie uma chave de operação em Configurações › Chaves de API."}
			}
			return f(ctx, w, r, req)
		}
	}
}

var metodosHTTP = map[string]bool{
	"get": true, "put": true, "post": true, "delete": true,
	"options": true, "head": true, "patch": true, "trace": true,
}

// OperacoesComChave lê do contrato embutido no binário as operações que
// declaram apiKeyAuth — os operationIds em minúsculas, que é como o
// RestringirChave compara. Marcar a operação no contrato é o que a libera:
// não existe uma segunda lista para esquecer de atualizar.
func OperacoesComChave() (map[string]bool, error) {
	bruto, err := gen.GetSpecJSON()
	if err != nil {
		return nil, fmt.Errorf("lendo o contrato embutido: %w", err)
	}
	var spec struct {
		Paths map[string]map[string]json.RawMessage `json:"paths"`
	}
	if err := json.Unmarshal(bruto, &spec); err != nil {
		return nil, fmt.Errorf("lendo os paths do contrato: %w", err)
	}
	ops := map[string]bool{}
	for caminho, itens := range spec.Paths {
		for metodo, corpo := range itens {
			if !metodosHTTP[metodo] {
				continue
			}
			var op struct {
				OperationID string                `json:"operationId"`
				Security    []map[string][]string `json:"security"`
			}
			if err := json.Unmarshal(corpo, &op); err != nil {
				return nil, fmt.Errorf("lendo %s %s do contrato: %w", strings.ToUpper(metodo), caminho, err)
			}
			for _, exigencia := range op.Security {
				if _, ok := exigencia["apiKeyAuth"]; ok {
					ops[strings.ToLower(op.OperationID)] = true
				}
			}
		}
	}
	if len(ops) == 0 {
		return nil, errors.New("o contrato embutido não marca nenhuma operação com apiKeyAuth")
	}
	return ops, nil
}
