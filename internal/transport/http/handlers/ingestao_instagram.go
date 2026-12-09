package handlers

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/agenciabs7/kommohub/api/gen"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
	"github.com/agenciabs7/kommohub/internal/domain/account"
	"github.com/agenciabs7/kommohub/internal/domain/conversation"
	transport "github.com/agenciabs7/kommohub/internal/transport/http"
)

// A entrada do Instagram Direct.
//
// O webhook da Meta vira conversa e mensagem, e a fala do lead segue o MESMO
// caminho da do WhatsApp (reagirAEntrada): opt-out, automações de mensagem
// recebida e o turno da IA. O que muda é quem o lead é — o IGSID dentro da
// conta do Instagram, não um telefone — e que a Meta assina o que manda.

// VerifyInstagramWebhook responde à verificação que a Meta faz ao cadastrar o
// webhook no app do cliente.
func (s *Servidor) VerifyInstagramWebhook(ctx context.Context, req gen.VerifyInstagramWebhookRequestObject) (gen.VerifyInstagramWebhookResponseObject, error) {
	recusar := transport.Forbidden("O token de verificação não confere com o desta conta. Copie o token de Configurações › Instagram.")
	if s.credenciais == nil || deref(req.Params.HubMode) != "subscribe" {
		return nil, recusar
	}
	dados, err := s.credenciais.Instagram(ctx, req.AccountID)
	if err != nil || dados.VerifyToken == "" ||
		!hmac.Equal([]byte(deref(req.Params.HubVerifyToken)), []byte(dados.VerifyToken)) {
		return nil, recusar
	}
	return gen.VerifyInstagramWebhook200TextResponse(deref(req.Params.HubChallenge)), nil
}

// ReceiveInstagramWebhook recebe o que a Meta entrega. Responde 200 mesmo
// quando um evento falha no processamento: a Meta reentregaria o lote
// inteiro por 36 horas, e o que já entrou é deduplicado — o evento que falhou
// fica no log com o motivo.
func (s *Servidor) ReceiveInstagramWebhook(ctx context.Context, req gen.ReceiveInstagramWebhookRequestObject) (gen.ReceiveInstagramWebhookResponseObject, error) {
	if s.instagram == nil || s.credenciais == nil {
		return nil, transport.NotFound("Esta instalação não recebe mensagens do Instagram.")
	}
	dados, err := s.credenciais.Instagram(ctx, req.AccountID)
	if err != nil {
		return nil, transport.Interno(err)
	}
	corpo := transport.CorpoCru(ctx)
	if !assinaturaDaMetaConfere(corpo, deref(req.Params.XHubSignature256), dados.AppSecret, dados.MetaAppSecret) {
		s.log.WarnContext(ctx, "webhook do Instagram com assinatura que não confere", "conta", req.AccountID)
		return nil, transport.Unauthorized("A assinatura do webhook não confere com o app do Instagram desta conta.")
	}
	eventos, err := s.instagram.InterpretarWebhook(corpo)
	if err != nil {
		return nil, transport.BadRequest("Não consegui ler o webhook do Instagram.")
	}
	for _, ev := range eventos {
		if err := s.ProcessarEventoInstagram(ctx, req.AccountID, ev); err != nil {
			s.log.WarnContext(ctx, "evento do Instagram não processado", "conta", req.AccountID,
				"tipo", ev.Tipo, "id", ev.IDExterno, "err", err)
		}
	}
	return gen.ReceiveInstagramWebhook200Response{}, nil
}

// assinaturaDaMetaConfere confere o X-Hub-Signature-256 (sha256=<hex> do HMAC
// do corpo bruto). Mais de um segredo porque há app em que quem assina é o
// segredo do produto Instagram, e há app em que é o do app da Meta.
func assinaturaDaMetaConfere(corpo []byte, cabecalho string, segredos ...string) bool {
	recebida, ok := strings.CutPrefix(strings.TrimSpace(cabecalho), "sha256=")
	if !ok || len(corpo) == 0 {
		return false
	}
	mac, err := hex.DecodeString(recebida)
	if err != nil {
		return false
	}
	for _, segredo := range segredos {
		if segredo == "" {
			continue
		}
		h := hmac.New(sha256.New, []byte(segredo))
		h.Write(corpo)
		if hmac.Equal(mac, h.Sum(nil)) {
			return true
		}
	}
	return false
}

// ProcessarEventoInstagram ingere um evento já normalizado.
func (s *Servidor) ProcessarEventoInstagram(ctx context.Context, contaID uuid.UUID, ev conversation.EventoInstagram) error {
	ig, err := s.q().BuscarInstagramContaPorIGV1(ctx, dbv1.BuscarInstagramContaPorIGV1Params{AccountID: contaID, IgUserID: ev.ContaIG})
	if errors.Is(err, pgx.ErrNoRows) || err == nil && ig.Status != "conectada" {
		// Conta do Instagram que não é desta conta, ou que foi desconectada: a
		// inscrição na Meta pode sobreviver ao botão de desconectar.
		return nil
	}
	if err != nil {
		return err
	}
	if novo, err := s.registrarEventoInstagram(ctx, contaID, ev); err != nil || !novo {
		return err
	}
	switch ev.Tipo {
	case conversation.EventoMensagemInstagram:
		if ev.Eco {
			return s.ecoDoInstagram(ctx, contaID, ig, ev)
		}
		return s.mensagemDoLeadNoInstagram(ctx, contaID, ig, ev)
	case conversation.EventoComentarioInstagram:
		return s.comentarioNoInstagram(ctx, contaID, ig, ev)
	case conversation.EventoReferenciaInstagram:
		// O lead abriu a conversa por anúncio ou link, sem escrever: só
		// anota a origem se a conversa já existe — quem ainda não escreveu não
		// vira conversa.
		if conv, err := s.q().BuscarConversaInstagramV1(ctx, dbv1.BuscarConversaInstagramV1Params{
			AccountID: contaID, InstagramContaID: pgUUID(ig.ID), Igsid: ev.De,
		}); err == nil {
			s.anotarAnuncio(ctx, contaID, conv, ev.Anuncio, true)
		}
	}
	return nil
}

// registrarEventoInstagram guarda o evento e diz se é novo. A Meta reentrega
// por até 36 horas; a chave é o id dela.
func (s *Servidor) registrarEventoInstagram(ctx context.Context, contaID uuid.UUID, ev conversation.EventoInstagram) (bool, error) {
	id := string(ev.IDExterno)
	if id == "" { // referência sem mensagem: não tem id da Meta
		id = ev.De + "@" + ev.Em.UTC().Format(time.RFC3339Nano)
	}
	carga, err := json.Marshal(ev)
	if err != nil {
		return false, err
	}
	novo := false
	err = postgres.InTenantTx(ctx, s.pool, contaID, func(tx pgx.Tx) error {
		_, err := dbv1.New(tx).RegistrarWebhookEventV1(ctx, dbv1.RegistrarWebhookEventV1Params{
			AccountID: pgUUID(contaID), Source: "instagram", ExternalID: string(ev.Tipo) + ":" + id, Payload: carga,
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		novo = err == nil
		return err
	})
	return novo, err
}

// mensagemDoLeadNoInstagram é a fala do lead: acha ou cria a conversa, grava a
// mensagem e dispara o que a fala do lead dispara.
func (s *Servidor) mensagemDoLeadNoInstagram(ctx context.Context, contaID uuid.UUID, ig dbv1.InstagramConta, ev conversation.EventoInstagram) error {
	conv, criada, err := s.conversaDoInstagram(ctx, contaID, ig, ev, true)
	if err != nil {
		return err
	}
	// A conversa aberta por um comentário nasceu sem card; ele nasce na
	// primeira mensagem do lead no Direct (comentário não conta como fala). Só
	// na primeira: tentar de novo a cada mensagem abriria cópias quando uma
	// criação dá timeout mas acontece.
	cardAgora := false
	if !criada && conv.ExternalLeadID == nil {
		if _, err := s.q().UltimaFalaDoLeadV1(ctx, dbv1.UltimaFalaDoLeadV1Params{ConversationID: conv.ID, AccountID: contaID}); errors.Is(err, pgx.ErrNoRows) {
			conv = s.cardNaPrimeiraMensagem(ctx, contaID, conv, ev.Anuncio)
			cardAgora = conv.ExternalLeadID != nil
		}
	}
	// Quando o card acabou de nascer — com a conversa ou agora —, a nota de
	// origem dele já levou o anúncio.
	conv = s.anotarAnuncio(ctx, contaID, conv, ev.Anuncio, !criada && !cardAgora)
	s.distribuirSeConfigurado(ctx, contaID, conv, "criacao")

	tipo, corpo, midia := conteudoDoInstagram(ev)
	var audio audioDeEntrada
	if tipo == string(conversation.Audio) && midia != "" {
		// O áudio é baixado, guardado e transcrito como o do WhatsApp: sem o
		// texto antes do insert, o turno que reage a esta mensagem não o veria.
		if dados, mime, err := baixarAnexo(ctx, midia); err == nil {
			audio = s.processarAudioBaixado(ctx, contaID, conv,
				conversation.EventoEntrada{IDExterno: ev.IDExterno, MidiaID: string(ev.IDExterno), Tipo: conversation.Audio}, dados, mime)
			midia = ""
		} else {
			s.log.WarnContext(ctx, "não baixei o áudio do Instagram", "conversa", conv.ID, "err", err)
		}
	}
	inserida, err := s.gravarMensagemInstagram(ctx, contaID, conv, ev, "in", "lead", tipo, corpo, midia, audio)
	if err != nil || !inserida {
		return err
	}
	s.anexosSeguintes(ctx, contaID, conv, ev, "in", "lead")
	s.telefoneInformado(ctx, contaID, conv, ev.Texto)
	s.publicarEvento(ctx, contaID, eventoMensagemCriada, conv.ID)
	s.publicarEvento(ctx, contaID, eventoConversaAlterada, conv.ID)
	// Relida: a entrada reabre a conversa encerrada e soma o não-lido.
	if atual, err := s.q().BuscarConversaV1(ctx, dbv1.BuscarConversaV1Params{ID: conv.ID, AccountID: contaID}); err == nil {
		conv = atual
	}
	texto := corpo
	if texto == "" {
		texto = audio.Transcricao
	}
	s.reagirAEntrada(ctx, contaID, conv, conversation.EventoEntrada{
		IDExterno: ev.IDExterno, Texto: texto, Tipo: conversation.TipoMensagem(tipo), Em: ev.Em,
	})
	return nil
}

// conversaDoInstagram acha a conversa do lead ou a cria — uma criação por lead
// por vez, como no WhatsApp: duas mensagens seguidas de quem escreve pela
// primeira vez abririam dois cards no Kommo. criada diz se foi esta chamada
// que a criou.
func (s *Servidor) conversaDoInstagram(ctx context.Context, contaID uuid.UUID, ig dbv1.InstagramConta, ev conversation.EventoInstagram, comCard bool) (dbv1.Conversation, bool, error) {
	buscar := func(q *dbv1.Queries) (dbv1.Conversation, error) {
		return q.BuscarConversaInstagramV1(ctx, dbv1.BuscarConversaInstagramV1Params{
			AccountID: contaID, InstagramContaID: pgUUID(ig.ID), Igsid: ev.De,
		})
	}
	if conv, err := buscar(s.q()); !errors.Is(err, pgx.ErrNoRows) {
		return conv, false, err
	}
	chave := "ig:" + ig.ID.String() + ":" + ev.De
	type resultado struct {
		conv   dbv1.Conversation
		criada bool
	}
	v, err, _ := s.criacoesDeConversa.Do(chave, func() (any, error) {
		ctx, cancelar := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancelar()
		if conv, err := buscar(s.q()); !errors.Is(err, pgx.ErrNoRows) {
			return resultado{conv, false}, err
		}
		conv, criada, err := s.criarConversaDoInstagram(ctx, contaID, ig, ev, chave, buscar, comCard)
		return resultado{conv, criada}, err
	})
	if err != nil {
		return dbv1.Conversation{}, false, err
	}
	r := v.(resultado)
	return r.conv, r.criada, nil
}

func (s *Servidor) criarConversaDoInstagram(ctx context.Context, contaID uuid.UUID, ig dbv1.InstagramConta, ev conversation.EventoInstagram,
	chave string, buscar func(*dbv1.Queries) (dbv1.Conversation, error), comCard bool,
) (dbv1.Conversation, bool, error) {
	// Quem escreveu: nome e @ pelo perfil, que a Meta só entrega depois que a
	// pessoa mandou mensagem. Sem perfil, a conversa nasce assim mesmo.
	var perfil conversation.PerfilInstagram
	if token, err := s.credenciais.AbrirRef(ig.TokenRef); err == nil {
		if p, err := s.instagram.Perfil(ctx, token, ev.De); err == nil {
			perfil = p
		} else {
			s.log.WarnContext(ctx, "não li o perfil de quem escreveu no Instagram", "conta", contaID, "err", err)
		}
	}
	// Quem só comentou ainda não autorizou a leitura do perfil: o @ vem no
	// próprio comentário.
	if perfil.Usuario == "" {
		perfil.Usuario = ev.Usuario
	}
	nome := strings.TrimSpace(perfil.Nome)
	if nome == "" && perfil.Usuario != "" {
		nome = "@" + perfil.Usuario
	}
	if nome == "" {
		nome = "Lead do Instagram"
	}

	// O card nasce na primeira mensagem, como no WhatsApp — fora da transação,
	// porque é HTTP. A conversa aberta por um comentário nasce sem ele: quem só
	// comentou ainda não conversou.
	var leadExterno *int64
	var funil, etapa string
	if comCard {
		leadExterno, funil, etapa = s.cardDoInstagram(ctx, contaID, nome, perfil.Usuario, ev.Anuncio)
	} else if primeira, err := s.q().PrimeiraEtapaDaContaV1(ctx, contaID); err == nil {
		funil, etapa = primeira.Funil, primeira.Etapa
	}

	var conv dbv1.Conversation
	criada := false
	err := postgres.InTenantTx(ctx, s.pool, contaID, func(tx pgx.Tx) error {
		q := dbv1.New(tx)
		if err := q.TravarChaveConversaV1(ctx, chave); err != nil {
			return err
		}
		if c, err := buscar(q); !errors.Is(err, pgx.ErrNoRows) {
			conv = c
			return err
		}
		c, err := q.CriarConversaInstagramV1(ctx, dbv1.CriarConversaInstagramV1Params{
			AccountID: contaID, InstagramContaID: pgUUID(ig.ID), Igsid: ev.De, Usuario: perfil.Usuario, Foto: perfil.Foto,
			Agora: pgTimestamptz(time.Now()), Name: nome, ExternalLeadID: leadExterno, Funnel: funil, Stage: etapa,
		})
		if errors.Is(err, pgx.ErrNoRows) {
			conv, err = buscar(q)
			return err
		}
		conv, criada = c, err == nil
		return err
	})
	return conv, criada, err
}

// cardDoInstagram abre o card no Kommo do lead que escreveu pela primeira vez:
// sem telefone, com o nome e o @, e uma nota dizendo de onde ele veio.
// Melhor-esforço: sem Kommo, ou com o Kommo fora, a conversa nasce sem card e
// na primeira etapa do funil da plataforma.
func (s *Servidor) cardDoInstagram(ctx context.Context, contaID uuid.UUID, nome, usuario string, anuncio *conversation.AnuncioInstagram) (*int64, string, string) {
	var funil, etapa string
	var leadExterno *int64
	if kc, err := s.clienteKommo(ctx, contaID); err == nil {
		id, err := kc.CriarLeadCom(ctx, account.NovoLead{Nome: nome, Instagram: usuario})
		if err != nil || id == 0 {
			s.log.WarnContext(ctx, "não consegui criar o card do lead do Instagram no Kommo", "conta", contaID, "err", err)
		} else {
			leadExterno = &id
			if err := kc.CriarNota(ctx, id, notaDeOrigemDoInstagram(usuario, anuncio)); err != nil {
				s.log.WarnContext(ctx, "card do Instagram sem a nota de origem", "lead", id, "err", err)
			}
			funil, etapa, _ = s.EtapaDoCard(ctx, contaID, kc, id)
		}
	}
	if funil == "" {
		if primeira, err := s.q().PrimeiraEtapaDaContaV1(ctx, contaID); err == nil {
			funil, etapa = primeira.Funil, primeira.Etapa
		}
	}
	return leadExterno, funil, etapa
}

func notaDeOrigemDoInstagram(usuario string, anuncio *conversation.AnuncioInstagram) string {
	nota := "Chegou pelo Instagram Direct."
	if usuario != "" {
		nota = fmt.Sprintf("Chegou pelo Instagram Direct: @%s — https://instagram.com/%s", usuario, usuario)
	}
	if linha := linhaDoAnuncio(anuncio); linha != "" {
		nota += "\n" + linha
	}
	return nota
}

func linhaDoAnuncio(a *conversation.AnuncioInstagram) string {
	switch {
	case a == nil:
		return ""
	case a.Titulo != "":
		return fmt.Sprintf("Veio pelo anúncio \"%s\" (id %s).", a.Titulo, a.ID)
	case a.ID != "":
		return "Veio pelo anúncio de id " + a.ID + "."
	case a.Ref != "":
		return "Veio pelo link com a referência \"" + a.Ref + "\"."
	}
	return ""
}

// anotarAnuncio guarda a primeira origem da conversa — o lead que voltou por
// outro anúncio continua atribuído ao que o trouxe — e, com notaNoCard, a
// registra no card. Devolve a conversa com a origem.
func (s *Servidor) anotarAnuncio(ctx context.Context, contaID uuid.UUID, conv dbv1.Conversation, a *conversation.AnuncioInstagram, notaNoCard bool) dbv1.Conversation {
	if a == nil || conv.AnuncioID != "" {
		return conv
	}
	id, titulo := a.ID, a.Titulo
	if id == "" {
		id, titulo = "ref:"+a.Ref, "Link com a referência \""+a.Ref+"\""
	}
	n, err := s.q().DefinirAnuncioDaConversaV1(ctx, dbv1.DefinirAnuncioDaConversaV1Params{
		ID: conv.ID, AccountID: contaID, AnuncioID: id, AnuncioTitulo: titulo,
	})
	if err != nil || n == 0 {
		return conv
	}
	conv.AnuncioID, conv.AnuncioTitulo = id, titulo
	if notaNoCard && conv.ExternalLeadID != nil {
		if kc, err := s.clienteKommo(ctx, contaID); err == nil {
			_ = kc.CriarNota(ctx, *conv.ExternalLeadID, linhaDoAnuncio(a))
		}
	}
	return conv
}

// conteudoDoInstagram traduz a mensagem do Direct no que a thread guarda.
func conteudoDoInstagram(ev conversation.EventoInstagram) (tipo, corpo, midia string) {
	texto := strings.TrimSpace(ev.Texto)
	switch {
	case ev.MencaoEmStory:
		// A mídia da menção não pode ser guardada — regra da Meta.
		return string(conversation.Evento), "Mencionou a conta num story.", ""
	case ev.RespostaAStory:
		if texto == "" {
			return string(conversation.Texto), "Respondeu ao seu story.", ""
		}
		return string(conversation.Texto), "Respondeu ao seu story: " + texto, ""
	case len(ev.Anexos) > 0:
		return conteudoDoAnexo(ev.Anexos[0], texto)
	}
	return string(conversation.Texto), texto, ""
}

// conteudoDoAnexo é como um anexo do Direct entra na thread. O texto da DM vai
// no primeiro; os anexos seguintes entram sem ele.
func conteudoDoAnexo(a conversation.AnexoInstagram, texto string) (tipo, corpo, midia string) {
	switch a.Tipo {
	case "image":
		return string(conversation.Imagem), texto, a.URL
	case "video":
		return string(conversation.Video), texto, a.URL
	case "audio":
		return string(conversation.Audio), texto, a.URL
	case "file":
		return string(conversation.Documento), texto, a.URL
	case "ig_post", "share", "ig_reel", "reel":
		return string(conversation.Texto), strings.TrimSpace("Compartilhou uma publicação: " + a.URL + " " + texto), ""
	}
	return string(conversation.Texto), strings.TrimSpace("Mandou um anexo do Instagram (" + a.Tipo + "). " + texto), ""
}

// anexosSeguintes grava, uma mensagem cada, os anexos depois do primeiro — o
// lead que manda três fotos numa DM só via a primeira. O id é o da DM com a
// posição (mid:1, mid:2): reentrega não duplica. Menção em story não tem
// anexos seguintes a guardar: a mídia dela é da Meta.
func (s *Servidor) anexosSeguintes(ctx context.Context, contaID uuid.UUID, conv dbv1.Conversation, ev conversation.EventoInstagram, direcao, autor string) {
	if ev.MencaoEmStory || len(ev.Anexos) < 2 {
		return
	}
	for i, a := range ev.Anexos[1:] {
		tipo, corpo, midia := conteudoDoAnexo(a, "")
		parte := ev
		parte.IDExterno = conversation.IDExterno(fmt.Sprintf("%s:%d", ev.IDExterno, i+1))
		if _, err := s.gravarMensagemInstagram(ctx, contaID, conv, parte, direcao, autor, tipo, corpo, midia, audioDeEntrada{}); err != nil {
			s.log.WarnContext(ctx, "anexo seguinte do Direct não gravado", "conversa", conv.ID, "id_externo", parte.IDExterno, "err", err)
		}
	}
}

func (s *Servidor) gravarMensagemInstagram(ctx context.Context, contaID uuid.UUID, conv dbv1.Conversation, ev conversation.EventoInstagram,
	direcao, autor, tipo, corpo, midia string, audio audioDeEntrada,
) (bool, error) {
	externo := string(ev.IDExterno)
	inserida := false
	var gravada dbv1.Message
	err := postgres.InTenantTx(ctx, s.pool, contaID, func(tx pgx.Tx) error {
		q := dbv1.New(tx)
		m, err := q.InserirMensagemInstagramV1(ctx, dbv1.InserirMensagemInstagramV1Params{
			AccountID: contaID, ConversationID: conv.ID, Direction: direcao, Author: autor,
			Type: tipo, Body: corpo, ExternalID: &externo, MediaUrl: midia,
			Transcription: audio.Transcricao, MediaKey: audio.Chave, MediaMime: audio.Mime, DurationSeconds: i32(audio.Segundos),
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil // reentrega: já gravada
		}
		if err != nil {
			return fmt.Errorf("gravando a mensagem %s do Instagram: %w", externo, err)
		}
		inserida, gravada = true, m
		if direcao == "in" {
			if err := q.ReabrirConversaPorMensagemV1(ctx, dbv1.ReabrirConversaPorMensagemV1Params{ID: conv.ID, AccountID: contaID}); err != nil {
				return err
			}
			return q.RegistrarEntradaConversaV1(ctx, dbv1.RegistrarEntradaConversaV1Params{ID: conv.ID, AccountID: contaID})
		}
		return q.TocarConversaV1(ctx, dbv1.TocarConversaV1Params{ID: conv.ID, AccountID: contaID})
	})
	// O link do CDN da Meta expira em dias: a imagem, o vídeo e o PDF são
	// guardados, e o link fica só até o arquivo chegar.
	if err == nil && inserida && midia != "" && ehMidiaParaGuardar(tipo) {
		s.guardarMidiaRecebida(ctx, contaID, gravada, func(ctx context.Context) ([]byte, string, error) {
			return baixarAnexo(ctx, midia)
		})
	}
	return inserida, err
}

// esperaPeloProprioEco: a resposta da Meta ao nosso envio e o eco dele chegam
// por caminhos diferentes, e o eco pode chegar antes de a linha da mensagem
// ganhar o id. É a janela em que o eco ainda pode ser nosso.
const esperaPeloProprioEco = 3 * time.Second

// ecoDoInstagram é uma mensagem que saiu da própria conta. Se foi o KommoHub
// que mandou, já está na thread. Se não, alguém respondeu pelo app do
// Instagram: é fala humana, e a conversa passa para a equipe — sem isto, a IA
// e o atendente respondiam o lead ao mesmo tempo.
func (s *Servidor) ecoDoInstagram(ctx context.Context, contaID uuid.UUID, ig dbv1.InstagramConta, ev conversation.EventoInstagram) error {
	q := s.q()
	conv, err := q.BuscarConversaInstagramV1(ctx, dbv1.BuscarConversaInstagramV1Params{
		AccountID: contaID, InstagramContaID: pgUUID(ig.ID), Igsid: ev.Para,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil // a empresa não inicia conversa; sem conversa, não é com um lead nosso
	}
	if err != nil {
		return err
	}
	externo := string(ev.IDExterno)
	texto := strings.TrimSpace(ev.Texto)
	// Nossa pelo id, ou — o que a equipe mandou pelo painel guarda a chave de
	// idempotência, não o id da Meta — pelo texto recém-enviado. Sem a segunda
	// forma, cada mensagem do painel aparecia duas vezes na thread.
	nossa := func() bool {
		if _, err := q.BuscarMensagemPorExternoV1(ctx, dbv1.BuscarMensagemPorExternoV1Params{
			AccountID: contaID, ConversationID: conv.ID, ExternalID: &externo,
		}); err == nil {
			return true
		}
		if texto == "" {
			return false
		}
		doPainel, err := q.EcoDeEnvioDoPainelV1(ctx, dbv1.EcoDeEnvioDoPainelV1Params{
			ConversationID: conv.ID, AccountID: contaID, Body: texto,
		})
		return err == nil && doPainel
	}
	if nossa() {
		return nil
	}
	if texto != "" {
		if _, err := q.AdotarEcoDaIAV1(ctx, dbv1.AdotarEcoDaIAV1Params{
			ExternalID: &externo, ConversationID: conv.ID, AccountID: contaID, Body: texto,
		}); err == nil {
			return nil
		}
	}
	for prazo := time.Now().Add(esperaPeloProprioEco); time.Now().Before(prazo); {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
		if nossa() {
			return nil
		}
	}

	// Nenhuma mensagem nossa casou: é resposta dada pelo app do Instagram. O
	// log é o que confere, no tráfego real, que o id do nosso envio é o id do
	// eco — se não for, cada envio aparece aqui.
	s.log.InfoContext(ctx, "eco do Instagram sem mensagem nossa: gravado como resposta pelo app",
		"conversa", conv.ID, "id_externo", externo)
	tipo, corpo, midia := conteudoDoInstagram(ev)
	inserida, err := s.gravarMensagemInstagram(ctx, contaID, conv, ev, "out", "human", tipo, corpo, midia, audioDeEntrada{})
	if err != nil || !inserida {
		return err
	}
	s.anexosSeguintes(ctx, contaID, conv, ev, "out", "human")
	if _, err := q.AssumirConversaV1(ctx, dbv1.AssumirConversaV1Params{ID: conv.ID, AccountID: contaID}); err != nil {
		s.log.WarnContext(ctx, "não assumi a conversa depois da resposta pelo app do Instagram", "conversa", conv.ID, "err", err)
	}
	s.publicarEvento(ctx, contaID, eventoMensagemCriada, conv.ID)
	s.dispararMensagemEnviada(ctx, contaID, conv, corpo)
	return nil
}

// telefoneNoTexto acha um telefone brasileiro no que o lead escreveu —
// "(31) 98888-7777", "31988887777", "+55 31 9 8888 7777".
var telefoneNoTexto = regexp.MustCompile(`(?:\+?55[\s.-]?)?\(?\d{2}\)?[\s.-]?9?[\s.-]?\d{4}[\s.-]?\d{4}`)

// telefoneInformado grava o telefone que o lead do Instagram informou: na
// conversa, e no contato do card no Kommo — é por ele que a busca por telefone
// acha este lead quando ele escrever pelo WhatsApp.
func (s *Servidor) telefoneInformado(ctx context.Context, contaID uuid.UUID, conv dbv1.Conversation, texto string) {
	if conv.Phone != "" {
		return
	}
	var fone string
	for _, candidato := range telefoneNoTexto.FindAllString(texto, 3) {
		if t, erro := account.NormalizarTelefoneBR(candidato, ""); erro == nil && !t.Estrangeiro {
			fone = t.Digitos
			break
		}
	}
	if fone == "" {
		return
	}
	n, err := s.q().DefinirTelefoneDaConversaV1(ctx, dbv1.DefinirTelefoneDaConversaV1Params{ID: conv.ID, AccountID: contaID, Phone: fone})
	if err != nil || n == 0 || conv.ExternalLeadID == nil {
		return
	}
	kc, err := s.clienteKommo(ctx, contaID)
	if err != nil {
		return
	}
	lead, err := kc.LeadPorID(ctx, *conv.ExternalLeadID)
	if err != nil || lead.ContatoID == 0 {
		s.log.WarnContext(ctx, "telefone do lead do Instagram sem contato para gravar", "lead", *conv.ExternalLeadID, "err", err)
		return
	}
	if err := kc.AdicionarTelefoneAoContato(ctx, lead.ContatoID, fone); err != nil {
		s.log.WarnContext(ctx, "não gravei o telefone do lead do Instagram no Kommo", "lead", *conv.ExternalLeadID, "err", err)
	}
}

// baixarAnexo busca o anexo que a Meta entrega por URL — o áudio do lead, para
// guardar e transcrever. O teto evita que um anexo enorme vire memória.
func baixarAnexo(ctx context.Context, url string) ([]byte, string, error) {
	const teto = 25 << 20
	ctx, cancelar := context.WithTimeout(ctx, 30*time.Second)
	defer cancelar()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, "", err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("a Meta devolveu HTTP %d para o anexo", resp.StatusCode)
	}
	dados, err := io.ReadAll(io.LimitReader(resp.Body, teto+1))
	if err != nil {
		return nil, "", err
	}
	if len(dados) > teto {
		return nil, "", errors.New("anexo maior que 25 MB")
	}
	mime := resp.Header.Get("Content-Type")
	if i := strings.Index(mime, ";"); i >= 0 {
		mime = mime[:i]
	}
	return dados, strings.TrimSpace(mime), nil
}

// comentarioNoInstagram é o comentário num post ou reels da conta. Vira
// conversa só quando a conta tem regra de comentário ativa: comentário é
// público e numeroso, e encher o painel de quem só comentou não ajuda ninguém.
// A conversa nasce sem card — quem só comentou ainda não conversou — e o
// comentário não abre a janela do Direct: a resposta privada da regra é a
// única mensagem que a Meta deixa mandar.
func (s *Servidor) comentarioNoInstagram(ctx context.Context, contaID uuid.UUID, ig dbv1.InstagramConta, ev conversation.EventoInstagram) error {
	if ev.De == "" || ev.De == ig.IgUserID || ev.Usuario != "" && strings.EqualFold(ev.Usuario, ig.Usuario) {
		return nil // comentário (ou resposta) da própria conta
	}
	if !s.temRegraAtiva(ctx, contaID, gen.TriggerTypeComentarioInstagram) {
		return nil
	}
	conv, _, err := s.conversaDoInstagram(ctx, contaID, ig, ev, false)
	if err != nil {
		return err
	}
	var link string
	if ev.MidiaID != "" {
		if token, err := s.credenciais.AbrirRef(ig.TokenRef); err == nil {
			if l, err := s.instagram.LinkDaPublicacao(ctx, token, ev.MidiaID); err == nil {
				link = l
			} else {
				s.log.WarnContext(ctx, "não li o link da publicação comentada", "midia", ev.MidiaID, "err", err)
			}
		}
	}
	inserida, err := s.gravarMensagemInstagram(ctx, contaID, conv, ev, "in", "lead", string(gen.MessageTypeComment),
		strings.TrimSpace(ev.Texto), link, audioDeEntrada{})
	if err != nil || !inserida {
		return err
	}
	s.publicarEvento(ctx, contaID, eventoMensagemCriada, conv.ID)
	s.publicarEvento(ctx, contaID, eventoConversaAlterada, conv.ID)

	ctxAuto := s.montarContextoAutomacao(ctx, contaID, conv, contextoEvento{Mensagem: ev.Texto})
	ctxAuto.LinkDaPublicacao = link
	_, err = s.AvaliarAutomacoes(comComentario(ctx, comentarioDoGatilho{ID: string(ev.IDExterno)}), contaID,
		gen.TriggerTypeComentarioInstagram, conv, ctxAuto)
	return err
}

// temRegraAtiva diz se a conta tem alguma regra ativa com o gatilho.
func (s *Servidor) temRegraAtiva(ctx context.Context, contaID uuid.UUID, gatilho gen.TriggerType) bool {
	regras, err := s.q().ListarAutomacoesV1(ctx, contaID)
	if err != nil {
		return false
	}
	for _, r := range regras {
		if r.Active && r.TriggerType == string(gatilho) {
			return true
		}
	}
	return false
}

// cardNaPrimeiraMensagem abre o card da conversa que nasceu de um comentário,
// quando o lead escreve no Direct pela primeira vez.
func (s *Servidor) cardNaPrimeiraMensagem(ctx context.Context, contaID uuid.UUID, conv dbv1.Conversation, anuncio *conversation.AnuncioInstagram) dbv1.Conversation {
	if _, err := s.clienteKommo(ctx, contaID); err != nil {
		return conv
	}
	lead, funil, etapa := s.cardDoInstagram(ctx, contaID, conv.Name, conv.InstagramUsuario, anuncio)
	if lead == nil {
		return conv
	}
	if n, err := s.q().DefinirCardDaConversaInstagramV1(ctx, dbv1.DefinirCardDaConversaInstagramV1Params{
		ID: conv.ID, AccountID: contaID, ExternalLeadID: lead, Funnel: funil, Stage: etapa,
	}); err != nil || n == 0 {
		return conv
	}
	conv.ExternalLeadID, conv.Funnel, conv.Stage = lead, funil, etapa
	return conv
}
