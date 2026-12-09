package handlers

import (
	"math"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
)

// Traducao entre os UUIDs anuláveis do pgx e os do domínio/contrato.
//
// As colunas nuláveis do schema v1 (conversation_id em summaries e
// enrollments, por exemplo) chegam como pgtype.UUID. O contrato só tem UUID
// não anulável, então um valor ausente vira uuid.Nil — a tela trata como "sem
// conversa vinculada".

func uuidDe(p pgtype.UUID) uuid.UUID {
	if !p.Valid {
		return uuid.Nil
	}
	return uuid.UUID(p.Bytes)
}

func pgUUID(u uuid.UUID) pgtype.UUID {
	return pgtype.UUID{Bytes: u, Valid: true}
}

func pgTimestamptz(t time.Time) pgtype.Timestamptz {
	return pgtype.Timestamptz{Time: t, Valid: true}
}

// i32 converte para int32 com teto e piso. Os valores que passam por aqui
// (paginação, ordem, dias, retenção) cabem folgado; o clamp existe só para a
// troca de tipo ser provadamente segura — sem ele o gosec alarma overflow, e com
// razão em tese.
func i32(n int) int32 {
	switch {
	case n > math.MaxInt32:
		return math.MaxInt32
	case n < math.MinInt32:
		return math.MinInt32
	default:
		return int32(n)
	}
}

// pgUUIDPtr: ponteiro nulo vira NULL no banco.
func pgUUIDPtr(u *uuid.UUID) pgtype.UUID {
	if u == nil {
		return pgtype.UUID{}
	}
	return pgUUID(*u)
}

func i32Ptr(n int) *int32 {
	v := i32(n)
	return &v
}

// paginacao lê page/per_page com os padrões do contrato (1 e 25, teto 100).
func paginacao(page, perPage *int) (pagina, porPagina int) {
	pagina, porPagina = 1, 25
	if page != nil && *page > 0 {
		pagina = *page
	}
	if perPage != nil && *perPage > 0 {
		porPagina = min(*perPage, 100)
	}
	return pagina, porPagina
}
