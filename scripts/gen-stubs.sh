#!/usr/bin/env bash
# Gera a base NaoImplementado a partir da StrictServerInterface do código gerado.
#
# Sem ela, cada operação nova no contrato quebraria o build do servidor até
# alguém escrever o handler. Com ela, o contrato pode crescer e a rota ainda não
# implementada responde 501 — que é diferente de 404 e diz a verdade.
set -euo pipefail
cd "$(dirname "$0")/.."

GEN=api/gen/api.gen.go
OUT=internal/transport/http/handlers/naoimplementado.gen.go

awk '/^type StrictServerInterface interface \{/,/^\}/' "$GEN" \
  | grep -oE '^\t[A-Za-z0-9]+\(ctx context\.Context, request [A-Za-z0-9]+RequestObject\) \([A-Za-z0-9]+ResponseObject, error\)' \
  | sed 's/^\t//' > /tmp/kh-stub-sigs.txt

{
  cat <<'HEADER'
// Code generated por scripts/gen-stubs.sh — NÃO EDITE À MÃO.
//
// Base que satisfaz StrictServerInterface respondendo 501 em toda operação.
// O servidor real embute esta struct e sobrescreve o que já está implementado,
// de modo que o contrato pode crescer sem quebrar o build — e uma rota ainda
// não escrita responde "não implementado", que é diferente de 404 e diz a verdade.
//
// Regerar depois de mexer em api/openapi.yaml: make gen-stubs
package handlers

import (
	"context"
	"net/http"

	"github.com/agenciabs7/kommohub/api/gen"
	transport "github.com/agenciabs7/kommohub/internal/transport/http"
)

// NaoImplementado responde 501 em tudo.
type NaoImplementado struct{}

func pendente(op string) error {
	return &transport.ErroAPI{
		Status:  http.StatusNotImplemented,
		Code:    "not_implemented",
		Msg:     "Esta funcionalidade ainda não está disponível nesta versão.",
		Details: map[string]string{"operation": op},
	}
}
HEADER

  while IFS= read -r sig; do
    name="${sig%%(*}"
    qualificada=$(echo "$sig" | sed -E "s/([A-Za-z0-9]+(Request|Response)Object)/gen.\1/g")
    printf "\nfunc (NaoImplementado) %s {\n\treturn nil, pendente(\"%s\")\n}\n" "$qualificada" "$name"
  done < /tmp/kh-stub-sigs.txt
} > "$OUT"

gofmt -w "$OUT"
echo "gerados $(grep -c '^func (NaoImplementado)' "$OUT") stubs em $OUT"
