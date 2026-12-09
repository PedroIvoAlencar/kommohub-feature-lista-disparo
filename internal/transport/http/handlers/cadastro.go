package handlers

import (
	"context"
	"errors"

	"github.com/agenciabs7/kommohub/api/gen"
	"github.com/agenciabs7/kommohub/internal/domain/acesso"
	transport "github.com/agenciabs7/kommohub/internal/transport/http"
)

// SignUpUser é a porta de entrada de quem a gente nunca viu.
//
// Rota pública. Duas coisas a manter em mente ao mexer aqui:
//
//  1. quem se cadastra vira admin da própria organização, NUNCA super admin —
//     a regra mora no domínio, e o único INSERT de usuário do cadastro não passa
//     is_super_admin de propósito;
//  2. as respostas de erro não distinguem "e-mail já existe" de "e-mail
//     recusado". Distinguir transforma a rota num oráculo que confirma quais
//     endereços têm conta aqui — de graça e sem autenticação.
func (s *Servidor) SignUpUser(ctx context.Context, req gen.SignUpUserRequestObject) (gen.SignUpUserResponseObject, error) {
	if req.Body == nil {
		return nil, transport.BadRequest("Preencha nome, empresa, e-mail e senha.")
	}

	sessao, err := s.acesso.Cadastrar(ctx,
		req.Body.Name, req.Body.Company, string(req.Body.Email), req.Body.Password,
		origemDo(ctx))

	switch {
	case errors.Is(err, acesso.ErrEmailEmUso):
		// 409 com texto que serve para os dois casos. Quem realmente tem conta
		// segue o caminho de "entrar" e descobre por lá; quem está sondando não
		// aprende nada.
		return gen.SignUpUser409JSONResponse{
			ConflictJSONResponse: gen.ConflictJSONResponse{
				Error: "Não foi possível criar a conta com este e-mail. Se já tem cadastro, entre pela tela de acesso.",
				Code:  "signup_rejected",
			},
		}, nil

	case errors.Is(err, acesso.ErrSenhaFraca),
		errors.Is(err, acesso.ErrNomeVazio),
		errors.Is(err, acesso.ErrEmpresaVazia),
		errors.Is(err, acesso.ErrEmailInvalido):
		// A mensagem do domínio é escrita para ser lida por quem preencheu o
		// formulário, então vai inteira para a tela.
		return gen.SignUpUser422JSONResponse{
			UnprocessableEntityJSONResponse: gen.UnprocessableEntityJSONResponse{
				Error: err.Error(),
				Code:  "invalid_signup",
			},
		}, nil

	case errors.Is(err, acesso.ErrCadastroIndisponivel):
		return nil, transport.Forbidden("O cadastro não está aberto nesta instalação. Fale com quem administra o painel.")

	case err != nil:
		return nil, transport.Interno(err)
	}

	cookie := s.cookieRefresh(sessao.RefreshToken, int(sessao.RefreshValidade.Seconds()))
	return gen.SignUpUser201JSONResponse{
		Body:    respostaDeSessao(sessao),
		Headers: gen.SignUpUser201ResponseHeaders{SetCookie: &cookie},
	}, nil
}
