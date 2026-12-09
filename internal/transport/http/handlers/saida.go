package handlers

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
	"github.com/agenciabs7/kommohub/internal/domain/conversation"
	"github.com/agenciabs7/kommohub/internal/domain/integracao"
	"github.com/agenciabs7/kommohub/internal/domain/janela"
	"github.com/agenciabs7/kommohub/internal/integracao/protocolo"
	transport "github.com/agenciabs7/kommohub/internal/transport/http"
)

// A saída de uma conversa: por onde a resposta chega ao lead.
//
// Até o Instagram, todo envio era `s.whatsapp.X(creds, conv.Phone, …)` — o
// telefone era ao mesmo tempo quem é o lead e para onde se manda. Com dois
// canais, quem decide é o canal da conversa: o WhatsApp do número por onde o
// lead entrou, ou a conta do Instagram por onde ele escreveu. Os pontos de
// envio (turno, voz, produto, painel, fila) pedem a saída e mandam; nenhum
// deles sabe mais qual provedor está do outro lado.

// quemEnvia separa a resposta de uma pessoa da automática. No Instagram muda o
// prazo (7 dias contra 24 horas) e a marca; numa integração, a IA pode
// responder o fio em que a automação não entra (a pergunta do anúncio); no
// WhatsApp não muda nada.
type quemEnvia int

const (
	enviaAutomatico quemEnvia = iota // automação, cadência
	enviaHumano                      // atendente pelo painel
	enviaIA                          // o turno do agente
)

// saida é o canal de uma conversa, pronto para falar com o lead.
type saida interface {
	EnviarTexto(ctx context.Context, texto, idempotencia string) (conversation.IDExterno, error)
	EnviarMidia(ctx context.Context, tipo conversation.TipoMidia, url, legenda, nomeArquivo, idempotencia string) (conversation.IDExterno, error)
	// Digitando mostra ao lead que a resposta está sendo escrita. Falha aqui é
	// enfeite que não apareceu: quem chama nunca deixa de enviar por ela.
	Digitando(ctx context.Context) error
}

var (
	// errSemTelefone: conversa do WhatsApp sem número para onde mandar.
	errSemTelefone = errors.New("a conversa não tem telefone para envio")
	// errSemWhatsApp: o processo subiu sem provedor de WhatsApp.
	errSemWhatsApp = errors.New("WhatsApp indisponível neste processo")
	// errInstagramSemEnvio: o processo subiu sem o provedor do Instagram, ou a
	// conversa perdeu o IGSID.
	errInstagramSemEnvio = errors.New("o Instagram não está disponível nesta instalação")
	// errInstagramDesconectado: a conta do Instagram da conversa foi
	// desconectada ou expirou — só volta conectando de novo.
	errInstagramDesconectado = errors.New("o Instagram desta conversa está desconectado. Conecte de novo em Configurações › Instagram")
)

// erroForaDaJanela é a recusa da regra da Meta, com o motivo para a pessoa
// ler. errors.Is o reconhece como conversation.ErrForaDaJanela.
type erroForaDaJanela struct{ motivo string }

func (e erroForaDaJanela) Error() string { return e.motivo }

func (e erroForaDaJanela) Is(alvo error) bool { return alvo == conversation.ErrForaDaJanela }

// recusaDoCanal separa o "o canal não deixa" (desconectado, fora da janela)
// da falha de envio: a recusa não conta contra o número na fila, porque
// tentar de novo daria no mesmo.
func recusaDoCanal(err error) bool {
	var recusaDaPlataforma *protocolo.Erro
	return errors.Is(err, errInstagramSemEnvio) || errors.Is(err, errInstagramDesconectado) ||
		errors.Is(err, conversation.ErrForaDaJanela) ||
		errors.Is(err, errIntegracaoSemDestino) || errors.Is(err, errNadaAResponder) || errors.Is(err, errFioFechado) ||
		errors.Is(err, errAutomacaoNoFio) || errors.Is(err, errMidiaNoFio) || errors.Is(err, errIANoFio) ||
		errors.As(err, &erroTextoLongo{}) || errors.As(err, &recusaDaPlataforma)
}

// canalDaConversa lê o canal gravado: whatsapp, instagram ou o slug de uma
// integração. Vazio é conversa anterior à coluna. Quem decide por canal usa
// switch com os três casos — o "se não é Instagram, é WhatsApp" mandava a
// resposta de uma pergunta do Mercado Livre para o WhatsApp do telefone que
// por acaso estivesse na conversa.
func canalDaConversa(conv dbv1.Conversation) janela.Canal {
	if conv.Canal == "" {
		return janela.WhatsApp
	}
	return janela.Canal(conv.Canal)
}

// semDestino diz, sem ir ao banco nem ao provedor, se a conversa não tem para
// onde mandar. Os pontos de envio conferem isto ANTES de gravar qualquer
// coisa: resposta gravada que nunca chega ao lead é o pior silêncio.
func semDestino(conv dbv1.Conversation) error {
	switch {
	case canalDaConversa(conv) == janela.Instagram:
		if conv.InstagramUsuarioID == "" {
			return errInstagramSemEnvio
		}
		return nil
	case ehIntegracao(conv):
		if !conv.IntegracaoContaID.Valid || conv.IntegracaoUsuarioID == "" {
			return errIntegracaoSemDestino
		}
		return nil
	}
	if conv.Phone == "" {
		return errSemTelefone
	}
	return nil
}

// saidaDaConversa monta a saída da conversa. No WhatsApp é o número por onde o
// lead falou (credenciaisDaConversa): responder por outro faz o lead receber
// mensagem de um desconhecido e parte o histórico em dois chats.
func (s *Servidor) saidaDaConversa(ctx context.Context, contaID uuid.UUID, conv dbv1.Conversation, quem quemEnvia) (saida, error) {
	if err := semDestino(conv); err != nil {
		return nil, err
	}
	switch {
	case canalDaConversa(conv) == janela.Instagram:
		return s.saidaDoInstagram(ctx, contaID, conv, quem)
	case ehIntegracao(conv):
		return s.saidaDaIntegracao(ctx, contaID, conv, quem, nil)
	}
	if s.whatsapp == nil {
		return nil, errSemWhatsApp
	}
	creds, err := s.credenciaisDaConversa(ctx, contaID, conv.ID)
	if err != nil {
		return nil, err
	}
	return saidaWhatsApp{p: s.whatsapp, creds: creds, para: conv.Phone}, nil
}

type saidaWhatsApp struct {
	p     conversation.WhatsAppProvider
	creds conversation.Credenciais
	para  string
}

func (w saidaWhatsApp) EnviarTexto(ctx context.Context, texto, idem string) (conversation.IDExterno, error) {
	return w.p.EnviarTexto(ctx, w.creds, w.para, texto, idem)
}

func (w saidaWhatsApp) EnviarMidia(ctx context.Context, tipo conversation.TipoMidia, url, legenda, nomeArquivo, idem string) (conversation.IDExterno, error) {
	return w.p.EnviarMidia(ctx, w.creds, w.para, tipo, url, legenda, nomeArquivo, idem)
}

func (w saidaWhatsApp) Digitando(ctx context.Context) error {
	return w.p.Presenca(ctx, w.creds, w.para, conversation.PresencaDigitando)
}

// erroSemDestino traduz a falta de destino para a resposta da API. Erro que já
// é da API (credencial do WhatsApp que falta, com o caminho para configurar)
// passa como veio.
func erroSemDestino(err error) error {
	var recusaDaPlataforma *protocolo.Erro
	switch {
	case errors.Is(err, errSemTelefone):
		return transport.BadRequest("Esta conversa não tem telefone associado para envio.")
	case errors.As(err, &erroTextoLongo{}):
		return transport.BadRequest(primeiraMaiuscula(err.Error()) + ". Encurte e envie de novo.")
	case errors.Is(err, errFioFechado):
		return transport.Conflict("fio_fechado", "Esta pergunta já foi respondida ou não está mais no ar. Atualize a conversa.")
	case errors.Is(err, errNadaAResponder):
		return transport.Conflict("nada_a_responder", "Não há pergunta nem mensagem esperando resposta nesta conversa.")
	case errors.Is(err, errServicoSemRegras), errors.Is(err, integracao.ErrIndisponivel):
		return transport.Indisponivel("O serviço da integração não respondeu agora. Tente de novo em instantes.", err)
	case errors.As(err, &recusaDaPlataforma):
		return erroDoServico("", err)
	case errors.Is(err, errSemWhatsApp), recusaDoCanal(err):
		return transport.BadRequest(primeiraMaiuscula(strings.TrimSuffix(err.Error(), ".")) + ".")
	}
	return err
}

// motivoSemDestino é o motivo que a automação registra na execução.
func motivoSemDestino(err error) string {
	if errors.Is(err, errSemTelefone) {
		return "conversa sem telefone"
	}
	return err.Error()
}

// saidaDoInstagram é a conta do Instagram por onde o lead escreveu, com a
// janela da Meta conferida AGORA: a mensagem que esperou na fila pode ter
// perdido a janela enquanto esperava.
func (s *Servidor) saidaDoInstagram(ctx context.Context, contaID uuid.UUID, conv dbv1.Conversation, quem quemEnvia) (saida, error) {
	if s.instagram == nil || s.credenciais == nil {
		return nil, errInstagramSemEnvio
	}
	q := s.q()
	ig, err := q.InstagramDaConversaV1(ctx, dbv1.InstagramDaConversaV1Params{ConversationID: conv.ID, AccountID: contaID})
	if errors.Is(err, pgx.ErrNoRows) || err == nil && (ig.Status != "conectada" || ig.TokenRef == "") {
		return nil, errInstagramDesconectado
	}
	if err != nil {
		return nil, err
	}
	var ultima time.Time
	if em, err := q.UltimaFalaDoLeadV1(ctx, dbv1.UltimaFalaDoLeadV1Params{ConversationID: conv.ID, AccountID: contaID}); err == nil && em.Valid {
		ultima = em.Time
	}
	r := janela.Pode(janela.Instagram, ultima, quem == enviaHumano, time.Now())
	if !r.Pode {
		return nil, erroForaDaJanela{motivo: r.Motivo}
	}
	token, err := s.credenciais.AbrirRef(ig.TokenRef)
	if err != nil {
		return nil, err
	}
	return saidaInstagram{
		p:         s.instagram,
		d:         conversation.DestinoInstagram{Token: token, ContaIG: ig.IgUserID, Para: conv.InstagramUsuarioID},
		tagHumana: r.TagHumana,
	}, nil
}

type saidaInstagram struct {
	p         conversation.InstagramProvider
	d         conversation.DestinoInstagram
	tagHumana bool
}

func (i saidaInstagram) EnviarTexto(ctx context.Context, texto, _ string) (conversation.IDExterno, error) {
	return i.p.EnviarTexto(ctx, i.d, texto, i.tagHumana)
}

func (i saidaInstagram) EnviarMidia(ctx context.Context, tipo conversation.TipoMidia, url, _, _, _ string) (conversation.IDExterno, error) {
	return i.p.EnviarMidia(ctx, i.d, tipo, url, i.tagHumana)
}

func (i saidaInstagram) Digitando(ctx context.Context) error {
	return i.p.Digitando(ctx, i.d)
}

// linhaDoCanal conta ao modelo por onde a conversa passa, quando isso muda o
// jeito de escrever. O Instagram não mostra o *negrito* do WhatsApp — o lead
// veria os asteriscos.
func linhaDoCanal(conv dbv1.Conversation) string {
	if canalDaConversa(conv) != janela.Instagram { // a das integrações é linhaDaIntegracao
		return ""
	}
	linha := "\n\nCanal: Instagram Direct. Escreva texto simples, sem *negrito* nem outra formatação do WhatsApp."
	if conv.AnuncioTitulo != "" {
		linha += " Este lead chegou pelo anúncio \"" + conv.AnuncioTitulo + "\"."
	}
	return linha
}

// negritoDoWhatsApp é o *texto* que o modelo às vezes escreve mesmo pedido
// para não escrever.
var negritoDoWhatsApp = regexp.MustCompile(`\*([^*\n]+)\*`)

// partesParaOInstagram tira a formatação do WhatsApp e respeita o limite do
// Direct, que é em bytes: cada parte que passa vira mais de uma bolha.
func partesParaOInstagram(partes []string) []string {
	var out []string
	for _, p := range partes {
		out = append(out, conversation.DividirPorBytes(negritoDoWhatsApp.ReplaceAllString(p, "$1"), conversation.LimiteDeTextoInstagram)...)
	}
	return out
}

// avisoDoRobo é a frase com que a IA se identifica como automática, quando a
// vez pede: a primeira resposta da conversa, a primeira depois de um dia de
// silêncio e a primeira depois de um atendente — é o que a política da Meta
// exige. Vazio quando não é a vez.
func (s *Servidor) avisoDoRobo(ctx context.Context, contaID uuid.UUID, conv dbv1.Conversation) string {
	q := s.q()
	ultima, err := q.UltimaSaidaDaConversaV1(ctx, dbv1.UltimaSaidaDaConversaV1Params{ConversationID: conv.ID, AccountID: contaID})
	if err == nil && ultima.Author == "ai" && time.Since(ultima.CreatedAt.Time) < janela.Automatica {
		return ""
	}
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return ""
	}
	ig, err := q.InstagramDaConversaV1(ctx, dbv1.InstagramDaConversaV1Params{ConversationID: conv.ID, AccountID: contaID})
	if err != nil {
		return ""
	}
	empresa, _ := q.BuscarNomeContaV1(ctx, contaID)
	return strings.TrimSpace(strings.ReplaceAll(ig.AvisoAutomatico, "{{empresa}}", empresa))
}
