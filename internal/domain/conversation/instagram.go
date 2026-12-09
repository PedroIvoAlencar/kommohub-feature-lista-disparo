package conversation

import (
	"context"
	"time"
)

// InstagramProvider é o Instagram Direct pela API oficial da Meta ("Instagram
// API with Instagram Login").
//
// Não é mais uma implementação de WhatsAppProvider, e a separação é
// deliberada. O WhatsApp pelo uazapi endereça o lead pelo telefone, pareia por
// QR e não tem janela; o Instagram endereça pelo IGSID (o id do lead dentro da
// conta do Instagram do cliente), conecta por OAuth com o app da Meta do
// próprio cliente, e só deixa a empresa responder — 24 horas para mensagem
// automática, 7 dias para uma pessoa (ver domain/janela). Espremer os dois no
// mesmo formato esconderia justamente o que o resto do código precisa saber.
type InstagramProvider interface {
	// URLDeAutorizacao é para onde o painel manda o cliente autorizar a conta
	// do Instagram no app dele. estado volta intacto no retorno.
	URLDeAutorizacao(app AppInstagram, retorno, estado string) string
	// TrocarCodigo troca o código do retorno do OAuth pelo token de 60 dias.
	TrocarCodigo(ctx context.Context, app AppInstagram, retorno, codigo string) (TokenInstagram, error)
	// RenovarToken estende o token por mais 60 dias. Só vale para token com
	// mais de 24 horas de vida e ainda válido.
	RenovarToken(ctx context.Context, token string) (TokenInstagram, error)
	// ContaDoToken diz de qual conta do Instagram o token é.
	ContaDoToken(ctx context.Context, token string) (ContaInstagram, error)
	// InscreverWebhooks liga, na conta do Instagram, os eventos que o
	// KommoHub escuta (mensagens, comentários, anúncios).
	InscreverWebhooks(ctx context.Context, token string) error
	// Perfil lê nome, @ e foto de quem escreveu. Só funciona depois que a
	// pessoa mandou mensagem — é o consentimento que a Meta exige.
	Perfil(ctx context.Context, token, igsid string) (PerfilInstagram, error)

	// EnviarTexto manda uma mensagem. tagHumana marca a resposta de pessoa
	// depois das primeiras 24 horas (HUMAN_AGENT). O texto já vem dentro do
	// limite do canal (LimiteDeTextoInstagram).
	EnviarTexto(ctx context.Context, d DestinoInstagram, texto string, tagHumana bool) (IDExterno, error)
	// EnviarMidia manda imagem, vídeo, áudio ou PDF por um endereço que a Meta
	// consegue baixar.
	EnviarMidia(ctx context.Context, d DestinoInstagram, tipo TipoMidia, url string, tagHumana bool) (IDExterno, error)
	// Digitando mostra ao lead que a resposta está sendo escrita.
	Digitando(ctx context.Context, d DestinoInstagram) error
	// ResponderComentario manda a resposta privada, no Direct, a um
	// comentário. Uma por comentário, em até 7 dias.
	ResponderComentario(ctx context.Context, token, contaIG, comentarioID, texto string) (IDExterno, error)
	// LinkDaPublicacao é o endereço público do post ou reels comentado — é por
	// ele que a regra "comentário neste post" reconhece a publicação.
	LinkDaPublicacao(ctx context.Context, token, midiaID string) (string, error)

	// InterpretarWebhook normaliza o corpo que a Meta entrega. A assinatura é
	// conferida antes, por quem recebe.
	InterpretarWebhook(corpo []byte) ([]EventoInstagram, error)
}

// LimiteDeTextoInstagram é o tamanho máximo, em bytes, de uma mensagem de
// texto no Direct.
const LimiteDeTextoInstagram = 1000

// AppInstagram é o app da Meta do próprio cliente (produto Instagram).
type AppInstagram struct {
	ID      string
	Segredo string
}

// TokenInstagram é o token de acesso a uma conta do Instagram.
type TokenInstagram struct {
	Token    string
	ExpiraEm time.Time
	// ContaIG vem preenchido quando o provedor já sabe de quem é o token (na
	// troca do código).
	ContaIG string
}

// ContaInstagram é a conta do Instagram do cliente (Business ou Creator).
type ContaInstagram struct {
	ID      string // o ig_user_id, que chega como entry[].id nos webhooks
	Usuario string
	Nome    string
}

// PerfilInstagram é quem escreveu.
type PerfilInstagram struct {
	Nome    string
	Usuario string
	// Foto é um endereço que expira em poucos dias — serve para mostrar, não
	// para guardar.
	Foto string
}

// DestinoInstagram é para quem, e por qual conta, uma mensagem sai.
type DestinoInstagram struct {
	Token   string
	ContaIG string
	Para    string // IGSID
}

// TipoEventoInstagram separa o que chega pelo webhook.
type TipoEventoInstagram string

const (
	EventoMensagemInstagram   TipoEventoInstagram = "mensagem"
	EventoComentarioInstagram TipoEventoInstagram = "comentario"
	// EventoReferenciaInstagram: o lead abriu a conversa por anúncio ou link
	// ig.me sem escrever nada ainda.
	EventoReferenciaInstagram TipoEventoInstagram = "referencia"
)

// EventoInstagram é uma mensagem ou comentário do Instagram, já normalizado.
type EventoInstagram struct {
	Tipo TipoEventoInstagram
	// ContaIG é a conta do Instagram do cliente (entry[].id).
	ContaIG string
	// De é o IGSID de quem escreveu. Num eco, é a própria conta, e Para é o lead.
	De   string
	Para string
	// IDExterno é o mid da mensagem, ou o id do comentário.
	IDExterno IDExterno
	Texto     string
	// Eco: a mensagem saiu da própria conta — pelo KommoHub ou pelo app do
	// Instagram, na mão de alguém da equipe.
	Eco    bool
	Anexos []AnexoInstagram
	// RespostaAStory: o lead respondeu a um story; StoryURL aponta para ele.
	RespostaAStory bool
	StoryURL       string
	// MencaoEmStory: o lead marcou a conta num story. A mídia não pode ser
	// guardada — é regra da Meta.
	MencaoEmStory bool
	// Anuncio vem quando o lead chegou por anúncio de clique para o Direct ou
	// por link ig.me com referência.
	Anuncio *AnuncioInstagram
	// Comentário: em qual publicação, o @ de quem comentou e, numa resposta a
	// comentário, o comentário pai.
	MidiaID     string
	Usuario     string
	ComentPaiID string
	Em          time.Time
}

// AnexoInstagram é um anexo de mensagem do Direct.
type AnexoInstagram struct {
	Tipo string // image, video, audio, file, story_mention, ig_post…
	URL  string
}

// AnuncioInstagram é a origem do lead que chegou por anúncio ou link.
type AnuncioInstagram struct {
	ID     string
	Titulo string
	// Ref é a referência de um link ig.me (?ref=), quando não há anúncio.
	Ref string
}
