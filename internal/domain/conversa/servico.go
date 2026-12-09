// Package conversa modela o inbox: as conversas com os leads e suas mensagens.
package conversa

import (
	"context"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/google/uuid"
)

var (
	ErrNaoEncontrada  = errors.New("conversa não encontrada")
	ErrPaginaInvalida = errors.New("página inválida")
)

// Status é o estado do atendimento.
type Status string

const (
	StatusIA        Status = "ia"
	StatusHandoff   Status = "handoff"
	StatusHumano    Status = "human"
	StatusPausada   Status = "paused"
	StatusEncerrada Status = "closed"
)

// Autor de uma mensagem.
type Autor string

const (
	AutorLead    Autor = "lead"
	AutorIA      Autor = "ai"
	AutorHumano  Autor = "human"
	AutorSistema Autor = "system"
)

// Conversa é o fio com um lead.
type Conversa struct {
	ID       uuid.UUID
	ContaID  uuid.UUID
	Nome     string
	Telefone string
	Funil    string
	Etapa    string
	Status   Status
	Pausada  bool
	Humano   bool
	NaoLidas int
	LeadID   int64
	UltimaEm time.Time
	CriadaEm time.Time

	// Prévia da última mensagem, para a lista não precisar de outra consulta.
	Previa      string
	UltimoAutor Autor

	// Quem responde por este lead — o dono da oportunidade, não quem está no
	// volante agora (isso é Humano). Vazio enquanto o lead está na fila.
	ResponsavelID   uuid.UUID
	ResponsavelNome string

	// AguardandoPrimeiroContato: lead de planilha ou cadastrado no painel que
	// ainda não escreveu. Nenhuma automação por tempo o alcança enquanto for verdade.
	AguardandoPrimeiroContato bool
	// Origem: "whatsapp" (escreveu primeiro), "import" (planilha) ou
	// "manual" (cadastrado no painel).
	Origem string

	// URLKommo é montada com o subdomínio da conta. Vazia quando a conversa
	// ainda não foi vinculada a um card — o que acontece até a primeira
	// mensagem do lead.
	URLKommo string

	// Canal: "whatsapp", "instagram" ou o slug de uma integração
	// ("mercadolivre"). Fora do WhatsApp quem identifica o lead é o @ ou o
	// apelido na plataforma, não o telefone — que pode nem existir.
	Canal             string
	InstagramUsuario  string
	InstagramFoto     string
	AnuncioID         string
	AnuncioTitulo     string
	IntegracaoUsuario string
	// UltimaFalaDoLead é de onde a janela do Instagram conta. Zero fora do
	// Instagram, ou quando o lead nunca escreveu.
	UltimaFalaDoLead time.Time
}

// Mensagem é uma fala na conversa.
type Mensagem struct {
	ID          uuid.UUID
	ConversaID  uuid.UUID
	Autor       Autor
	Tipo        string
	Corpo       string
	Transcricao string
	URLMidia    string
	IDExterno   string
	CriadaEm    time.Time

	// ChaveMidia é o objeto no bucket; URLMidia é o endereço assinado que sai
	// dela na hora de responder. A URL não se guarda: ela expira, e uma thread
	// aberta amanhã mostraria um link morto.
	ChaveMidia string
	MimeMidia  string
	NomeMidia  string
	Segundos   int

	// Fio é o fio da conversa de integração a que a fala pertence ("tipo:id",
	// a pergunta de um anúncio); Contexto, o que ela cita (o anúncio), como a
	// integração mandou. Vazios fora das integrações.
	Fio      string
	Contexto []byte
}

// Filtro é o recorte da listagem. Tudo aqui vira cláusula SQL, nunca `.filter()`
// no cliente: a v1 devolve a lista inteira e filtra no navegador (lacuna 17), o
// que não se sustenta com 1.700 conversas.
type Filtro struct {
	Busca      string
	Status     []Status
	Etapa      string
	Desde      *time.Time
	Ate        *time.Time
	SoNaoLidas bool
	// Responsavel filtra a carteira de uma pessoa; nulo traz a conta inteira.
	Responsavel *uuid.UUID
	// SoSemResponsavel é a fila de quem ainda não foi distribuído. Vence o
	// Responsavel quando os dois vêm — "sem dono" e "do fulano" não se somam.
	SoSemResponsavel bool
	// ImportadosAguardando: nil traz tudo; true só os importados que ainda não
	// escreveram; false os esconde (o inbox — seriam conversas vazias no topo).
	ImportadosAguardando *bool
	// Canal restringe a um canal; vazio traz todos.
	Canal     string
	Pagina    int
	PorPagina int
}

// Normalizar aplica os limites de paginação.
//
// O teto de 100 existe para uma página não virar uma varredura acidental da
// tabela inteira quando alguém passar per_page=100000.
func (f *Filtro) Normalizar() {
	if f.Pagina < 1 {
		f.Pagina = 1
	}
	switch {
	case f.PorPagina < 1:
		f.PorPagina = 30
	case f.PorPagina > 100:
		f.PorPagina = 100
	}
}

// Deslocamento e Limite vão para o SQL como int32. A página vem da URL: com
// page=1000000000 a conta passaria do int32 e o OFFSET viraria negativo, que o
// Postgres recusa. O teto deixa a última página possível vazia, sem erro.
func (f Filtro) Deslocamento() int32 { return int32ComTeto((f.Pagina - 1) * f.PorPagina) }
func (f Filtro) Limite() int32       { return int32ComTeto(f.PorPagina) }

func int32ComTeto(n int) int32 {
	switch {
	case n > math.MaxInt32:
		return math.MaxInt32
	case n < 0:
		return 0
	default:
		return int32(n)
	}
}

// Pagina é o resultado paginado.
type Pagina[T any] struct {
	Itens     []T
	Total     int64
	Pagina    int
	PorPagina int
	TemMais   bool
	NaoLidas  int
}

// ---------------------------------------------------------------- portas

type Repositorio interface {
	Listar(ctx context.Context, contaID uuid.UUID, f Filtro) ([]Conversa, int64, int64, error)
	Buscar(ctx context.Context, contaID, conversaID uuid.UUID) (Conversa, error)
	Mensagens(ctx context.Context, contaID, conversaID uuid.UUID, antes *time.Time, porPagina int) ([]Mensagem, error)
	EtapasDistintas(ctx context.Context, contaID uuid.UUID) ([]string, error)
}

// Autorizador confere o acesso do usuário à conta. É a mesma porta que o
// serviço de contas oferece — declarada aqui para o domínio não depender dele.
type Autorizador interface {
	AutorizarLeitura(ctx context.Context, usuarioID, contaID uuid.UUID) error
}

// ---------------------------------------------------------------- serviço

type Servico struct {
	repo Repositorio
	auth Autorizador
}

func NovoServico(repo Repositorio, auth Autorizador) *Servico {
	return &Servico{repo: repo, auth: auth}
}

// AutorizarLeitura reexpõe o autorizador. Os handlers de leads e contatos, que
// consultam o Kommo de uma conta, precisam do mesmo portão de acesso.
func (s *Servico) AutorizarLeitura(ctx context.Context, usuarioID, contaID uuid.UUID) error {
	return s.auth.AutorizarLeitura(ctx, usuarioID, contaID)
}

// Listar devolve a página de conversas da conta.
func (s *Servico) Listar(ctx context.Context, usuarioID, contaID uuid.UUID, f Filtro) (Pagina[Conversa], error) {
	if err := s.auth.AutorizarLeitura(ctx, usuarioID, contaID); err != nil {
		return Pagina[Conversa]{}, err
	}
	f.Normalizar()

	itens, total, naoLidas, err := s.repo.Listar(ctx, contaID, f)
	if err != nil {
		return Pagina[Conversa]{}, fmt.Errorf("listando conversas: %w", err)
	}

	return Pagina[Conversa]{
		Itens:     itens,
		Total:     total,
		Pagina:    f.Pagina,
		PorPagina: f.PorPagina,
		TemMais:   int64(f.Deslocamento())+int64(len(itens)) < total,
		NaoLidas:  int(naoLidas),
	}, nil
}

// Buscar devolve uma conversa.
func (s *Servico) Buscar(ctx context.Context, usuarioID, contaID, conversaID uuid.UUID) (Conversa, error) {
	if err := s.auth.AutorizarLeitura(ctx, usuarioID, contaID); err != nil {
		return Conversa{}, err
	}
	return s.repo.Buscar(ctx, contaID, conversaID)
}

// Mensagens devolve um lote de mensagens mais velhas que o cursor `antes`, da
// mais nova para a mais velha. Cursor nil devolve o lote mais recente — o fim
// da conversa, que é o que se quer ver ao abrir. Quem renderiza inverte a ordem.
//
// TemMais é "vieram tantas quanto o pedido": se veio menos que porPagina,
// chegou ao começo do relacionamento. O cursor da próxima página é o created_at
// da mensagem mais antiga deste lote.
func (s *Servico) Mensagens(ctx context.Context, usuarioID, contaID, conversaID uuid.UUID, antes *time.Time, porPagina int) (LoteMensagens, error) {
	if err := s.auth.AutorizarLeitura(ctx, usuarioID, contaID); err != nil {
		return LoteMensagens{}, err
	}
	if porPagina < 1 || porPagina > 100 {
		porPagina = 30
	}

	itens, err := s.repo.Mensagens(ctx, contaID, conversaID, antes, porPagina)
	if err != nil {
		return LoteMensagens{}, fmt.Errorf("listando mensagens: %w", err)
	}

	lote := LoteMensagens{Itens: itens, TemMais: len(itens) == porPagina}
	if len(itens) > 0 {
		// A mais antiga do lote é o cursor para buscar as anteriores.
		lote.ProximoCursor = &itens[len(itens)-1].CriadaEm
	}
	return lote, nil
}

// LoteMensagens é uma janela da thread paginada por cursor.
type LoteMensagens struct {
	Itens         []Mensagem
	TemMais       bool
	ProximoCursor *time.Time
}

// StatusDaConversa deriva o status a partir das flags do banco.
//
// Produção guarda `status`, `paused` e `human` em colunas separadas, e elas
// podem discordar. A precedência aqui é a que o usuário espera: quem está
// atendendo vence o que está escrito no status.
func StatusDaConversa(status string, pausada, humano bool) Status {
	switch {
	case humano:
		return StatusHumano
	case pausada:
		return StatusPausada
	case status == "":
		return StatusIA
	default:
		return Status(status)
	}
}

// URLDoCard monta o link para o card no Kommo.
func URLDoCard(subdominio string, leadID int64) string {
	if subdominio == "" || leadID == 0 {
		return ""
	}
	return fmt.Sprintf("https://%s.kommo.com/leads/detail/%d", subdominio, leadID)
}
