package handlers

import (
	"context"
	"time"

	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/agenciabs7/kommohub/internal/domain/acesso"
	transport "github.com/agenciabs7/kommohub/internal/transport/http"
)

// origemDo extrai o IP e o user agent que o middleware guardou no contexto.
//
// Ficam registrados no refresh token: é o que permite mostrar as sessões ativas
// ao usuário e investigar um vazamento depois.
func origemDo(ctx context.Context) acesso.Origem {
	ip, ua := transport.OrigemDo(ctx)
	return acesso.Origem{IP: ip, UserAgent: ua}
}

// openapiEmail converte para o tipo que o gerador usa no contrato.
// openapiData converte para o tipo de data do contrato (só o dia, sem hora).
func openapiData(t time.Time) openapi_types.Date {
	return openapi_types.Date{Time: t}
}

func openapiEmail(s string) openapi_types.Email {
	return openapi_types.Email(s)
}
