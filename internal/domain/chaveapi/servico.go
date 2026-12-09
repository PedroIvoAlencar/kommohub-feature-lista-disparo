// Package chaveapi cuida das chaves de API por conta: o jeito de um sistema de
// fora integrar com o KommoHub sem guardar a senha de alguém do painel.
//
// A chave age em nome de quem a criou. Isso é deliberado: as ações dela ficam
// registradas no nome de uma pessoa, e quem perde o acesso à conta leva junto
// as chaves que criou — sem um segundo tipo de usuário para manter.
package chaveapi

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/agenciabs7/kommohub/internal/platform/auth"
	"github.com/agenciabs7/kommohub/internal/platform/crypto"
)

// Prefixo marca a chave no header Authorization. É o que separa uma chave de
// um JWT sem precisar tentar os dois — e o que um scanner de segredos procura
// num repositório vazado.
const Prefixo = "kh_"

// MaxAtivasPorConta existe para uma chave esquecida não virar dezenas: cada
// sistema integrado tem a sua, e o limite obriga a revogar a que saiu de uso.
const MaxAtivasPorConta = 20

const tamMaxNome = 80

var (
	ErrNomeObrigatorio = errors.New("dê um nome à chave para saber depois qual sistema a usa")
	ErrNomeLongo       = fmt.Errorf("o nome da chave passa de %d caracteres — encurte", tamMaxNome)
	ErrPapelInvalido   = errors.New("a chave é de leitura (viewer) ou de operação (operator) — a gestão da conta é só pelo painel, com login")
	ErrLimite          = fmt.Errorf("esta conta já tem %d chaves ativas — revogue uma que saiu de uso antes de criar outra", MaxAtivasPorConta)
	ErrNaoEncontrada   = errors.New("chave não encontrada — ela pode já ter sido revogada")
	ErrInvalida        = errors.New("chave de API inválida ou revogada — gere outra em Configurações › Chaves de API")
)

// Chave é o que o painel lista. O segredo não está aqui: depois de criada, a
// chave só existe como hash.
type Chave struct {
	ID            uuid.UUID
	ContaID       uuid.UUID
	Nome          string
	Papel         auth.Role
	Dica          string
	CriadaPor     uuid.UUID
	CriadaPorNome string
	CriadaEm      time.Time
	UltimoUsoEm   *time.Time
}

// Identidade é quem está chamando a API quando a requisição vem com chave.
type Identidade struct {
	ChaveID   uuid.UUID
	ContaID   uuid.UUID
	CriadaPor uuid.UUID
	Papel     auth.Role
}

// Nova é o que o repositório grava ao criar.
type Nova struct {
	ContaID   uuid.UUID
	Nome      string
	Papel     auth.Role
	Hash      []byte
	Dica      string
	CriadaPor uuid.UUID
}

// Repositorio é a porta para o banco. Revogar devolve false quando não havia
// chave ativa com aquele id na conta; BuscarAtivaPorHash, quando nenhuma
// chave ativa tem aquele hash.
type Repositorio interface {
	Criar(ctx context.Context, n Nova) (Chave, error)
	Listar(ctx context.Context, contaID uuid.UUID) ([]Chave, error)
	ContarAtivas(ctx context.Context, contaID uuid.UUID) (int, error)
	Revogar(ctx context.Context, contaID, id uuid.UUID) (bool, error)
	BuscarAtivaPorHash(ctx context.Context, hash []byte) (Identidade, bool, error)
	RegistrarUso(ctx context.Context, contaID, id uuid.UUID) error
}

type Servico struct {
	repo Repositorio
}

func NovoServico(repo Repositorio) *Servico {
	return &Servico{repo: repo}
}

// EhChave diz se o token do header é uma chave de API (e não um JWT).
func EhChave(token string) bool {
	return strings.HasPrefix(token, Prefixo)
}

// Criar gera a chave e devolve o segredo — a única vez em que ele existe fora
// de quem chamou. Quem pode criar (admin da conta) é decidido antes, por quem
// conhece o usuário logado.
func (s *Servico) Criar(ctx context.Context, contaID, criadaPor uuid.UUID, nome string, papel auth.Role) (Chave, string, error) {
	nome = strings.TrimSpace(nome)
	switch {
	case nome == "":
		return Chave{}, "", ErrNomeObrigatorio
	case utf8.RuneCountInString(nome) > tamMaxNome:
		return Chave{}, "", ErrNomeLongo
	}
	if papel != auth.RoleOperator && papel != auth.RoleViewer {
		return Chave{}, "", ErrPapelInvalido
	}

	ativas, err := s.repo.ContarAtivas(ctx, contaID)
	if err != nil {
		return Chave{}, "", fmt.Errorf("contando chaves da conta: %w", err)
	}
	if ativas >= MaxAtivasPorConta {
		return Chave{}, "", ErrLimite
	}

	aleatorio, err := auth.NewOpaqueToken()
	if err != nil {
		return Chave{}, "", err
	}
	segredo := Prefixo + aleatorio

	c, err := s.repo.Criar(ctx, Nova{
		ContaID:   contaID,
		Nome:      nome,
		Papel:     papel,
		Hash:      hash(segredo),
		Dica:      crypto.Hint(segredo),
		CriadaPor: criadaPor,
	})
	if err != nil {
		return Chave{}, "", fmt.Errorf("gravando a chave: %w", err)
	}
	return c, segredo, nil
}

func (s *Servico) Listar(ctx context.Context, contaID uuid.UUID) ([]Chave, error) {
	return s.repo.Listar(ctx, contaID)
}

func (s *Servico) Revogar(ctx context.Context, contaID, id uuid.UUID) error {
	ok, err := s.repo.Revogar(ctx, contaID, id)
	if err != nil {
		return fmt.Errorf("revogando a chave: %w", err)
	}
	if !ok {
		return ErrNaoEncontrada
	}
	return nil
}

// Autenticar troca o segredo do header pela identidade da chave.
//
// Falhar ao registrar o uso não derruba a requisição: o último uso é
// informação para o painel, e uma integração não pode parar por causa dele.
func (s *Servico) Autenticar(ctx context.Context, segredo string) (Identidade, error) {
	if !EhChave(segredo) {
		return Identidade{}, ErrInvalida
	}
	id, ok, err := s.repo.BuscarAtivaPorHash(ctx, hash(segredo))
	if err != nil {
		return Identidade{}, fmt.Errorf("buscando a chave: %w", err)
	}
	if !ok {
		return Identidade{}, ErrInvalida
	}
	_ = s.repo.RegistrarUso(ctx, id.ContaID, id.ChaveID)
	return id, nil
}

// hash é o que vai para o banco. A chave tem 32 bytes aleatórios, então
// SHA-256 basta — o mesmo raciocínio do refresh token em acesso.
func hash(segredo string) []byte {
	sum := sha256.Sum256([]byte(segredo))
	return sum[:]
}
