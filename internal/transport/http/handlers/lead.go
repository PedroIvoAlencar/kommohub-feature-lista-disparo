package handlers

import (
	"context"
	"errors"
	"strconv"

	"github.com/google/uuid"

	"github.com/agenciabs7/kommohub/api/gen"
	"github.com/agenciabs7/kommohub/internal/domain/account"
	"github.com/agenciabs7/kommohub/internal/domain/credencial"
	transport "github.com/agenciabs7/kommohub/internal/transport/http"
)

// ---------------------------------------------------------------- auxiliares

// kommoDaConta monta um cliente do Kommo para a conta, decifrando o token.
func (s *Servidor) kommoDaConta(ctx context.Context, usuarioID, contaID uuid.UUID) (account.KommoClient, error) {
	if err := s.conversas.AutorizarLeitura(ctx, usuarioID, contaID); err != nil {
		return nil, err
	}

	dados, err := s.credenciais.Kommo(ctx, contaID)
	if err != nil {
		return nil, err
	}

	return s.novoKommo(dados.Subdominio, dados.Token, contaID.String()), nil
}

func (s *Servidor) subdominioSeguro(ctx context.Context, contaID uuid.UUID) string {
	dados, err := s.credenciais.Kommo(ctx, contaID)
	if err != nil {
		return ""
	}
	return dados.Subdominio
}

// erroDeKommo traduz os erros do CRM e das credenciais para o status certo.
func erroDeKommo(err error) error {
	switch {
	case errors.Is(err, credencial.ErrNaoConfigurada):
		return transport.Conflict("kommo_not_connected",
			"Conecte o Kommo desta conta em Configurações para ver os leads.")

	case errors.Is(err, account.ErrTokenRecusado):
		return transport.Conflict("kommo_token_rejected",
			"O Kommo recusou o token desta conta. Gere um novo em Configurações → Integrações.")

	case errors.Is(err, account.ErrSemPermissaoKommo):
		// A mensagem original diz exatamente o que liberar — 500 a engolia.
		return transport.Conflict("kommo_sem_permissao", err.Error())

	case errors.Is(err, account.ErrNaoEncontrado):
		return transport.NotFound("Este registro não existe mais no Kommo.")

	case errors.Is(err, account.ErrIndisponivel), errors.Is(err, account.ErrLimiteExcedido):
		return &transport.ErroAPI{
			Status: 503, Code: "kommo_unavailable",
			Msg: "O Kommo não respondeu agora. Tente de novo em instantes.",
		}

	default:
		return erroDeConversa(err) // reaproveita a tradução de acesso/404
	}
}

func paraStr(q *gen.Query) string {
	if q == nil {
		return ""
	}
	return *q
}

// int64Str formata um id externo (bigint do Kommo) como string, que é como o
// contrato tipa os external_id.
func int64Str(n int64) string { return strconv.FormatInt(n, 10) }
