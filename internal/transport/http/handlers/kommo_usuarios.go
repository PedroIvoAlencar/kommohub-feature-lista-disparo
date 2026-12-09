package handlers

import (
	"context"

	"github.com/agenciabs7/kommohub/api/gen"
)

// Usuários do Kommo — a equipe que pode receber um direcionamento.
//
// Leitura AO VIVO no CRM, como leads e contatos, e pelo mesmo motivo: gente
// entra e sai do time sem avisar, e um espelho local desatualizado ofereceria
// na tela alguém que já não trabalha lá. O que a regra grava é o id; o nome
// vai junto só para exibir.

// ListKommoUsers lista a equipe do CRM da conta.
func (s *Servidor) ListKommoUsers(ctx context.Context, req gen.ListKommoUsersRequestObject) (gen.ListKommoUsersResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}

	// O 424 destes dois caminhos não é um erro nosso a propagar, e sim a resposta
	// certa: falta uma dependência da conta. O linter reclama de devolver nil no
	// lugar do err (nilerr) — aqui é deliberado, e o err vai para o log em vez de
	// para o cliente, que não tem o que fazer com o texto do driver.
	kc, err := s.clienteKommo(ctx, req.AccountID)
	if err != nil {
		s.log.InfoContext(ctx, "usuários do Kommo pedidos numa conta sem CRM", "conta", req.AccountID, "err", err)
		return gen.ListKommoUsers424JSONResponse{
			Code:  "kommo_not_configured",
			Error: "Configure o token do Kommo desta conta em Configurações para escolher um responsável.",
		}, nil //nolint:nilerr // 424 é a resposta, não a falha
	}

	usuarios, err := kc.ListarUsuarios(ctx)
	if err != nil {
		s.log.WarnContext(ctx, "não consegui listar os usuários no Kommo", "conta", req.AccountID, "err", err)
		return gen.ListKommoUsers424JSONResponse{
			Code:  "kommo_unavailable",
			Error: "Não consegui ler a equipe no Kommo. Confira se o token desta conta ainda é válido.",
		}, nil //nolint:nilerr // 424 é a resposta, não a falha
	}

	itens := make([]gen.KommoUser, 0, len(usuarios))
	for _, u := range usuarios {
		item := gen.KommoUser{ID: u.ExternoID, Name: u.Nome}
		if u.Email != "" {
			email := u.Email
			item.Email = &email
		}
		itens = append(itens, item)
	}
	return gen.ListKommoUsers200JSONResponse{Items: itens}, nil
}
