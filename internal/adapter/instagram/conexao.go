package instagram

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/agenciabs7/kommohub/internal/domain/conversation"
)

// escopos são as permissões que o KommoHub pede: a básica, as mensagens do
// Direct e os comentários (para a resposta privada).
var escopos = []string{
	"instagram_business_basic",
	"instagram_business_manage_messages",
	"instagram_business_manage_comments",
}

// URLDeAutorizacao monta a tela em que o cliente autoriza a conta dele.
func (c *Cliente) URLDeAutorizacao(app conversation.AppInstagram, retorno, estado string) string {
	q := url.Values{
		"client_id":     {app.ID},
		"redirect_uri":  {retorno},
		"response_type": {"code"},
		"scope":         {strings.Join(escopos, ",")},
		"state":         {estado},
	}
	return c.autorizacao + "?" + q.Encode()
}

// TrocarCodigo troca o código pelo token curto (1 hora) e, na sequência, pelo
// longo (60 dias). O curto nunca sai daqui: guardá-lo seria guardar um token
// que morre antes do próximo uso.
func (c *Cliente) TrocarCodigo(ctx context.Context, app conversation.AppInstagram, retorno, codigo string) (conversation.TokenInstagram, error) {
	// A resposta vem dentro de "data" na documentação atual; a forma plana é
	// a antiga e ainda aparece. Aceitar as duas custa uma struct.
	var curto struct {
		Data []struct {
			Token   string `json:"access_token"`
			Usuario idMeta `json:"user_id"`
		} `json:"data"`
		Token   string `json:"access_token"`
		Usuario idMeta `json:"user_id"`
	}
	if err := c.chamar(ctx, http.MethodPost, c.oauth, "", url.Values{
		"client_id": {app.ID}, "client_secret": {app.Segredo}, "grant_type": {"authorization_code"},
		"redirect_uri": {retorno}, "code": {codigo},
	}, &curto); err != nil {
		return conversation.TokenInstagram{}, err
	}
	token, usuario := curto.Token, curto.Usuario
	if len(curto.Data) > 0 {
		token, usuario = curto.Data[0].Token, curto.Data[0].Usuario
	}
	if token == "" {
		return conversation.TokenInstagram{}, errors.New("instagram: a Meta não devolveu o token na troca do código")
	}

	var longo respostaDeToken
	if err := c.chamar(ctx, http.MethodGet, c.graph+"/access_token?"+url.Values{
		"grant_type": {"ig_exchange_token"}, "client_secret": {app.Segredo}, "access_token": {token},
	}.Encode(), "", nil, &longo); err != nil {
		return conversation.TokenInstagram{}, err
	}
	t, err := longo.token(time.Now())
	if err != nil {
		return conversation.TokenInstagram{}, err
	}
	t.ContaIG = string(usuario)
	return t, nil
}

// RenovarToken estende o token longo por mais 60 dias.
func (c *Cliente) RenovarToken(ctx context.Context, token string) (conversation.TokenInstagram, error) {
	var r respostaDeToken
	if err := c.chamar(ctx, http.MethodGet, c.graph+"/refresh_access_token?"+url.Values{
		"grant_type": {"ig_refresh_token"}, "access_token": {token},
	}.Encode(), "", nil, &r); err != nil {
		return conversation.TokenInstagram{}, err
	}
	return r.token(time.Now())
}

type respostaDeToken struct {
	Token     string `json:"access_token"`
	ExpiraEmS int64  `json:"expires_in"`
}

func (r respostaDeToken) token(agora time.Time) (conversation.TokenInstagram, error) {
	if r.Token == "" {
		return conversation.TokenInstagram{}, errors.New("instagram: a Meta não devolveu o token")
	}
	t := conversation.TokenInstagram{Token: r.Token}
	if r.ExpiraEmS > 0 {
		t.ExpiraEm = agora.Add(time.Duration(r.ExpiraEmS) * time.Second)
	}
	return t, nil
}

// ContaDoToken lê a conta do Instagram do token. O user_id (e não o id, que é
// do app) é o que chega nos webhooks como entry.id e vai no caminho do envio.
func (c *Cliente) ContaDoToken(ctx context.Context, token string) (conversation.ContaInstagram, error) {
	var r struct {
		UsuarioID idMeta `json:"user_id"`
		Usuario   string `json:"username"`
		Nome      string `json:"name"`
	}
	if err := c.chamar(ctx, http.MethodGet, c.urlGraph("/me", url.Values{"fields": {"user_id,username,name"}}), token, nil, &r); err != nil {
		return conversation.ContaInstagram{}, err
	}
	id := string(r.UsuarioID)
	if id == "" {
		return conversation.ContaInstagram{}, errors.New("instagram: a Meta não disse de qual conta é o token")
	}
	return conversation.ContaInstagram{ID: id, Usuario: r.Usuario, Nome: r.Nome}, nil
}

// camposDosWebhooks, do mais completo ao mínimo. A documentação da Meta grafa
// o campo de referência de dois jeitos; a inscrição recusa campo desconhecido,
// então quem recusar cai para o próximo conjunto em vez de deixar a conta sem
// webhook nenhum. A referência de anúncio também chega dentro de "messages".
var camposDosWebhooks = [][]string{
	{"messages", "messaging_postbacks", "messaging_referral", "comments"},
	{"messages", "messaging_postbacks", "messaging_referrals", "comments"},
	{"messages", "messaging_postbacks", "comments"},
	{"messages"},
}

// InscreverWebhooks liga os eventos da conta no app do cliente.
func (c *Cliente) InscreverWebhooks(ctx context.Context, token string) error {
	var ultimo error
	for _, campos := range camposDosWebhooks {
		var r struct {
			Sucesso bool `json:"success"`
		}
		err := c.chamar(ctx, http.MethodPost, c.urlGraph("/me/subscribed_apps", url.Values{
			"subscribed_fields": {strings.Join(campos, ",")},
		}), token, nil, &r)
		if err == nil {
			return nil
		}
		if errors.Is(err, conversation.ErrCanalDesconectado) {
			return err // token ruim não melhora com menos campos
		}
		ultimo = err
	}
	return fmt.Errorf("instagram: a Meta recusou a inscrição dos webhooks: %w", ultimo)
}

// Perfil lê quem escreveu.
func (c *Cliente) Perfil(ctx context.Context, token, igsid string) (conversation.PerfilInstagram, error) {
	var r struct {
		Nome    string `json:"name"`
		Usuario string `json:"username"`
		Foto    string `json:"profile_pic"`
	}
	if err := c.chamar(ctx, http.MethodGet, c.urlGraph("/"+url.PathEscape(igsid), url.Values{
		"fields": {"name,username,profile_pic"},
	}), token, nil, &r); err != nil {
		return conversation.PerfilInstagram{}, err
	}
	return conversation.PerfilInstagram{Nome: r.Nome, Usuario: r.Usuario, Foto: r.Foto}, nil
}

// LinkDaPublicacao lê o permalink de um post ou reels da conta.
func (c *Cliente) LinkDaPublicacao(ctx context.Context, token, midiaID string) (string, error) {
	var r struct {
		Link string `json:"permalink"`
	}
	if err := c.chamar(ctx, http.MethodGet, c.urlGraph("/"+url.PathEscape(midiaID), url.Values{"fields": {"permalink"}}), token, nil, &r); err != nil {
		return "", err
	}
	return r.Link, nil
}

// idMeta é um id da Meta, que chega às vezes como número, às vezes como texto.
// O id de conta do Instagram tem 17 dígitos: lido como float64 (o padrão do
// encoding/json para número), perde os últimos — e o webhook nunca mais casa
// com a conta. Daí guardar o texto cru.
type idMeta string

func (i *idMeta) UnmarshalJSON(b []byte) error {
	s := strings.TrimSpace(string(b))
	if s == "null" {
		*i = ""
		return nil
	}
	*i = idMeta(strings.Trim(s, `"`))
	return nil
}
