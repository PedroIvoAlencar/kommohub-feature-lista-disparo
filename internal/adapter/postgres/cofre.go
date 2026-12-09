package postgres

import (
	"github.com/agenciabs7/kommohub/internal/platform/crypto"
)

// CofreAdapter liga o cofre da plataforma às portas do domínio.
//
// Os domínios declaram a interface que precisam (conta.Cofre e outras) em vez
// de importar platform/crypto direto, para que trocar a implementação — a data
// key do KMS em produção, uma chave fixa em desenvolvimento — não vaze para as
// regras de negócio.
type CofreAdapter struct{ s *crypto.Sealer }

func NovoCofre(s *crypto.Sealer) *CofreAdapter { return &CofreAdapter{s: s} }

func (c *CofreAdapter) Selar(texto []byte, aad string) ([]byte, error) {
	return c.s.Seal(texto, aad)
}

func (c *CofreAdapter) Abrir(envelope []byte, aad string) ([]byte, error) {
	return c.s.Open(envelope, aad)
}

func (c *CofreAdapter) Dica(segredo string) string { return crypto.Hint(segredo) }
