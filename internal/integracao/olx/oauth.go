package olx

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/agenciabs7/kommohub/internal/integracao/olx/banco"
	"github.com/agenciabs7/kommohub/internal/integracao/olx/olxapi"
	"github.com/agenciabs7/kommohub/internal/integracao/protocolo"
	"github.com/agenciabs7/kommohub/internal/platform/crypto"
)

// ---------------------------------------------------------------- o app

func (s *Servico) respostaDoApp(ctx context.Context, conta uuid.UUID) (protocolo.App, error) {
	// A OLX não tem URL de notificações por app: os webhooks são cadastrados
	// por vendedor, ao conectar. Só a URL de retorno vai no pedido do app.
	out := protocolo.App{URLDeRetorno: s.cfg.URLDeRetorno()}
	app, err := s.q().BuscarApp(ctx, conta)
	if errors.Is(err, pgx.ErrNoRows) {
		return out, nil
	}
	if err != nil {
		return out, err
	}
	segredo, err := s.abrir(app.Segredo, aadDoApp(conta))
	if err != nil {
		return out, fmt.Errorf("abrindo o segredo do app: %w", err)
	}
	out.Configurado = app.ClientID != "" && segredo != ""
	out.ClientID = app.ClientID
	out.SegredoDica = crypto.Hint(segredo)
	return out, nil
}

func (s *Servico) lerApp(w http.ResponseWriter, r *http.Request) {
	conta, ok := contaDaRota(w, r)
	if !ok {
		return
	}
	app, err := s.respostaDoApp(r.Context(), conta)
	if err != nil {
		s.erroInterno(w, r, "lendo o app", err)
		return
	}
	protocolo.EscreverJSON(w, http.StatusOK, app)
}

func (s *Servico) gravarApp(w http.ResponseWriter, r *http.Request) {
	conta, ok := contaDaRota(w, r)
	if !ok {
		return
	}
	var e protocolo.AppEntrada
	if err := protocolo.LerJSON(r, &e); err != nil {
		protocolo.EscreverErro(w, http.StatusBadRequest, protocolo.ErroInvalido, "Não consegui ler as credenciais do app.")
		return
	}
	e.ClientID, e.Segredo = strings.TrimSpace(e.ClientID), strings.TrimSpace(e.Segredo)
	if e.ClientID == "" || strings.ContainsAny(e.ClientID, " \t\n") {
		protocolo.EscreverErro(w, http.StatusBadRequest, protocolo.ErroInvalido,
			"Informe o client_id que a OLX mandou por e-mail no cadastro do app.")
		return
	}
	segredo := e.Segredo
	if segredo == "" {
		// Sem segredo novo, mantém o guardado — mas na primeira vez ele é
		// obrigatório.
		atual, err := s.q().BuscarApp(r.Context(), conta)
		if errors.Is(err, pgx.ErrNoRows) {
			protocolo.EscreverErro(w, http.StatusBadRequest, protocolo.ErroInvalido,
				"Informe o client_secret que a OLX mandou por e-mail no cadastro do app.")
			return
		}
		if err != nil {
			s.erroInterno(w, r, "lendo o app", err)
			return
		}
		if segredo, err = s.abrir(atual.Segredo, aadDoApp(conta)); err != nil {
			s.erroInterno(w, r, "abrindo o segredo do app", err)
			return
		}
	}
	selado, err := s.selar(segredo, aadDoApp(conta))
	if err != nil {
		s.erroInterno(w, r, "selando o segredo", err)
		return
	}
	if _, err := s.q().GuardarApp(r.Context(), banco.GuardarAppParams{AccountID: conta, ClientID: e.ClientID, Segredo: selado}); err != nil {
		s.erroInterno(w, r, "gravando o app", err)
		return
	}
	s.lerApp(w, r)
}

// appDaConta abre o app guardado para falar com a OLX.
func (s *Servico) appDaConta(ctx context.Context, conta uuid.UUID) (olxapi.App, error) {
	app, err := s.q().BuscarApp(ctx, conta)
	if err != nil {
		return olxapi.App{}, err
	}
	segredo, err := s.abrir(app.Segredo, aadDoApp(conta))
	if err != nil {
		return olxapi.App{}, fmt.Errorf("abrindo o segredo do app: %w", err)
	}
	return olxapi.App{ClientID: app.ClientID, Segredo: segredo}, nil
}

// ---------------------------------------------------------------- autorização

// validadeDaAutorizacao é quanto o vendedor tem para concluir a tela da OLX
// (o código que ela devolve vale 10 minutos).
const validadeDaAutorizacao = 15 * time.Minute

func aleatorio(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// externoDoEmail é o id do vendedor para o núcleo. A OLX não dá id de
// usuário, só o e-mail; o hash identifica sem espalhar o e-mail por rotas e
// logs.
func externoDoEmail(email string) string {
	h := sha256.Sum256([]byte(strings.ToLower(strings.TrimSpace(email))))
	return "olx-" + hex.EncodeToString(h[:8])
}

// iniciarAutorizacao devolve a tela da OLX. O state é um nonce aleatório e
// de uso único guardado aqui junto da conta: o retorno é público, e é o
// nonce que diz de qual conta é a volta.
func (s *Servico) iniciarAutorizacao(w http.ResponseWriter, r *http.Request) {
	conta, ok := contaDaRota(w, r)
	if !ok {
		return
	}
	app, err := s.appDaConta(r.Context(), conta)
	if errors.Is(err, pgx.ErrNoRows) {
		protocolo.EscreverErro(w, http.StatusConflict, protocolo.ErroNaoConfigurado,
			"Cadastre o client_id e o client_secret do app da OLX antes de conectar.")
		return
	}
	if err != nil {
		s.erroInterno(w, r, "lendo o app", err)
		return
	}
	nonce := aleatorio(32)
	if err := s.q().CriarAutorizacaoPendente(r.Context(), banco.CriarAutorizacaoPendenteParams{
		Nonce: nonce, AccountID: conta,
		ExpiraEm: pgtype.Timestamptz{Time: s.agora().Add(validadeDaAutorizacao), Valid: true},
	}); err != nil {
		s.erroInterno(w, r, "guardando a autorização", err)
		return
	}
	protocolo.EscreverJSON(w, http.StatusOK, protocolo.URLDeConexao{
		URL: s.olx.URLDeAutorizacao(app, s.cfg.URLDeRetorno(), nonce),
	})
}

// voltarAoPainel leva o navegador de volta à página da integração com o
// resultado. Os motivos são códigos fixos — a tela traduz.
func (s *Servico) voltarAoPainel(w http.ResponseWriter, r *http.Request, erro string) {
	q := url.Values{}
	q.Set("integracao", Slug)
	if erro == "" {
		q.Set("conectado", "1")
	} else {
		q.Set("erro", erro)
	}
	http.Redirect(w, r, s.cfg.URLPainel+"/integracoes?"+q.Encode(), http.StatusFound)
}

// retornoDaAutorizacao é a volta da OLX: troca o código pelo token, lê o
// vendedor, guarda a conexão, cadastra os webhooks e avisa o núcleo.
func (s *Servico) retornoDaAutorizacao(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if r.URL.Query().Get("error") != "" {
		s.voltarAoPainel(w, r, "autorizacao_negada")
		return
	}
	codigo, estado := r.URL.Query().Get("code"), r.URL.Query().Get("state")
	if codigo == "" || estado == "" {
		s.voltarAoPainel(w, r, "retorno_incompleto")
		return
	}
	pendente, err := s.q().TomarAutorizacaoPendente(ctx, estado)
	if err != nil || !pendente.ExpiraEm.Valid || s.agora().After(pendente.ExpiraEm.Time) {
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			s.log.ErrorContext(ctx, "lendo a autorização pendente", "err", err)
		}
		s.voltarAoPainel(w, r, "estado_invalido")
		return
	}
	conta := pendente.AccountID
	app, err := s.appDaConta(ctx, conta)
	if err != nil {
		s.log.WarnContext(ctx, "retorno da autorização sem o app da conta", "conta", conta, "err", err)
		s.voltarAoPainel(w, r, "app_ausente")
		return
	}
	token, err := s.olx.TrocarCodigo(ctx, app, codigo, s.cfg.URLDeRetorno())
	if err != nil {
		s.log.WarnContext(ctx, "a OLX não trocou o código", "conta", conta, "err", err)
		s.voltarAoPainel(w, r, "troca_recusada")
		return
	}
	eu, err := s.olx.Usuario(ctx, token)
	if err != nil || strings.TrimSpace(eu.Email) == "" {
		s.log.WarnContext(ctx, "não consegui ler o vendedor autorizado", "conta", conta, "err", err)
		s.voltarAoPainel(w, r, "vendedor_ilegivel")
		return
	}
	externo := externoDoEmail(eu.Email)
	emUso, err := s.q().VendedorEmOutraConta(ctx, banco.VendedorEmOutraContaParams{Externo: externo, AccountID: conta})
	if err != nil {
		s.log.ErrorContext(ctx, "conferindo o vendedor em outras contas", "conta", conta, "err", err)
		s.voltarAoPainel(w, r, "falha_interna")
		return
	}
	if emUso {
		s.log.WarnContext(ctx, "vendedor da OLX já conectado em outra conta; conexão recusada", "conta", conta, "vendedor", externo)
		s.voltarAoPainel(w, r, "vendedor_em_outra_conta")
		return
	}
	c, err := s.guardarConexao(ctx, conta, externo, eu, token)
	if err != nil {
		s.log.ErrorContext(ctx, "não consegui guardar a conexão", "conta", conta, "err", err)
		s.voltarAoPainel(w, r, "falha_interna")
		return
	}
	// Os webhooks são o que faz o chat e os leads chegarem; o que a OLX
	// recusar fica no motivo da conexão, para o painel mostrar e para o
	// "buscar o que ficou para trás" tentar de novo.
	c, err = s.ativarWebhooks(ctx, c, token)
	if err != nil {
		s.log.ErrorContext(ctx, "não consegui cadastrar os webhooks da conexão", "conta", conta, "err", err)
		s.voltarAoPainel(w, r, "falha_interna")
		return
	}
	if c.Status != protocolo.ConexaoConectada {
		// A OLX recusou o token que acabou de dar: ativarWebhooks já marcou a
		// conexão e avisou o núcleo.
		s.voltarAoPainel(w, r, "acesso_recusado")
		return
	}
	ev, err := s.avisarConexao(ctx, c)
	if err != nil {
		s.log.ErrorContext(ctx, "não consegui avisar o núcleo da conexão", "conta", conta, "err", err)
		s.voltarAoPainel(w, r, "falha_interna")
		return
	}
	// O painel lê as contas assim que o navegador volta: entregar agora, e
	// não no próximo giro do laço, é o que faz a conta já aparecer lá.
	ctxEntrega, cancelar := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancelar()
	s.entregarJa(ctxEntrega, ev)
	s.log.InfoContext(ctx, "conta da OLX conectada", "conta", conta, "vendedor", externo,
		"chat", c.ChatAtivo, "leads", c.LeadConfig != "", "anuncios", c.AnuncioConfig != "")
	s.voltarAoPainel(w, r, "")
}

// guardarConexao grava a conexão e sela o token com o id dela. O segredo das
// URLs e o token dos webhooks só nascem na primeira conexão do vendedor.
func (s *Servico) guardarConexao(ctx context.Context, conta uuid.UUID, externo string, eu olxapi.Usuario, token string) (banco.Conexao, error) {
	segredo, chave := aleatorio(32), aleatorio(24)
	seladoURL, err := s.selar(segredo, aadDaURL(conta, externo))
	if err != nil {
		return banco.Conexao{}, err
	}
	seladoToken, err := s.selar(chave, aadDoToken(conta, externo))
	if err != nil {
		return banco.Conexao{}, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return banco.Conexao{}, err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	q := banco.New(tx)
	c, err := q.GuardarConexao(ctx, banco.GuardarConexaoParams{
		AccountID: conta, Externo: externo, Email: strings.TrimSpace(eu.Email), Nome: strings.TrimSpace(eu.Nome),
		SegredoUrl: seladoURL, SegredoHash: hashDoSegredo(segredo), TokenWebhook: seladoToken,
	})
	if err != nil {
		return banco.Conexao{}, err
	}
	access, err := s.selar(token, aadDoAccess(c.ID))
	if err != nil {
		return banco.Conexao{}, err
	}
	if err := q.GravarAccess(ctx, banco.GravarAccessParams{ID: c.ID, Access: access}); err != nil {
		return banco.Conexao{}, err
	}
	c.Access = access
	return c, tx.Commit(ctx)
}

// avisarConexao enfileira o estado da conexão para o núcleo, com o que a OLX
// recusou dos webhooks como motivo.
func (s *Servico) avisarConexao(ctx context.Context, c banco.Conexao) (string, error) {
	motivo := c.Motivo
	if c.Status == protocolo.ConexaoConectada {
		motivo = c.WebhooksErro
	}
	ev := protocolo.Evento{
		ID:   fmt.Sprintf("conexao:%s:%s:%d", c.Externo, c.Status, s.agora().UnixNano()),
		Tipo: protocolo.EventoConexao, ContaID: c.AccountID, ContaExterna: c.Externo, Em: s.agora(),
		Conexao: &protocolo.Conexao{Status: c.Status, Usuario: c.Email, Nome: c.Nome, Motivo: motivo},
	}
	return ev.ID, s.enfileirar(ctx, s.q(), ev)
}
