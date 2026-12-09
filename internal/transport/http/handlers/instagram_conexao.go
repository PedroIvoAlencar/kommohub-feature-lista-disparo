package handlers

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/agenciabs7/kommohub/api/gen"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
	"github.com/agenciabs7/kommohub/internal/domain/conversation"
	"github.com/agenciabs7/kommohub/internal/domain/credencial"
	"github.com/agenciabs7/kommohub/internal/platform/crypto"
	transport "github.com/agenciabs7/kommohub/internal/transport/http"
)

// A conexão do Instagram Direct.
//
// Cada conta do painel usa o app da Meta DELA: cola o id e o segredo aqui, e
// no painel da Meta cola o que esta tela devolve (a URL de retorno do OAuth, a
// URL do webhook e o token de verificação). Depois é o botão "Conectar
// Instagram": a Meta pede a autorização ao cliente e volta para o callback, que
// troca o código pelo token de 60 dias, liga os webhooks e grava a conta.

// validadeDoEstado é quanto tempo o cliente tem para autorizar na Meta.
const validadeDoEstado = 15 * time.Minute

// renovarTokenDepoisDe: o token vale 60 dias; renovar na metade deixa sobra
// para o tick falhar algumas vezes sem a conta cair.
const renovarTokenDepoisDe = 30 * 24 * time.Hour

func (s *Servidor) urlRetornoInstagram() string {
	return strings.TrimRight(s.publicURL, "/") + "/oauth/instagram/callback"
}

func (s *Servidor) urlWebhookInstagram(contaID uuid.UUID) string {
	return strings.TrimRight(s.publicURL, "/") + "/webhooks/instagram/" + contaID.String()
}

// urlDoPainel é o painel a partir da URL pública da API: o ALB serve os dois
// no mesmo domínio, a API sob /api.
func (s *Servidor) urlDoPainel() string {
	return strings.TrimSuffix(strings.TrimRight(s.publicURL, "/"), "/api")
}

// ---------------------------------------------------------------- app

// GetInstagramApp devolve o app da conta e o que colar no painel da Meta.
func (s *Servidor) GetInstagramApp(ctx context.Context, req gen.GetInstagramAppRequestObject) (gen.GetInstagramAppResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	app, err := s.appInstagram(ctx, req.AccountID)
	if err != nil {
		return nil, err
	}
	return gen.GetInstagramApp200JSONResponse(app), nil
}

// SetInstagramApp grava o id e os segredos do app.
func (s *Servidor) SetInstagramApp(ctx context.Context, req gen.SetInstagramAppRequestObject) (gen.SetInstagramAppResponseObject, error) {
	if _, err := s.autorizarEscritaNaConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	if req.Body == nil || strings.TrimSpace(req.Body.AppID) == "" {
		return nil, transport.BadRequest("Informe o ID do app do Instagram, que fica em Instagram › Configuração da API com login do Instagram, no painel da Meta.")
	}
	atual, err := s.credenciais.Instagram(ctx, req.AccountID)
	if err != nil && !errors.Is(err, credencial.ErrNaoConfigurada) {
		return nil, transport.Interno(err)
	}
	segredo := strings.TrimSpace(deref(req.Body.AppSecret))
	if segredo == "" && atual.AppSecret == "" {
		return nil, transport.BadRequest("Informe a chave secreta do app do Instagram, que fica ao lado do ID do app no painel da Meta.")
	}
	gravar := map[credencial.Tipo]string{credencial.TipoInstagramAppID: strings.TrimSpace(req.Body.AppID)}
	if segredo != "" {
		gravar[credencial.TipoInstagramAppSecret] = segredo
	}
	if meta := strings.TrimSpace(deref(req.Body.MetaAppSecret)); meta != "" {
		gravar[credencial.TipoMetaAppSecret] = meta
	}
	for tipo, valor := range gravar {
		if err := s.credenciais.Definir(ctx, req.AccountID, tipo, valor); err != nil {
			return nil, transport.Interno(err)
		}
	}
	app, err := s.appInstagram(ctx, req.AccountID)
	if err != nil {
		return nil, err
	}
	return gen.SetInstagramApp200JSONResponse(app), nil
}

// appInstagram monta a resposta, gerando o token de verificação na primeira
// vez: é nosso, não do cliente, e precisa existir antes de ele configurar o
// webhook na Meta.
func (s *Servidor) appInstagram(ctx context.Context, contaID uuid.UUID) (gen.InstagramApp, error) {
	dados, err := s.credenciais.Instagram(ctx, contaID)
	if err != nil && !errors.Is(err, credencial.ErrNaoConfigurada) {
		return gen.InstagramApp{}, transport.Interno(err)
	}
	verificacao := dados.VerifyToken
	if verificacao == "" {
		verificacao, err = s.gerarTokenDeVerificacao(ctx, contaID)
		if err != nil {
			return gen.InstagramApp{}, transport.Interno(err)
		}
	}
	out := gen.InstagramApp{
		Configured:  dados.AppID != "" && dados.AppSecret != "",
		RedirectURI: s.urlRetornoInstagram(),
		WebhookURL:  s.urlWebhookInstagram(contaID),
		VerifyToken: verificacao,
	}
	if dados.AppID != "" {
		out.AppID = &dados.AppID
	}
	if dados.AppSecret != "" {
		h := crypto.Hint(dados.AppSecret)
		out.AppSecretHint = &h
	}
	if dados.MetaAppSecret != "" {
		h := crypto.Hint(dados.MetaAppSecret)
		out.MetaAppSecretHint = &h
	}
	return out, nil
}

func (s *Servidor) gerarTokenDeVerificacao(ctx context.Context, contaID uuid.UUID) (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	token := hex.EncodeToString(b)
	if err := s.credenciais.Definir(ctx, contaID, credencial.TipoInstagramVerifyToken, token); err != nil {
		return "", err
	}
	return token, nil
}

// ---------------------------------------------------------------- OAuth

// ConnectInstagram devolve a tela da Meta em que o cliente autoriza a conta.
func (s *Servidor) ConnectInstagram(ctx context.Context, req gen.ConnectInstagramRequestObject) (gen.ConnectInstagramResponseObject, error) {
	if _, err := s.autorizarEscritaNaConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	if s.instagram == nil {
		return nil, transport.Conflict("instagram_indisponivel", "Esta instalação não está com o Instagram ligado.")
	}
	dados, err := s.credenciais.Instagram(ctx, req.AccountID)
	if err != nil && !errors.Is(err, credencial.ErrNaoConfigurada) {
		return nil, transport.Interno(err)
	}
	if dados.AppID == "" || dados.AppSecret == "" {
		return nil, transport.Conflict("instagram_sem_app", "Cole o ID e a chave secreta do app do Instagram antes de conectar.")
	}
	estado := assinarEstado(req.AccountID, dados.AppSecret, time.Now().Add(validadeDoEstado))
	return gen.ConnectInstagram200JSONResponse{
		AuthorizeURL: s.instagram.URLDeAutorizacao(conversation.AppInstagram{ID: dados.AppID, Segredo: dados.AppSecret}, s.urlRetornoInstagram(), estado),
	}, nil
}

// O state do OAuth leva a conta e o prazo, assinados com o segredo do app da
// PRÓPRIA conta. O callback é público — quem chega nele é o navegador vindo da
// Meta, sem o token do painel —, e é a assinatura que impede alguém de
// conectar a conta do Instagram dele na conta de outro cliente.
func assinarEstado(contaID uuid.UUID, segredo string, ate time.Time) string {
	carga := contaID.String() + "|" + strconv.FormatInt(ate.Unix(), 10)
	return base64.RawURLEncoding.EncodeToString([]byte(carga)) + "." + hex.EncodeToString(assinatura(segredo, carga))
}

func assinatura(segredo, carga string) []byte {
	m := hmac.New(sha256.New, []byte(segredo))
	m.Write([]byte(carga))
	return m.Sum(nil)
}

var errEstadoInvalido = errors.New("state do OAuth inválido ou vencido")

// contaDoEstado lê a conta do state sem confiar nela; a assinatura é conferida
// depois, com o segredo dessa conta.
func contaDoEstado(estado string) (uuid.UUID, string, time.Time, []byte, error) {
	carga64, assin, ok := strings.Cut(estado, ".")
	if !ok {
		return uuid.Nil, "", time.Time{}, nil, errEstadoInvalido
	}
	carga, err := base64.RawURLEncoding.DecodeString(carga64)
	if err != nil {
		return uuid.Nil, "", time.Time{}, nil, errEstadoInvalido
	}
	contaTxt, prazoTxt, ok := strings.Cut(string(carga), "|")
	conta, err1 := uuid.Parse(contaTxt)
	prazo, err2 := strconv.ParseInt(prazoTxt, 10, 64)
	mac, err3 := hex.DecodeString(assin)
	if !ok || err1 != nil || err2 != nil || err3 != nil {
		return uuid.Nil, "", time.Time{}, nil, errEstadoInvalido
	}
	return conta, string(carga), time.Unix(prazo, 0), mac, nil
}

// InstagramOAuthCallback é o retorno da Meta.
func (s *Servidor) InstagramOAuthCallback(ctx context.Context, req gen.InstagramOAuthCallbackRequestObject) (gen.InstagramOAuthCallbackResponseObject, error) {
	// O callback sempre devolve o navegador ao painel: erro aqui é um texto na
	// tela de configuração, não uma página de API que o cliente não entende.
	voltar := func(chave, valor string) gen.InstagramOAuthCallbackResponseObject {
		q := url.Values{"secao": {"instagram"}, chave: {valor}}
		destino := s.urlDoPainel() + "/configuracoes?" + q.Encode()
		return gen.InstagramOAuthCallback302Response{
			Headers: gen.InstagramOAuthCallback302ResponseHeaders{Location: &destino},
		}
	}
	falhou := func(motivo string, err error) (gen.InstagramOAuthCallbackResponseObject, error) {
		s.log.WarnContext(ctx, "conexão do Instagram não concluída", "motivo", motivo, "err", err)
		return voltar("instagram_erro", motivo), nil
	}

	conta, carga, prazo, mac, err := contaDoEstado(deref(req.Params.State))
	if err != nil {
		return falhou("estado_invalido", err)
	}
	dados, err := s.credenciais.Instagram(ctx, conta)
	if err != nil || dados.AppSecret == "" || !hmac.Equal(mac, assinatura(dados.AppSecret, carga)) || time.Now().After(prazo) {
		return falhou("estado_invalido", errEstadoInvalido)
	}
	if deref(req.Params.Error) != "" {
		return falhou("autorizacao_negada", errors.New(deref(req.Params.ErrorDescription)))
	}
	if deref(req.Params.Code) == "" || s.instagram == nil {
		return falhou("troca_falhou", errors.New("sem código ou sem Instagram neste processo"))
	}

	app := conversation.AppInstagram{ID: dados.AppID, Segredo: dados.AppSecret}
	tok, err := s.instagram.TrocarCodigo(ctx, app, s.urlRetornoInstagram(), deref(req.Params.Code))
	if err != nil {
		return falhou("troca_falhou", err)
	}
	ig, err := s.instagram.ContaDoToken(ctx, tok.Token)
	if err != nil {
		return falhou("troca_falhou", err)
	}
	ref, err := s.credenciais.SelarRef(tok.Token)
	if err != nil {
		return falhou("troca_falhou", err)
	}
	agora := time.Now()
	if _, err := s.q().GuardarInstagramContaV1(ctx, dbv1.GuardarInstagramContaV1Params{
		AccountID: conta, IgUserID: ig.ID, Usuario: ig.Usuario, Nome: ig.Nome, TokenRef: ref,
		TokenExpiraEm: pgTimestamptzOuNulo(tok.ExpiraEm), Agora: pgTimestamptz(agora),
	}); err != nil {
		return falhou("troca_falhou", err)
	}
	// A conta fica conectada mesmo se a inscrição falhar: o token está bom, e
	// a tela diz o que conferir no painel da Meta.
	if err := s.instagram.InscreverWebhooks(ctx, tok.Token); err != nil {
		return falhou("webhooks", err)
	}
	return voltar("instagram", "conectado"), nil
}

func pgTimestamptzOuNulo(t time.Time) pgtype.Timestamptz {
	if t.IsZero() {
		return pgtype.Timestamptz{}
	}
	return pgTimestamptz(t)
}

// ---------------------------------------------------------------- contas

var situacaoDaContaIG = map[string]gen.InstagramAccountStatus{
	"conectada": gen.InstagramAccountStatusActive, "expirada": gen.InstagramAccountStatusExpired, "desconectada": gen.InstagramAccountStatusRevoked,
}

func paraContaInstagram(c dbv1.InstagramConta) gen.InstagramAccount {
	out := gen.InstagramAccount{
		ID: c.ID, IgUserID: c.IgUserID, Username: c.Usuario, Status: situacaoDaContaIG[c.Status],
		AiEnabled: c.IaAtiva, SourceLabel: c.Fonte, BotDisclosure: c.AvisoAutomatico, ConnectedAt: c.ConectadaEm.Time,
	}
	if c.Nome != "" {
		out.Name = &c.Nome
	}
	if c.TokenExpiraEm.Valid {
		t := c.TokenExpiraEm.Time
		out.TokenExpiresAt = &t
	}
	return out
}

// ListInstagramAccounts lista as contas do Instagram da conta.
func (s *Servidor) ListInstagramAccounts(ctx context.Context, req gen.ListInstagramAccountsRequestObject) (gen.ListInstagramAccountsResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	linhas, err := s.q().ListarInstagramContasV1(ctx, req.AccountID)
	if err != nil {
		return nil, transport.Interno(err)
	}
	out := make([]gen.InstagramAccount, 0, len(linhas))
	for _, l := range linhas {
		out = append(out, paraContaInstagram(l))
	}
	return gen.ListInstagramAccounts200JSONResponse(out), nil
}

// UpdateInstagramAccount ajusta a IA, a origem e o aviso automático.
func (s *Servidor) UpdateInstagramAccount(ctx context.Context, req gen.UpdateInstagramAccountRequestObject) (gen.UpdateInstagramAccountResponseObject, error) {
	if _, err := s.autorizarEscritaNaConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	if req.Body == nil {
		return nil, transport.BadRequest("Informe o que mudar.")
	}
	p := dbv1.AjustarInstagramContaV1Params{ID: req.InstagramAccountID, AccountID: req.AccountID, IaAtiva: req.Body.AiEnabled}
	if req.Body.SourceLabel != nil {
		fonte := strings.TrimSpace(*req.Body.SourceLabel)
		p.Fonte = &fonte
	}
	if req.Body.BotDisclosure != nil {
		aviso := strings.TrimSpace(*req.Body.BotDisclosure)
		if aviso == "" {
			return nil, transport.BadRequest("O aviso de atendimento automático não pode ficar vazio: a política da Meta exige que a IA se identifique.")
		}
		p.AvisoAutomatico = &aviso
	}
	c, err := s.q().AjustarInstagramContaV1(ctx, p)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, transport.NotFound("Conta do Instagram não encontrada.")
	}
	if err != nil {
		return nil, transport.Interno(err)
	}
	return gen.UpdateInstagramAccount200JSONResponse(paraContaInstagram(c)), nil
}

// DisconnectInstagramAccount apaga o token e para de responder pela conta.
func (s *Servidor) DisconnectInstagramAccount(ctx context.Context, req gen.DisconnectInstagramAccountRequestObject) (gen.DisconnectInstagramAccountResponseObject, error) {
	if _, err := s.autorizarEscritaNaConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	n, err := s.q().DesconectarInstagramContaV1(ctx, dbv1.DesconectarInstagramContaV1Params{ID: req.InstagramAccountID, AccountID: req.AccountID})
	if err != nil {
		return nil, transport.Interno(err)
	}
	if n == 0 {
		return nil, transport.NotFound("Conta do Instagram não encontrada.")
	}
	return gen.DisconnectInstagramAccount204Response{}, nil
}

// ---------------------------------------------------------------- tick

// RenovarTokensDoInstagram estende por mais 60 dias o token de cada conta que
// renovou há mais de 30. Token que a Meta recusa (revogado, senha trocada) —
// ou que já passou do prazo — deixa a conta expirada, e a equipe é avisada uma
// vez. Falha de rede fica para a próxima volta: sobra prazo. Cross-tenant: é o
// tick.
func (s *Servidor) RenovarTokensDoInstagram(ctx context.Context, agora time.Time) (renovados, expirados int, err error) {
	if s.instagram == nil || s.credenciais == nil {
		return 0, 0, nil
	}
	q := s.q()
	contas, err := q.InstagramContasParaRenovarV1(ctx, pgTimestamptz(agora.Add(-renovarTokenDepoisDe)))
	if err != nil {
		return 0, 0, err
	}
	for _, c := range contas {
		token, errAbrir := s.credenciais.AbrirRef(c.TokenRef)
		var novo conversation.TokenInstagram
		errRenovar := errAbrir
		if errAbrir == nil {
			novo, errRenovar = s.instagram.RenovarToken(ctx, token)
		}
		if errRenovar == nil {
			ref, err := s.credenciais.SelarRef(novo.Token)
			if err == nil {
				err = q.RenovarTokenInstagramV1(ctx, dbv1.RenovarTokenInstagramV1Params{
					ID: c.ID, TokenRef: ref, TokenExpiraEm: pgTimestamptzOuNulo(novo.ExpiraEm), Agora: pgTimestamptz(agora),
				})
			}
			if err == nil {
				renovados++
				continue
			}
			errRenovar = err
		}
		venceu := c.TokenExpiraEm.Valid && !agora.Before(c.TokenExpiraEm.Time)
		if !errors.Is(errRenovar, conversation.ErrCanalDesconectado) && !venceu {
			s.log.WarnContext(ctx, "não renovei o token do Instagram; tento de novo na próxima volta",
				"conta", c.AccountID, "instagram", c.Usuario, "err", errRenovar)
			continue
		}
		if n, err := q.ExpirarInstagramContaV1(ctx, c.ID); err != nil || n == 0 {
			continue
		}
		expirados++
		s.log.WarnContext(ctx, "conta do Instagram expirada", "conta", c.AccountID, "instagram", c.Usuario, "err", errRenovar)
		if _, err := q.CriarNotificacaoV1(ctx, dbv1.CriarNotificacaoV1Params{
			AccountID: pgUUID(c.AccountID), Event: "instagram", Category: "instagram", Level: "warning",
			Title: fmt.Sprintf("O Instagram @%s desconectou", c.Usuario),
			Body:  "A Meta não aceitou mais o acesso a esta conta, e as mensagens do Direct pararam de chegar. Conecte de novo em Configurações › Instagram.",
		}); err != nil {
			s.log.WarnContext(ctx, "não consegui avisar a equipe do Instagram expirado", "err", err)
		}
	}
	return renovados, expirados, nil
}
