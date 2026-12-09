package handlers

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	"github.com/agenciabs7/kommohub/api/gen"
	"github.com/agenciabs7/kommohub/internal/domain/acesso"
	transport "github.com/agenciabs7/kommohub/internal/transport/http"
)

// LoginUser autentica e abre a sessão.
func (s *Servidor) LoginUser(ctx context.Context, req gen.LoginUserRequestObject) (gen.LoginUserResponseObject, error) {
	if req.Body == nil {
		return nil, transport.BadRequest("Informe e-mail e senha.")
	}

	lembrar := req.Body.RememberMe != nil && *req.Body.RememberMe

	sessao, err := s.acesso.Login(ctx, string(req.Body.Email), req.Body.Password, lembrar, origemDo(ctx))
	switch {
	case errors.Is(err, acesso.ErrCredenciaisInvalidas):
		return gen.LoginUser401JSONResponse{
			UnauthorizedJSONResponse: gen.UnauthorizedJSONResponse{
				Error: err.Error(),
				Code:  "invalid_credentials",
			},
		}, nil

	case errors.Is(err, acesso.ErrContaTravada):
		// 429 e não 401: o problema não é a credencial, é a frequência. A
		// distinção importa para o painel mostrar a mensagem certa.
		espera := 60
		return gen.LoginUser429JSONResponse{
			TooManyRequestsJSONResponse: gen.TooManyRequestsJSONResponse{
				Body: gen.Error{
					Error: "Muitas tentativas. Aguarde alguns minutos e tente de novo.",
					Code:  "account_locked",
				},
				Headers: gen.TooManyRequestsResponseHeaders{RetryAfter: &espera},
			},
		}, nil

	case err != nil:
		return nil, transport.Interno(err)
	}

	if sessao.MFAPendente {
		// Sem par de tokens ainda: só o mfa_token vai, e nenhum cookie é emitido
		// (a sessão só nasce depois do /auth/mfa/verify).
		return gen.LoginUser200JSONResponse{
			Body: gen.LoginResponse{
				MfaRequired: true,
				MfaToken:    &sessao.MFAToken,
			},
		}, nil
	}

	cookie := s.cookieRefresh(sessao.RefreshToken, int(sessao.RefreshValidade.Seconds()))
	return gen.LoginUser200JSONResponse{
		Body:    respostaDeSessao(sessao),
		Headers: gen.LoginUser200ResponseHeaders{SetCookie: &cookie},
	}, nil
}

// RefreshToken troca o refresh por um par novo, rotacionando.
//
// A fonte preferida do token é o cookie httpOnly (o navegador o reenvia sozinho);
// o corpo `refresh_token` fica como alternativa para clientes programáticos. Sem
// nenhum dos dois, é uma sessão que não existe — 401.
func (s *Servidor) RefreshToken(ctx context.Context, req gen.RefreshTokenRequestObject) (gen.RefreshTokenResponseObject, error) {
	token := ""
	if req.Params.KhRefresh != nil {
		token = *req.Params.KhRefresh
	}
	if token == "" && req.Body != nil {
		token = req.Body.RefreshToken
	}

	sessaoExpirada := gen.RefreshToken401JSONResponse{
		UnauthorizedJSONResponse: gen.UnauthorizedJSONResponse{
			Error: "Sessão expirada. Faça login novamente.",
			Code:  "invalid_refresh_token",
		},
	}
	if token == "" {
		return sessaoExpirada, nil
	}

	sessao, err := s.acesso.Renovar(ctx, token, origemDo(ctx))
	if errors.Is(err, acesso.ErrRefreshInvalido) {
		return sessaoExpirada, nil
	}
	if err != nil {
		return nil, transport.Interno(err)
	}

	cookie := s.cookieRefresh(sessao.RefreshToken, int(sessao.RefreshValidade.Seconds()))
	return gen.RefreshToken200JSONResponse{
		Body: gen.TokenPair{
			AccessToken:  sessao.AccessToken,
			RefreshToken: sessao.RefreshToken,
			ExpiresIn:    int(sessao.ExpiraEm.Seconds()),
			TokenType:    gen.TokenPairTokenTypeBearer,
		},
		Headers: gen.RefreshToken200ResponseHeaders{SetCookie: &cookie},
	}, nil
}

// LogoutUser encerra a sessão.
func (s *Servidor) LogoutUser(ctx context.Context, req gen.LogoutUserRequestObject) (gen.LogoutUserResponseObject, error) {
	token := ""
	if req.Params.KhRefresh != nil {
		token = *req.Params.KhRefresh
	}
	if token == "" && req.Body != nil {
		token = req.Body.RefreshToken
	}
	if token != "" {
		if err := s.acesso.Sair(ctx, token); err != nil {
			return nil, transport.Interno(err)
		}
	}
	// Expira o cookie no navegador de todo jeito (mesmo sem token: pode estar
	// revogado ou já vencido). O cliente descarta o access, e a sessão morre.
	limpar := s.cookieRefresh("", -1)
	return gen.LogoutUser204Response{
		Headers: gen.LogoutUser204ResponseHeaders{SetCookie: &limpar},
	}, nil
}

// ForgotPassword dispara o e-mail de redefinição.
//
// Responde 202 sempre, exista ou não o e-mail. Confirmar quais endereços têm
// conta é exatamente o que um atacante quer descobrir antes de tentar senhas.
func (s *Servidor) ForgotPassword(ctx context.Context, req gen.ForgotPasswordRequestObject) (gen.ForgotPasswordResponseObject, error) {
	if req.Body == nil {
		return nil, transport.BadRequest("Informe o e-mail.")
	}

	token, err := s.acesso.SolicitarReset(ctx, string(req.Body.Email), origemDo(ctx).IP)
	if err != nil {
		return nil, transport.Interno(err)
	}

	if token != "" {
		// FASE 1 (pendente): enfileirar o envio do e-mail. Até lá, o link sai no
		// log em desenvolvimento — é o que permite testar o fluxo com o mailpit
		// antes do worker de e-mail existir.
		s.log.InfoContext(ctx, "link de redefinição gerado",
			slog.String("email", string(req.Body.Email)),
			slog.String("token", token),
		)
	}

	return gen.ForgotPassword202Response{}, nil
}

// ResetPassword consome o link e troca a senha.
func (s *Servidor) ResetPassword(ctx context.Context, req gen.ResetPasswordRequestObject) (gen.ResetPasswordResponseObject, error) {
	if req.Body == nil {
		return nil, transport.BadRequest("Informe o token e a senha nova.")
	}

	err := s.acesso.RedefinirSenha(ctx, req.Body.Token, req.Body.Password)
	switch {
	case errors.Is(err, acesso.ErrSenhaFraca):
		return nil, transport.Invalido(map[string]string{
			"password": err.Error(),
		})

	case errors.Is(err, acesso.ErrResetInvalido), errors.Is(err, acesso.ErrResetExpirado):
		return gen.ResetPassword400JSONResponse{
			BadRequestJSONResponse: gen.BadRequestJSONResponse{
				Error: "Este link não vale mais. Peça a redefinição de novo.",
				Code:  "invalid_reset_token",
			},
		}, nil

	case err != nil:
		return nil, transport.Interno(err)
	}

	return gen.ResetPassword204Response{}, nil
}

// GetCurrentUser devolve quem está autenticado.
func (s *Servidor) GetCurrentUser(ctx context.Context, _ gen.GetCurrentUserRequestObject) (gen.GetCurrentUserResponseObject, error) {
	claims, ok := transport.ClaimsDo(ctx)
	if !ok {
		return nil, &transport.ErroAPI{
			Status: http.StatusUnauthorized,
			Code:   "unauthorized",
			Msg:    "Faça login para continuar.",
		}
	}

	u, err := s.acesso.BuscarUsuario(ctx, claims.UserID)
	if errors.Is(err, acesso.ErrNaoEncontrado) {
		// O token é válido mas o usuário sumiu (desativado, apagado). Tratar como
		// não autenticado faz o cliente deslogar, que é o comportamento correto.
		return nil, &transport.ErroAPI{
			Status: http.StatusUnauthorized,
			Code:   "unauthorized",
			Msg:    "Sessão inválida. Faça login novamente.",
		}
	}
	if err != nil {
		return nil, transport.Interno(err)
	}

	return gen.GetCurrentUser200JSONResponse(paraUsuarioDoContrato(u)), nil
}

// ---------------------------------------------------------------- auxiliares

// nomeCookieRefresh é o cookie httpOnly que carrega o refresh token. O front
// nunca o lê (é o ponto): o navegador o reenvia sozinho em /auth/refresh.
const nomeCookieRefresh = "kh_refresh"

// cookieRefresh monta o valor do header Set-Cookie do refresh token.
//
// maxAge > 0 emite o cookie com esse tempo de vida (em segundos); maxAge < 0 o
// expira (logout). Path fica restrito a /api/auth para só as rotas de sessão o
// receberem; HttpOnly impede o JavaScript de lê-lo (defesa contra XSS); Secure
// só em produção (em localhost sem TLS o navegador descartaria um cookie Secure);
// SameSite=Strict dispensa CSRF token enquanto SPA e API forem same-site.
func (s *Servidor) cookieRefresh(valor string, maxAge int) string {
	// Secure é condicional de propósito — em dev (localhost sem TLS) um cookie
	// Secure seria descartado; HttpOnly e SameSite=Strict ficam sempre ligados.
	c := &http.Cookie{ //nolint:gosec // G124: Secure condicional por ambiente
		Name:     nomeCookieRefresh,
		Value:    valor,
		Path:     "/api/auth",
		HttpOnly: true,
		Secure:   s.cookieSeguro,
		SameSite: http.SameSiteStrictMode,
		MaxAge:   maxAge,
	}
	return c.String()
}

func respostaDeSessao(s acesso.Sessao) gen.LoginResponse {
	access, refresh := s.AccessToken, s.RefreshToken
	expira := int(s.ExpiraEm.Seconds())
	tipo := gen.LoginResponseTokenTypeBearer
	usuario := paraUsuarioDoContrato(s.Usuario)

	return gen.LoginResponse{
		MfaRequired:  false,
		AccessToken:  &access,
		RefreshToken: &refresh,
		ExpiresIn:    &expira,
		TokenType:    &tipo,
		User:         &usuario,
	}
}

func paraUsuarioDoContrato(u acesso.Usuario) gen.User {
	orgID := u.OrgID
	return gen.User{
		ID:           u.ID,
		OrgID:        &orgID,
		Email:        openapiEmail(u.Email),
		Name:         u.Nome,
		IsSuperAdmin: u.SuperAdmin,
		MfaEnabled:   u.MFAAtivo,
		CreatedAt:    u.CriadoEm,
	}
}
