package integracao

import (
	"log/slog"
	"strings"

	dominio "github.com/agenciabs7/kommohub/internal/domain/integracao"
)

// tamanhoMinimoDoSegredo: o segredo assina tudo o que entra e sai entre o
// núcleo e o serviço. Curto demais é adivinhável; o Coolify gera 64.
const tamanhoMinimoDoSegredo = 32

// MontarRegistro registra cada integração configurada (slug → endereço
// interno). Uma integração sem segredo, ou com segredo curto, fica de fora
// com aviso — conversa sem assinatura não existe, e subir sem ela seria
// aceitar evento de qualquer um.
func MontarRegistro(enderecos map[string]string, segredoDe func(slug string) string, log *slog.Logger) *dominio.Registro {
	r := dominio.NovoRegistro()
	for slug, base := range enderecos {
		slug, base = strings.TrimSpace(slug), strings.TrimSpace(base)
		if slug == "" || base == "" {
			continue
		}
		segredo := strings.TrimSpace(segredoDe(slug))
		if len(segredo) < tamanhoMinimoDoSegredo {
			log.Warn("integração configurada sem segredo (ou com segredo curto); fica desligada",
				"integracao", slug, "variavel", "SEGREDO_INTEGRACAO_"+strings.ToUpper(slug))
			continue
		}
		r.Registrar(Novo(slug, base, []byte(segredo)), []byte(segredo))
		log.Info("integração ligada nesta instalação", "integracao", slug, "endereco", base)
	}
	return r
}
