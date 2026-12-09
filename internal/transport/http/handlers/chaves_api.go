package handlers

import (
	"context"
	"errors"

	"github.com/google/uuid"

	"github.com/agenciabs7/kommohub/api/gen"
	"github.com/agenciabs7/kommohub/internal/domain/chaveapi"
	"github.com/agenciabs7/kommohub/internal/platform/auth"
	transport "github.com/agenciabs7/kommohub/internal/transport/http"
)

// Gestão das chaves de API da conta. Só o admin da conta, e precisa ser
// membro dela: a chave age em nome de quem a criou, e um super admin de fora
// da conta criaria uma chave que a autorização dos handlers recusaria.
// Nenhuma destas rotas aceita chave (o contrato não as marca com apiKeyAuth):
// uma chave não cria outra.

func (s *Servidor) exigirAdminDaConta(ctx context.Context, contaID uuid.UUID) (*authClaims, error) {
	claims, err := exigirClaims(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.contas.AutorizarAdmin(ctx, claims.UserID, contaID); err != nil {
		return nil, erroDeConta(err)
	}
	return claims, nil
}

func (s *Servidor) ListAPIKeys(ctx context.Context, req gen.ListAPIKeysRequestObject) (gen.ListAPIKeysResponseObject, error) {
	if s.chaves == nil {
		return s.NaoImplementado.ListAPIKeys(ctx, req)
	}
	if _, err := s.exigirAdminDaConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	chaves, err := s.chaves.Listar(ctx, req.AccountID)
	if err != nil {
		return nil, transport.Interno(err)
	}
	out := make([]gen.APIKey, 0, len(chaves))
	for _, c := range chaves {
		out = append(out, chaveDoContrato(c))
	}
	return gen.ListAPIKeys200JSONResponse(out), nil
}

func (s *Servidor) CreateAPIKey(ctx context.Context, req gen.CreateAPIKeyRequestObject) (gen.CreateAPIKeyResponseObject, error) {
	if s.chaves == nil {
		return s.NaoImplementado.CreateAPIKey(ctx, req)
	}
	claims, err := s.exigirAdminDaConta(ctx, req.AccountID)
	if err != nil {
		return nil, err
	}
	if req.Body == nil {
		return nil, transport.BadRequest("Informe o nome e o papel da chave.")
	}
	c, segredo, err := s.chaves.Criar(ctx, req.AccountID, claims.UserID, req.Body.Name, auth.Role(req.Body.Role))
	if err != nil {
		return nil, erroDeChave(err)
	}
	k := chaveDoContrato(c)
	return gen.CreateAPIKey201JSONResponse{
		ID:            k.ID,
		AccountID:     k.AccountID,
		Name:          k.Name,
		Role:          k.Role,
		Hint:          k.Hint,
		CreatedByName: k.CreatedByName,
		CreatedAt:     k.CreatedAt,
		LastUsedAt:    k.LastUsedAt,
		Secret:        segredo,
	}, nil
}

func (s *Servidor) RevokeAPIKey(ctx context.Context, req gen.RevokeAPIKeyRequestObject) (gen.RevokeAPIKeyResponseObject, error) {
	if s.chaves == nil {
		return s.NaoImplementado.RevokeAPIKey(ctx, req)
	}
	if _, err := s.exigirAdminDaConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	if err := s.chaves.Revogar(ctx, req.AccountID, req.APIKeyID); err != nil {
		return nil, erroDeChave(err)
	}
	return gen.RevokeAPIKey204Response{}, nil
}

func chaveDoContrato(c chaveapi.Chave) gen.APIKey {
	return gen.APIKey{
		ID:            c.ID,
		AccountID:     c.ContaID,
		Name:          c.Nome,
		Role:          gen.APIKeyRole(c.Papel),
		Hint:          c.Dica,
		CreatedByName: c.CriadaPorNome,
		CreatedAt:     c.CriadaEm,
		LastUsedAt:    c.UltimoUsoEm,
	}
}

func erroDeChave(err error) error {
	switch {
	case errors.Is(err, chaveapi.ErrNomeObrigatorio), errors.Is(err, chaveapi.ErrNomeLongo):
		return transport.Invalido(map[string]string{"name": err.Error()})
	case errors.Is(err, chaveapi.ErrPapelInvalido):
		return transport.Invalido(map[string]string{"role": err.Error()})
	case errors.Is(err, chaveapi.ErrLimite):
		return transport.Conflict("limite_de_chaves", err.Error())
	case errors.Is(err, chaveapi.ErrNaoEncontrada):
		return transport.NotFound(err.Error())
	default:
		return transport.Interno(err)
	}
}

// AutenticadorDeChave adapta o serviço de chaves à porta do transport, que não
// importa o domínio. Chave inexistente ou revogada é "não autenticado", não
// erro. Nulo (schema alvo) desliga as chaves.
func AutenticadorDeChave(chaves *chaveapi.Servico) transport.AutenticadorDeChave {
	if chaves == nil {
		return nil
	}
	return func(ctx context.Context, segredo string) (transport.IdentidadeDaChave, bool, error) {
		id, err := chaves.Autenticar(ctx, segredo)
		if errors.Is(err, chaveapi.ErrInvalida) {
			return transport.IdentidadeDaChave{}, false, nil
		}
		if err != nil {
			return transport.IdentidadeDaChave{}, false, err
		}
		return transport.IdentidadeDaChave{
			ChaveID:   id.ChaveID,
			ContaID:   id.ContaID,
			UsuarioID: id.CriadaPor,
			SoLeitura: !id.Papel.PodeEscrever(),
		}, true, nil
	}
}
