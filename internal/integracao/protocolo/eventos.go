package protocolo

import (
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
)

// Tipos de evento que um serviço manda ao núcleo.
const (
	EventoConexao  = "conexao"
	EventoMensagem = "mensagem"
	EventoPedido   = "pedido"
)

// Estados de uma conta conectada (a conta do vendedor na plataforma).
const (
	ConexaoConectada    = "conectada"
	ConexaoExpirada     = "expirada"
	ConexaoDesconectada = "desconectada"
)

// Direção de uma mensagem.
const (
	DirecaoEntrada = "entrada" // o cliente falou
	DirecaoSaida   = "saida"   // a empresa falou fora do KommoHub (eco)
)

// Evento é UMA coisa que aconteceu na plataforma, já normalizada. Um evento
// por requisição: a entrega é ao menos uma vez, e o ID é a chave de
// deduplicação no núcleo — o mesmo ID duas vezes é a mesma coisa.
type Evento struct {
	// ID estável e com prefixo do tipo: "pergunta:13457",
	// "pedido:2000009834:paid", "conexao:123:expirada:1760600000".
	ID   string `json:"id"`
	Tipo string `json:"tipo"`
	// ContaID é a conta do KommoHub; ContaExterna, a conta conectada na
	// plataforma (o vendedor). Uma conta do KommoHub pode ter várias.
	ContaID      uuid.UUID `json:"conta_id"`
	ContaExterna string    `json:"conta_externa"`
	Em           time.Time `json:"em"`

	Conexao  *Conexao  `json:"conexao,omitempty"`
	Mensagem *Mensagem `json:"mensagem,omitempty"`
	Pedido   *Pedido   `json:"pedido,omitempty"`
}

// Conexao muda o estado de uma conta conectada.
type Conexao struct {
	Status  string `json:"status"`
	Motivo  string `json:"motivo,omitempty"`
	Usuario string `json:"usuario,omitempty"` // apelido público na plataforma
	Nome    string `json:"nome,omitempty"`
}

// Interlocutor é quem fala do outro lado. Não tem telefone: a plataforma
// esconde o contato, e a identidade é o ID dela.
type Interlocutor struct {
	ID      string `json:"id"`
	Usuario string `json:"usuario,omitempty"`
	Nome    string `json:"nome,omitempty"`
}

// Thread é o fio dentro da conversa: a pergunta de um anúncio, o chat de um
// pedido. Tipo casa com Manifesto.Capacidades.Canal.Threads.
type Thread struct {
	Tipo      string `json:"tipo"`
	ID        string `json:"id"`
	Encerrada bool   `json:"encerrada,omitempty"`
	Bloqueada bool   `json:"bloqueada,omitempty"`
	Motivo    string `json:"motivo,omitempty"`
}

// Mensagem é uma fala numa thread.
type Mensagem struct {
	ID       string       `json:"id"`
	Direcao  string       `json:"direcao"`
	De       Interlocutor `json:"de"`
	Thread   Thread       `json:"thread"`
	Texto    string       `json:"texto"`
	Contexto Contexto     `json:"contexto"`
}

// Contexto é o que a fala referencia: o anúncio perguntado, o pedido.
type Contexto struct {
	ItemID    string   `json:"item_id,omitempty"`
	Titulo    string   `json:"titulo,omitempty"`
	Preco     *float64 `json:"preco,omitempty"`
	Moeda     string   `json:"moeda,omitempty"`
	Estoque   *int     `json:"estoque,omitempty"`
	Link      string   `json:"link,omitempty"`
	Miniatura string   `json:"miniatura,omitempty"`
	PedidoID  string   `json:"pedido_id,omitempty"`
}

// Pedido é uma venda — e cada mudança de status dela.
type Pedido struct {
	ID        string         `json:"id"`
	PackID    string         `json:"pack_id,omitempty"`
	Status    string         `json:"status"`
	Total     float64        `json:"total"`
	Moeda     string         `json:"moeda"`
	Link      string         `json:"link,omitempty"`
	Itens     []ItemDoPedido `json:"itens"`
	Comprador Interlocutor   `json:"comprador"`
	CriadoEm  time.Time      `json:"criado_em"`
}

// ItemDoPedido é uma linha da venda.
type ItemDoPedido struct {
	ItemID        string  `json:"item_id"`
	Titulo        string  `json:"titulo"`
	Quantidade    int     `json:"quantidade"`
	PrecoUnitario float64 `json:"preco_unitario"`
}

// Validar recusa o evento que o núcleo não saberia gravar. É a mesma regra dos
// dois lados: o serviço confere antes de enfileirar, o núcleo ao receber.
func (e Evento) Validar() error {
	switch {
	case strings.TrimSpace(e.ID) == "":
		return errors.New("evento sem id")
	case e.ContaID == uuid.Nil:
		return errors.New("evento sem conta")
	case strings.TrimSpace(e.ContaExterna) == "":
		return errors.New("evento sem conta externa")
	}
	switch e.Tipo {
	case EventoConexao:
		if e.Conexao == nil {
			return errors.New("evento de conexão sem o estado")
		}
		switch e.Conexao.Status {
		case ConexaoConectada, ConexaoExpirada, ConexaoDesconectada:
		default:
			return errors.New("estado de conexão desconhecido: " + e.Conexao.Status)
		}
	case EventoMensagem:
		m := e.Mensagem
		if m == nil || m.ID == "" || m.De.ID == "" || m.Thread.ID == "" || m.Thread.Tipo == "" {
			return errors.New("evento de mensagem incompleto (id, quem falou e thread são obrigatórios)")
		}
		if m.Direcao != DirecaoEntrada && m.Direcao != DirecaoSaida {
			return errors.New("direção de mensagem desconhecida: " + m.Direcao)
		}
	case EventoPedido:
		if e.Pedido == nil || e.Pedido.ID == "" || e.Pedido.Comprador.ID == "" {
			return errors.New("evento de pedido sem id ou sem comprador")
		}
	default:
		return errors.New("tipo de evento desconhecido: " + e.Tipo)
	}
	return nil
}
