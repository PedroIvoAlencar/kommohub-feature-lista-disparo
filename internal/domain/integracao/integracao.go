// Package integracao é a porta do núcleo para os serviços de integração —
// cada plataforma (Mercado Livre, …) roda num binário próprio, e o núcleo só
// conversa com ela por esta interface. O núcleo continua dono do que importa
// para o atendimento (conversas, IA, cards); o serviço é dono do que é da
// plataforma (tokens, notificações, caches). Ver docs/decisoes.md §14.
package integracao

import (
	"context"
	"errors"
	"sort"

	"github.com/google/uuid"

	"github.com/agenciabs7/kommohub/internal/integracao/protocolo"
)

// Servico é um serviço de integração visto do núcleo.
type Servico interface {
	Slug() string
	Manifesto(ctx context.Context) (protocolo.Manifesto, error)
	App(ctx context.Context, conta uuid.UUID) (protocolo.App, error)
	DefinirApp(ctx context.Context, conta uuid.UUID, app protocolo.AppEntrada) (protocolo.App, error)
	URLDeConexao(ctx context.Context, conta uuid.UUID) (string, error)
	Conexoes(ctx context.Context, conta uuid.UUID) ([]protocolo.ConexaoDoServico, error)
	Desconectar(ctx context.Context, conta uuid.UUID, contaExterna string) error
	// Remover apaga tudo o que o serviço guarda da conta: app, tokens, caixas.
	Remover(ctx context.Context, conta uuid.UUID) error
	Sincronizar(ctx context.Context, conta uuid.UUID, contaExterna string) error
	Enviar(ctx context.Context, conta uuid.UUID, pedido protocolo.PedidoDeEnvio) (protocolo.RespostaDeEnvio, error)
	// Catalogo é o endereço MCP do catálogo feito das contas externas dadas
	// (as que têm o interruptor ligado). A URL volta sempre absoluta.
	Catalogo(ctx context.Context, conta uuid.UUID, contasExternas []string) (protocolo.URLDoCatalogo, error)
}

// ErrDesconhecida: a integração não existe nesta instalação.
var ErrDesconhecida = errors.New("integração não disponível nesta instalação")

// ErrIndisponivel: o serviço não respondeu agora. Tentar de novo pode dar
// certo — diferente do erro do protocolo (*protocolo.Erro), que é uma recusa.
var ErrIndisponivel = protocolo.ErrIndisponivel

// Registro guarda os serviços desta instalação e o segredo de cada um. É
// montado na partida a partir da configuração; nil vale como registro vazio.
type Registro struct {
	servicos map[string]Servico
	segredos map[string][]byte
}

// NovoRegistro devolve um registro vazio.
func NovoRegistro() *Registro {
	return &Registro{servicos: map[string]Servico{}, segredos: map[string][]byte{}}
}

// Registrar inclui um serviço. O segredo é o que assina a conversa nos dois
// sentidos — o núcleo confere com ele os eventos que o serviço entrega.
func (r *Registro) Registrar(s Servico, segredo []byte) {
	r.servicos[s.Slug()] = s
	r.segredos[s.Slug()] = segredo
}

// Servico devolve o serviço de uma integração.
func (r *Registro) Servico(slug string) (Servico, error) {
	if r == nil {
		return nil, ErrDesconhecida
	}
	s, ok := r.servicos[slug]
	if !ok {
		return nil, ErrDesconhecida
	}
	return s, nil
}

// Segredo devolve o segredo de uma integração (nil se ela não existe).
func (r *Registro) Segredo(slug string) []byte {
	if r == nil {
		return nil
	}
	return r.segredos[slug]
}

// Slugs devolve as integrações desta instalação, em ordem.
func (r *Registro) Slugs() []string {
	if r == nil {
		return nil
	}
	out := make([]string, 0, len(r.servicos))
	for s := range r.servicos {
		out = append(out, s)
	}
	sort.Strings(out)
	return out
}
