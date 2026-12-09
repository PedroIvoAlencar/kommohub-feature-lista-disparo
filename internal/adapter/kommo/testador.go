package kommo

import (
	"context"
	"log/slog"

	"github.com/agenciabs7/kommohub/internal/domain/account"
	"github.com/agenciabs7/kommohub/internal/platform/ratelimit"
)

// Testador confere um par subdomínio/token contra o Kommo antes de a conta
// existir.
//
// O wizard precisa validar credenciais de uma conta que ainda não foi criada,
// então não há um Client de conta para instanciar. Este adapter monta um
// cliente descartável só para a chamada de teste.
type Testador struct {
	limiter *ratelimit.Limiter
	log     *slog.Logger
}

func NovoTestador(l *ratelimit.Limiter, log *slog.Logger) *Testador {
	return &Testador{limiter: l, log: log}
}

func (t *Testador) Testar(ctx context.Context, subdominio, token string) (account.Retrato, error) {
	// A chave do limite usa o subdomínio: ainda não há id de conta, e é o
	// subdomínio que identifica o alvo do lado do Kommo.
	return New(subdominio, token, t.limiter, "wizard:"+subdominio, t.log).Testar(ctx)
}
