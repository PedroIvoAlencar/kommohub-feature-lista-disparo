package conversa

import (
	"context"

	"github.com/google/uuid"
)

// AutorizadorDeConta adapta o serviço de contas à porta que este pacote precisa.
//
// O serviço de conta já sabe resolver o papel do usuário; aqui só amarramos a
// forma que o inbox espera. Fica como função em vez de importar o pacote conta
// direto, para não criar dependência entre dois domínios.
type AutorizadorFunc func(ctx context.Context, usuarioID, contaID uuid.UUID) error

func (f AutorizadorFunc) AutorizarLeitura(ctx context.Context, usuarioID, contaID uuid.UUID) error {
	return f(ctx, usuarioID, contaID)
}
