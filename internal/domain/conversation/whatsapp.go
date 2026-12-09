// Package conversation modela a conversa com o lead e o canal por onde ela passa.
package conversation

import (
	"context"
	"errors"
	"time"
)

// WhatsAppProvider é o canal de mensagens.
//
// Esta interface existe por uma razão estratégica, não estética. O uazapi é uma
// biblioteca não oficial: pode quebrar sem aviso a cada mudança do WhatsApp e
// pode custar o banimento do número do cliente. A v1 amarra o produto inteiro a
// ele. Aqui ele é uma implementação entre outras, e a API oficial da Meta entra
// como segunda sem tocar em nada acima desta linha.
//
// O desenho precisa acomodar dois modelos bem diferentes — QR code e sessão de
// um lado, números verificados e templates aprovados do outro. Onde os dois não
// cabem no mesmo formato, a interface expõe a diferença em vez de escondê-la:
// veja Capacidades.
type WhatsAppProvider interface {
	// Nome identifica a implementação nos logs e no painel.
	Nome() string

	// Capacidades diz o que este provedor sabe fazer. O painel usa para decidir
	// o que mostrar — não faz sentido oferecer QR code para a API oficial, nem
	// prometer template aprovado onde ele não existe.
	Capacidades() Capacidades

	// Conectar inicia o pareamento. No uazapi devolve um QR; na API oficial,
	// onde o número já vem verificado, devolve o status direto.
	Conectar(ctx context.Context, conta Credenciais) (StatusCanal, error)

	// Status consulta a conexão do número.
	Status(ctx context.Context, conta Credenciais) (StatusCanal, error)

	// Desconectar encerra a sessão do número. Voltar exige novo pareamento —
	// é uma ação que o painel confirma antes de chamar (lacuna 15).
	Desconectar(ctx context.Context, conta Credenciais) error

	// EnviarTexto manda uma mensagem para o lead.
	//
	// O idempotencyKey é obrigatório: um retry da fila não pode gerar duas
	// mensagens para o mesmo lead. Provedores que não suportam nativamente
	// devem resolver por cache do lado do adapter.
	EnviarTexto(ctx context.Context, conta Credenciais, para, texto, idempotencyKey string) (IDExterno, error)

	// Presenca avisa o lead que estamos escrevendo — o "digitando…" que todo
	// aplicativo de mensagem mostra.
	//
	// É melhor-esforço por natureza: falha aqui NUNCA pode impedir o envio da
	// mensagem, porque um indicador é enfeite e a resposta é o produto. E é
	// promessa: quem mostra "digitando" precisa mandar algo em seguida — três
	// pontinhos por quarenta segundos é pior do que silêncio.
	//
	// Provedor que não suporta devolve nil sem fazer nada.
	Presenca(ctx context.Context, conta Credenciais, para string, estado Presenca) error

	// EnviarMidia manda uma imagem, vídeo ou documento pela URL. O arquivo NÃO
	// passa por nós: o provedor busca a URL na hora do envio. Em troca, ela
	// precisa ser pública e estável — link que expira vira produto que some.
	//
	// `legenda` acompanha imagem e vídeo; `nomeArquivo` é o nome que o
	// documento ganha no WhatsApp.
	EnviarMidia(ctx context.Context, conta Credenciais, para string, tipo TipoMidia, url, legenda, nomeArquivo, idempotencyKey string) (IDExterno, error)

	// BaixarMidia recupera o conteúdo de um áudio ou imagem recebidos, para
	// transcrever e para guardar no S3.
	BaixarMidia(ctx context.Context, conta Credenciais, midiaID string) ([]byte, string, error)

	// RegistrarWebhook aponta o provedor para a nossa URL de entrada.
	RegistrarWebhook(ctx context.Context, conta Credenciais, url, secret string) error

	// InterpretarWebhook traduz o payload cru do provedor para o nosso modelo.
	// Cada provedor tem um formato próprio; esta é a fronteira onde ele morre.
	InterpretarWebhook(corpo []byte, assinatura string, secret string) ([]EventoEntrada, error)
}

// Presenca é o que o lead vê acontecer do outro lado.
type Presenca string

const (
	// PresencaDigitando é o "digitando…" do texto.
	PresencaDigitando Presenca = "composing"
	// PresencaGravando é o "gravando áudio…" — o par certo da nota de voz.
	PresencaGravando Presenca = "recording"
	// PresencaParado desfaz o indicador. Vale quando o turno falha: manter os
	// pontinhos depois de desistir é mentir para o lead.
	PresencaParado Presenca = "paused"
)

// Capacidades descreve o que um provedor suporta.
type Capacidades struct {
	// PareiaPorQR indica se a conexão passa por leitura de QR code.
	PareiaPorQR bool
	// ExigeTemplate indica se mensagens fora da janela de atendimento precisam
	// de um template aprovado previamente.
	ExigeTemplate bool
	// JanelaAtendimento é por quanto tempo, após a última mensagem do lead, é
	// possível responder livremente. Zero significa sem restrição.
	JanelaAtendimento time.Duration
	// Oficial distingue o canal homologado do não oficial. O painel avisa o
	// cliente sobre o risco quando é falso.
	Oficial bool
}

// Credenciais são os dados de acesso do canal de uma conta, já decifrados.
// Nunca guarde isto: leia, use, descarte.
type Credenciais struct {
	ContaID       string
	URLServidor   string
	AdminToken    string
	InstanceToken string
	NumeroID      string // usado pela API oficial
}

// IDExterno é o identificador da mensagem no provedor.
// É a chave de deduplicação — sem ele não há idempotência.
type IDExterno string

// TipoMidia é o que se manda ao lead além de texto. Os nomes são os do nosso
// domínio; a tradução para o vocabulário de cada provedor mora no adapter.
type TipoMidia string

const (
	MidiaImagem    TipoMidia = "image"
	MidiaVideo     TipoMidia = "video"
	MidiaDocumento TipoMidia = "document"

	// MidiaNotaDeVoz é o áudio que chega ao lead como nota de voz — a bolha com
	// a onda e o play, gravada na hora. É diferente de mandar o mesmo arquivo
	// como anexo: o lead ouve sem baixar nada, que é o que o atendente quer
	// quando aperta o microfone no painel.
	MidiaNotaDeVoz TipoMidia = "ptt"
)

// StatusCanal é o estado da conexão do número.
type StatusCanal struct {
	Estado   Estado
	Telefone string
	// QR vem preenchido só quando Estado é Aguardando e o provedor pareia por QR.
	QR string
	// Desde diz há quanto tempo o canal está neste estado. É o que alimenta o
	// alerta de "WhatsApp caiu há mais de 5 minutos".
	Desde time.Time
}

type Estado string

const (
	Conectado    Estado = "connected"
	Aguardando   Estado = "waiting"
	Desconectado Estado = "disconnected"
)

// EventoEntrada é uma mensagem ou evento vindo do provedor, já normalizado.
type EventoEntrada struct {
	IDExterno   IDExterno
	Telefone    string
	NomeContato string
	Tipo        TipoMensagem
	Texto       string
	MidiaID     string
	MimeType    string
	// NomeArquivo é o nome do documento que o lead mandou — o que a bolha
	// mostra e o nome com que ele é baixado. Vazio em imagem e vídeo.
	NomeArquivo string
	// DeNos distingue o que o próprio número enviou (pelo celular, por outro
	// sistema) do que o lead escreveu. Sem isso, a IA responde a si mesma.
	DeNos bool
	Em    time.Time
	// TokenInstancia é o token do NÚMERO por onde a mensagem entrou. O envelope
	// do webhook do uazapi o traz no topo, e é a única pista de por qual dos
	// números da conta o lead falou — sem ele não há como responder pelo mesmo.
	// Vazio em instalação de um número só, e nos webhooks antigos.
	TokenInstancia string
}

type TipoMensagem string

const (
	Texto     TipoMensagem = "text"
	Audio     TipoMensagem = "audio"
	Imagem    TipoMensagem = "image"
	Documento TipoMensagem = "document"
	Video     TipoMensagem = "video"
	Evento    TipoMensagem = "event"
)

// FalaDoAparelho é uma mensagem do chat como o PRÓPRIO número a guardou —
// inclusive o que se disse antes de a conversa existir para nós.
type FalaDoAparelho struct {
	// DeNos é o que o número enviou: atendente no celular, canal do Kommo, a
	// IA, um disparo.
	DeNos bool
	// PelaAPI separa, dentro do DeNos, o que saiu pela nossa integração (a IA,
	// o painel, a fila de envios) do que alguém digitou fora dela.
	PelaAPI bool
	Texto   string
	Em      time.Time
}

// HistoricoDoAparelho é a leitura do chat no próprio aparelho.
//
// Existe para a IA não entrar no meio de um atendimento que ela não viu. A
// conversa só existe para nós a partir da primeira mensagem que o webhook
// entrega: um número reconectado depois de dias fora, ou uma conta que acaba
// de conectar, chega com atendimentos em andamento no celular da equipe — e a
// IA respondia o lead como se fosse o primeiro contato (Sonhar, 16/10/2026).
//
// É opcional de propósito: a API oficial da Meta não lê histórico, e o
// provedor que não implementa simplesmente não informa — a ingestão segue
// como antes.
type HistoricoDoAparelho interface {
	// FalasDoChat devolve as mensagens mais recentes do chat com o contato,
	// da mais nova para a mais antiga, até `limite`.
	FalasDoChat(ctx context.Context, conta Credenciais, para string, limite int) ([]FalaDoAparelho, error)
}

// Erros que o pipeline trata de formas diferentes.
var (
	// ErrCanalDesconectado é recuperável: o job espera e tenta de novo, e o
	// alerta de WhatsApp caído dispara.
	ErrCanalDesconectado = errors.New("canal de WhatsApp desconectado")

	// ErrForaDaJanela significa que só um template aprovado passa agora.
	ErrForaDaJanela = errors.New("fora da janela de atendimento do canal")

	// ErrAssinaturaInvalida é um webhook que não veio de quem diz ter vindo.
	// Nunca processe, nunca reenfileire — descarte e registre.
	ErrAssinaturaInvalida = errors.New("assinatura do webhook não confere")

	// ErrLimiteDeEnvio é o provedor pedindo para desacelerar. Respeite: é o
	// caminho mais curto para o número do cliente ser banido.
	ErrLimiteDeEnvio = errors.New("limite de envio atingido")
)
