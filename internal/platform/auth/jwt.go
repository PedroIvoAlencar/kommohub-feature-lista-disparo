package auth

import (
	"errors"
	"fmt"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
)

var (
	ErrTokenInvalido = errors.New("token inválido")
	ErrTokenExpirado = errors.New("token expirado")
)

// Role é o papel do usuário dentro de uma conta.
// Espelha o enum user_role do banco.
type Role string

const (
	RoleAdmin    Role = "admin"
	RoleOperator Role = "operator"
	RoleViewer   Role = "viewer"
)

// PodeEscrever diz se o papel altera dados. O v1 só descobria isso levando 403
// da API; aqui a resposta está disponível para o servidor decidir antes e para
// a UI esconder o que não cabe (lacuna 24 do plano).
func (r Role) PodeEscrever() bool { return r == RoleAdmin || r == RoleOperator }
func (r Role) EhAdmin() bool      { return r == RoleAdmin }

// Claims é o conteúdo do access token.
//
// Note que o token não carrega a lista de contas do usuário: ela muda, e um
// token de 15 minutos com autorização embutida fica velho. O token identifica
// quem é; o que essa pessoa pode fazer em qual conta é resolvido por request,
// com cache no Redis.
type Claims struct {
	jwt.RegisteredClaims
	UserID       uuid.UUID `json:"uid"`
	OrgID        uuid.UUID `json:"org"`
	Email        string    `json:"email"`
	IsSuperAdmin bool      `json:"sa,omitempty"`
}

// Issuer emite e valida os access tokens.
type Issuer struct {
	secret     []byte
	accessTTL  time.Duration
	refreshTTL time.Duration
}

func NewIssuer(secret string, accessTTL, refreshTTL time.Duration) *Issuer {
	return &Issuer{secret: []byte(secret), accessTTL: accessTTL, refreshTTL: refreshTTL}
}

func (i *Issuer) AccessTTL() time.Duration  { return i.accessTTL }
func (i *Issuer) RefreshTTL() time.Duration { return i.refreshTTL }

// IssueAccess emite um access token de vida curta.
func (i *Issuer) IssueAccess(userID, orgID uuid.UUID, email string, superAdmin bool) (string, error) {
	now := time.Now()
	claims := Claims{
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   userID.String(),
			Issuer:    "kommohub",
			IssuedAt:  jwt.NewNumericDate(now),
			NotBefore: jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(i.accessTTL)),
			ID:        uuid.NewString(),
		},
		UserID:       userID,
		OrgID:        orgID,
		Email:        email,
		IsSuperAdmin: superAdmin,
	}

	token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(i.secret)
	if err != nil {
		return "", fmt.Errorf("assinando access token: %w", err)
	}
	return token, nil
}

// Parse valida a assinatura e o prazo, e devolve as claims.
func (i *Issuer) Parse(token string) (*Claims, error) {
	var claims Claims

	_, err := jwt.ParseWithClaims(token, &claims, func(t *jwt.Token) (any, error) {
		if _, ok := t.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, fmt.Errorf("método de assinatura inesperado: %v", t.Header["alg"])
		}
		return i.secret, nil
	}, jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}), jwt.WithIssuer("kommohub"))

	switch {
	case errors.Is(err, jwt.ErrTokenExpired):
		return nil, ErrTokenExpirado
	case err != nil:
		return nil, ErrTokenInvalido
	}
	return &claims, nil
}

// ---------------------------------------------------------------- refresh sem estado

// tipoRefresh separa o refresh do access token. Sem esta marca, um access
// token roubado serviria para renovar a sessão indefinidamente.
const tipoRefresh = "refresh"

// IssueRefresh emite um refresh token assinado, sem guardar nada.
//
// É o modelo que o v1 usa e que o banco de produção impõe: não existe tabela
// refresh_tokens. O custo é não haver revogação nem detecção de reuso — quem
// tiver o token o usa até expirar. A alternativa com estado está implementada
// e espera a migration; ver docs/decisoes.md, decisão 8.
func (i *Issuer) IssueRefresh(userID uuid.UUID, validade time.Duration) (string, error) {
	now := time.Now()
	if validade <= 0 {
		validade = i.refreshTTL
	}

	claims := Claims{
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   userID.String(),
			Issuer:    "kommohub",
			Audience:  jwt.ClaimStrings{tipoRefresh},
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(validade)),
			ID:        uuid.NewString(),
		},
		UserID: userID,
	}

	token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(i.secret)
	if err != nil {
		return "", fmt.Errorf("assinando refresh token: %w", err)
	}
	return token, nil
}

// ParseRefresh valida um refresh token e devolve o id do usuário.
//
// Exige a audiência de refresh: um access token apresentado aqui é recusado.
func (i *Issuer) ParseRefresh(token string) (uuid.UUID, error) {
	var claims Claims

	_, err := jwt.ParseWithClaims(token, &claims, func(t *jwt.Token) (any, error) {
		if _, ok := t.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, fmt.Errorf("método de assinatura inesperado: %v", t.Header["alg"])
		}
		return i.secret, nil
	},
		jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}),
		jwt.WithIssuer("kommohub"),
		jwt.WithAudience(tipoRefresh),
	)

	switch {
	case errors.Is(err, jwt.ErrTokenExpired):
		return uuid.Nil, ErrTokenExpirado
	case err != nil:
		return uuid.Nil, ErrTokenInvalido
	}
	return claims.UserID, nil
}
