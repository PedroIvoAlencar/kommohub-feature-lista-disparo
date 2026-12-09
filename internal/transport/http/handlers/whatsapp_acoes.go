package handlers

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/agenciabs7/kommohub/api/gen"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
	"github.com/agenciabs7/kommohub/internal/domain/conversation"
	"github.com/agenciabs7/kommohub/internal/domain/credencial"
	"github.com/agenciabs7/kommohub/internal/domain/integracao"
	"github.com/agenciabs7/kommohub/internal/integracao/protocolo"
	transport "github.com/agenciabs7/kommohub/internal/transport/http"
)

// Ações do canal de WhatsApp: parear (QR), revalidar, desconectar e enviar
// mensagem pelo painel. Tudo passa pela porta WhatsAppProvider — o uazapi é a
// implementação de hoje, não uma amarra dos handlers.

// validadeDoQR é o prazo do QR do uazapi (docs/uazapi.md §3: ~2 minutos).
const validadeDoQR = 2 * time.Minute

// ConnectWhatsapp inicia o pareamento e devolve o QR. Se o número já está
// conectado, recusa com 409 — desconectar primeiro é uma decisão explícita.
func (s *Servidor) ConnectWhatsapp(ctx context.Context, req gen.ConnectWhatsappRequestObject) (gen.ConnectWhatsappResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	creds, err := s.credenciaisWhatsApp(ctx, req.AccountID)
	if err != nil {
		return nil, err
	}

	// O estado real mora no provedor; o espelho local pode estar velho.
	if atual, err := s.whatsapp.Status(ctx, creds); err == nil && atual.Estado == conversation.Conectado {
		return nil, transport.Conflict("ja_conectado", "Este número já está conectado. Desconecte antes de parear de novo.")
	}

	canal, err := s.whatsapp.Conectar(ctx, creds)
	if err != nil {
		return nil, erroDoCanal(err)
	}
	s.espelharInstancia(ctx, req.AccountID, canal)

	// Aponta a instância para a nossa entrada. Best-effort: o pareamento não
	// falha porque o registro do webhook falhou — a tela avisa depois.
	webhookURL := s.urlWebhookWhatsApp(req.AccountID)
	if webhookURL != "" {
		if err := s.whatsapp.RegistrarWebhook(ctx, creds, webhookURL, ""); err != nil {
			s.log.Warn("webhook do WhatsApp não registrado", "conta", req.AccountID.String(), "err", err)
		}
	}

	return gen.ConnectWhatsapp200JSONResponse(s.paraConexao(canal, webhookURL)), nil
}

// ScanWhatsapp revalida o pareamento: consulta o provedor e atualiza o espelho.
// Enquanto aguarda a leitura, devolve o QR renovado.
func (s *Servidor) ScanWhatsapp(ctx context.Context, req gen.ScanWhatsappRequestObject) (gen.ScanWhatsappResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	creds, err := s.credenciaisWhatsApp(ctx, req.AccountID)
	if err != nil {
		return nil, err
	}

	canal, err := s.whatsapp.Status(ctx, creds)
	if err != nil {
		return nil, erroDoCanal(err)
	}
	s.espelharInstancia(ctx, req.AccountID, canal)

	return gen.ScanWhatsapp200JSONResponse(s.paraConexao(canal, s.urlWebhookWhatsApp(req.AccountID))), nil
}

// DisconnectWhatsapp faz o logout do número. Voltar exige novo QR — o painel
// confirma antes de chamar (lacuna 15).
func (s *Servidor) DisconnectWhatsapp(ctx context.Context, req gen.DisconnectWhatsappRequestObject) (gen.DisconnectWhatsappResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	creds, err := s.credenciaisWhatsApp(ctx, req.AccountID)
	if err != nil {
		return nil, err
	}

	if err := s.whatsapp.Desconectar(ctx, creds); err != nil {
		return nil, erroDoCanal(err)
	}
	_ = postgres.InTenantTx(ctx, s.pool, req.AccountID, func(tx pgx.Tx) error {
		_, err := dbv1.New(tx).MarcarWhatsappDesconectadoV1(ctx, req.AccountID)
		return err
	})

	provedor := gen.Uazapi
	return gen.DisconnectWhatsapp200JSONResponse(gen.WhatsappConnection{
		Status: gen.Disconnected, Provider: &provedor,
	}), nil
}

// SendMessage envia uma mensagem pelo painel (ou registra um evento de sistema
// na thread). O reenvio com a mesma idempotency_key devolve a mensagem já
// gravada em vez de mandar de novo.
func (s *Servidor) SendMessage(ctx context.Context, req gen.SendMessageRequestObject) (gen.SendMessageResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	if req.Body == nil || strings.TrimSpace(req.Body.Body) == "" {
		return nil, transport.BadRequest("Escreva a mensagem antes de enviar.")
	}

	conv, err := s.q().BuscarConversaV1(ctx, dbv1.BuscarConversaV1Params{ID: req.ConversationID, AccountID: req.AccountID})
	if err != nil {
		return nil, transport.NotFound("Conversa não encontrada.")
	}

	tipo := gen.MessageTypeText
	if req.Body.Type != nil {
		tipo = *req.Body.Type
	}

	// Evento de sistema: aparece na thread, não vai ao WhatsApp.
	if tipo == gen.MessageTypeEvent {
		m, err := s.gravarMensagemDePainel(ctx, req.AccountID, conv.ID, "system", string(tipo), req.Body.Body, nil, false)
		if err != nil {
			return nil, err
		}
		return gen.SendMessage201JSONResponse(paraMensagemV1(m)), nil
	}

	if tipo == gen.MessageTypeAudio {
		return nil, transport.BadRequest("Para mandar áudio, use o microfone do painel — ele grava e envia como nota de voz.")
	}
	if tipo != gen.MessageTypeText || req.Body.MediaURL != nil {
		return nil, transport.BadRequest("Por aqui só vai texto. Áudio sai pelo microfone do painel; imagem e documento, pelo catálogo de produtos.")
	}
	if err := semDestino(conv); err != nil {
		return nil, erroSemDestino(err)
	}

	// Idempotência: com a chave, o external_id da mensagem é a própria chave —
	// um reenvio encontra a gravação anterior e nada sai duplicado. Sem chave,
	// o external_id fica com o id do provedor (melhor para rastrear entrega).
	var chaveIdem *string
	if req.Body.IdempotencyKey != nil && *req.Body.IdempotencyKey != "" {
		k := "idem:" + *req.Body.IdempotencyKey
		chaveIdem = &k
		if m, err := s.q().BuscarMensagemPorExternoV1(ctx, dbv1.BuscarMensagemPorExternoV1Params{
			AccountID: req.AccountID, ConversationID: conv.ID, ExternalID: &k,
		}); err == nil {
			return gen.SendMessage201JSONResponse(paraMensagemV1(m)), nil
		}
	}

	// O atendente também responde pelo canal por onde o lead falou — a tela é
	// a mesma conversa, e trocar de número aqui seria ainda mais confuso do que
	// na IA, porque o humano não sabe que trocou. Numa integração, responde o
	// fio escolhido na tela (a pergunta), ou o que espera há mais tempo.
	var saida saida
	idemDoEnvio := uuid.NewString()
	if ehIntegracao(conv) {
		var fio *protocolo.Thread
		if t := req.Body.Thread; t != nil {
			fio = &protocolo.Thread{Tipo: t.Type, ID: t.ID}
		}
		si, err := s.saidaDaIntegracao(ctx, req.AccountID, conv, enviaHumano, fio)
		if err != nil {
			return nil, erroSemDestino(err)
		}
		saida = si
		// A resposta da pergunta é definitiva: o reenvio da tela com a mesma
		// chave não pode sair duas vezes, e o serviço deduplica por ela.
		if chaveIdem != nil {
			idemDoEnvio = *chaveIdem
		}
	} else if saida, err = s.saidaDaConversa(ctx, req.AccountID, conv, enviaHumano); err != nil {
		return nil, erroSemDestino(err)
	}
	idProvedor, err := saida.EnviarTexto(ctx, req.Body.Body, idemDoEnvio)
	if err != nil {
		return nil, erroDoCanal(err)
	}

	externo := chaveIdem
	if externo == nil && idProvedor != "" {
		v := string(idProvedor)
		externo = &v
	}

	// Enviar uma mensagem pelo painel é um humano entrando na conversa: assume
	// por PADRÃO — a IA para até devolverem. Era o "caos": o operador respondia e
	// a IA respondia junto. Só não assume se o chamador pedir takeover=false de
	// propósito.
	takeover := req.Body.Takeover == nil || *req.Body.Takeover
	m, err := s.gravarMensagemDePainel(ctx, req.AccountID, conv.ID, "human", string(gen.MessageTypeText), req.Body.Body, externo, takeover)
	if err != nil {
		return nil, err
	}
	if fio := fioDaSaida(saida); fio != "" {
		s.carimbarFio(ctx, req.AccountID, m.ID, saida)
		m.ThreadExterno = fio
	}

	// Só o envio novo dispara o gatilho — a repetição idempotente lá em cima
	// devolveu a mensagem já gravada sem passar por aqui.
	s.dispararMensagemEnviada(ctx, req.AccountID, conv, req.Body.Body)

	return gen.SendMessage201JSONResponse(paraMensagemV1(m)), nil
}

// ---------------------------------------------------------------- auxiliares

// credenciaisWhatsApp decifra os dados do uazapi da conta e monta as
// credenciais da porta. Faltando algo, a mensagem orienta o caminho.
func (s *Servidor) credenciaisWhatsApp(ctx context.Context, contaID uuid.UUID) (conversation.Credenciais, error) {
	dados, err := s.credenciais.Uazapi(ctx, contaID)
	if errors.Is(err, credencial.ErrNaoConfigurada) {
		return conversation.Credenciais{}, transport.BadRequest("Configure o servidor de WhatsApp desta conta em Configurações antes de conectar.")
	}
	if err != nil {
		return conversation.Credenciais{}, transport.Interno(err)
	}
	if dados.InstanceToken == "" {
		return conversation.Credenciais{}, transport.BadRequest("Falta o token da instância do WhatsApp. Informe-o em Configurações › WhatsApp.")
	}
	return conversation.Credenciais{
		ContaID:       contaID.String(),
		URLServidor:   dados.URL,
		AdminToken:    dados.AdminToken,
		InstanceToken: dados.InstanceToken,
	}, nil
}

// espelharInstancia grava o estado do canal em whatsapp_instances. O espelho é
// só para exibição (alimenta a lista de contas e o dashboard); falha aqui não pode
// derrubar a operação que já aconteceu no provedor.
func (s *Servidor) espelharInstancia(ctx context.Context, contaID uuid.UUID, canal conversation.StatusCanal) {
	err := postgres.InTenantTx(ctx, s.pool, contaID, func(tx pgx.Tx) error {
		q := dbv1.New(tx)
		atual, err := q.BuscarInstanciaWhatsappV1(ctx, contaID)
		if errors.Is(err, pgx.ErrNoRows) {
			_, err = q.InserirInstanciaWhatsappV1(ctx, dbv1.InserirInstanciaWhatsappV1Params{
				AccountID: contaID, Name: "principal", Status: string(canal.Estado), Phone: canal.Telefone,
			})
			return err
		}
		if err != nil {
			return err
		}
		return q.AtualizarInstanciaWhatsappV1(ctx, dbv1.AtualizarInstanciaWhatsappV1Params{
			ID: atual.ID, AccountID: contaID, Status: string(canal.Estado), Phone: canal.Telefone,
		})
	})
	if err != nil {
		s.log.Warn("espelho do WhatsApp não atualizado", "conta", contaID.String(), "err", err)
	}
}

// gravarMensagemDePainel insere a mensagem e toca a conversa; com takeover,
// assume o atendimento no mesmo passo.
func (s *Servidor) gravarMensagemDePainel(
	ctx context.Context, contaID, conversaID uuid.UUID,
	remetente, tipo, corpo string, externo *string, takeover bool,
) (dbv1.Message, error) {
	var m dbv1.Message
	err := postgres.InTenantTx(ctx, s.pool, contaID, func(tx pgx.Tx) error {
		q := dbv1.New(tx)
		var err error
		m, err = q.InserirMensagemV1(ctx, dbv1.InserirMensagemV1Params{
			AccountID: contaID, ConversationID: conversaID,
			Direction: "out", Author: remetente, Type: tipo, Body: corpo, ExternalID: externo,
		})
		if err != nil {
			return err
		}
		if takeover {
			if _, err := q.AssumirConversaV1(ctx, dbv1.AssumirConversaV1Params{ID: conversaID, AccountID: contaID}); err != nil {
				return err
			}
		}
		return q.TocarConversaV1(ctx, dbv1.TocarConversaV1Params{ID: conversaID, AccountID: contaID})
	})
	if err != nil {
		return dbv1.Message{}, transport.Interno(err)
	}
	// Depois do commit: quem tem o painel aberto — inclusive noutra aba — vê a
	// mensagem entrar na thread sem F5.
	s.publicarEvento(ctx, contaID, eventoMensagemCriada, conversaID)
	return m, nil
}

// paraConexao monta a resposta do contrato a partir do estado do canal.
func (s *Servidor) paraConexao(canal conversation.StatusCanal, webhookURL string) gen.WhatsappConnection {
	provedor := gen.Uazapi
	conn := gen.WhatsappConnection{
		Status:   statusWhatsAppV1(string(canal.Estado)),
		Provider: &provedor,
	}
	if canal.Telefone != "" {
		p := canal.Telefone
		conn.Phone = &p
	}
	if canal.QR != "" {
		conn.QrCode = []byte(canal.QR)
		expira := time.Now().Add(validadeDoQR)
		conn.QrExpiresAt = &expira
	}
	if canal.Estado == conversation.Conectado {
		agora := time.Now()
		conn.ConnectedAt = &agora
	}
	if webhookURL != "" {
		conn.WebhookURL = &webhookURL
	}
	return conn
}

// SyncWhatsappWebhook re-registra no provedor a URL de entrada desta API — o
// passo de cutover do WhatsApp, SEM re-parear por QR. O uazapi tem UM webhook
// por instância: no instante deste registro, o destino anterior (o v1) deixa
// de receber — por isso a ação é explícita e por conta, nunca automática.
func (s *Servidor) SyncWhatsappWebhook(ctx context.Context, req gen.SyncWhatsappWebhookRequestObject) (gen.SyncWhatsappWebhookResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	url := s.urlWebhookWhatsApp(req.AccountID)
	if url == "" {
		return nil, transport.Conflict("public_url_ausente",
			"PUBLIC_API_URL não está configurada neste processo — registrar o webhook apontaria o provedor para lugar nenhum.")
	}
	creds, err := s.credenciaisWhatsApp(ctx, req.AccountID)
	if err != nil {
		return nil, err
	}
	if err := s.whatsapp.RegistrarWebhook(ctx, creds, url, ""); err != nil {
		return nil, erroDoCanal(err)
	}
	return gen.SyncWhatsappWebhook200JSONResponse{URL: url}, nil
}

func (s *Servidor) urlWebhookWhatsApp(contaID uuid.UUID) string {
	if s.publicURL == "" {
		return ""
	}
	return strings.TrimRight(s.publicURL, "/") + "/webhooks/whatsapp/" + contaID.String()
}

// paraMensagemV1 mapeia a linha do schema v1 para o contrato.
func paraMensagemV1(m dbv1.Message) gen.Message {
	out := gen.Message{
		ID:             m.ID,
		ConversationID: m.ConversationID,
		Author:         gen.MessageAuthor(m.Author),
		Type:           gen.MessageType(m.Type),
		CreatedAt:      quandoContrato(m.CreatedAt),
	}
	if m.Body != "" {
		b := m.Body
		out.Body = &b
	}
	if m.ExternalID != nil && *m.ExternalID != "" {
		out.ExternalID = m.ExternalID
	}
	if m.Transcription != "" {
		t := m.Transcription
		out.Transcription = &t
	}
	if m.MediaMime != "" {
		mime := m.MediaMime
		out.MediaMime = &mime
	}
	if m.MediaName != "" {
		nome := m.MediaName
		out.MediaName = &nome
	}
	if m.DurationSeconds > 0 {
		seg := int(m.DurationSeconds)
		out.MediaDurationSeconds = &seg
	}
	out.Thread, out.Context = fioEContextoDoContrato(m.ThreadExterno, m.Contexto)
	return out
}

// erroDoCanal traduz os erros nomeados da porta para respostas do contrato.
// A recusa de um serviço de integração já vem escrita para a tela.
func erroDoCanal(err error) error {
	var recusaDaPlataforma *protocolo.Erro
	switch {
	case errors.As(err, &recusaDaPlataforma), errors.Is(err, integracao.ErrIndisponivel):
		return erroDoServico("", err)
	case recusaDoCanal(err):
		// O canal não deixou (o texto passou do limite do fio, a pergunta
		// fechou): a mesma tradução de quando a recusa vem antes do envio.
		return erroSemDestino(err)
	case errors.Is(err, conversation.ErrCanalDesconectado):
		return transport.Conflict("canal_desconectado", "O WhatsApp desta conta está desconectado. Conecte em Configurações › WhatsApp e tente de novo.")
	case errors.Is(err, conversation.ErrLimiteDeEnvio):
		return &transport.ErroAPI{
			Status: http.StatusTooManyRequests,
			Code:   "limite_de_envio",
			Msg:    "O servidor de WhatsApp pediu para desacelerar. Aguarde um instante e tente de novo.",
		}
	default:
		return transport.Interno(err)
	}
}
