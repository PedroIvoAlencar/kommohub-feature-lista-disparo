package mercadolivre

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/agenciabs7/kommohub/internal/integracao/mercadolivre/banco"
	"github.com/agenciabs7/kommohub/internal/integracao/mercadolivre/ml"
	"github.com/agenciabs7/kommohub/internal/integracao/protocolo"
	"github.com/agenciabs7/kommohub/internal/platform/crypto"
)

// ---------------------------------------------------------------- o app

func (s *Servico) respostaDoApp(ctx context.Context, conta uuid.UUID) (protocolo.App, error) {
	out := protocolo.App{URLDeRetorno: s.cfg.URLDeRetorno(), URLDeNotificacoes: s.cfg.URLDeNotificacoes(conta.String())}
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
	if _, err := strconv.ParseInt(e.ClientID, 10, 64); err != nil {
		protocolo.EscreverErro(w, http.StatusBadRequest, protocolo.ErroInvalido,
			"O ID do app do Mercado Livre é um número (o \"App ID\" na página do app no DevCenter).")
		return
	}
	segredo := e.Segredo
	if segredo == "" {
		// Sem segredo novo, mantém o guardado — mas na primeira vez ele é
		// obrigatório.
		atual, err := s.q().BuscarApp(r.Context(), conta)
		if errors.Is(err, pgx.ErrNoRows) {
			protocolo.EscreverErro(w, http.StatusBadRequest, protocolo.ErroInvalido,
				"Informe a chave secreta do app (\"Secret Key\" na página do app no DevCenter do Mercado Livre).")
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

// appDaConta abre o app guardado para falar com o Mercado Livre.
func (s *Servico) appDaConta(ctx context.Context, q *banco.Queries, conta uuid.UUID) (ml.App, error) {
	app, err := q.BuscarApp(ctx, conta)
	if err != nil {
		return ml.App{}, err
	}
	segredo, err := s.abrir(app.Segredo, aadDoApp(conta))
	if err != nil {
		return ml.App{}, fmt.Errorf("abrindo o segredo do app: %w", err)
	}
	return ml.App{ClientID: app.ClientID, Segredo: segredo}, nil
}

// ---------------------------------------------------------------- autorização

// validadeDaAutorizacao é quanto o vendedor tem para concluir a tela do
// Mercado Livre.
const validadeDaAutorizacao = 15 * time.Minute

func aleatorio(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// desafioPKCE é o S256 do verificador.
func desafioPKCE(verificador string) string {
	h := sha256.Sum256([]byte(verificador))
	return base64.RawURLEncoding.EncodeToString(h[:])
}

// iniciarAutorizacao devolve a tela do Mercado Livre. O state é um nonce
// aleatório e de uso único guardado aqui junto da conta e do verificador
// PKCE: o retorno é público, e é o nonce que diz de qual conta é a volta.
func (s *Servico) iniciarAutorizacao(w http.ResponseWriter, r *http.Request) {
	conta, ok := contaDaRota(w, r)
	if !ok {
		return
	}
	app, err := s.appDaConta(r.Context(), s.q(), conta)
	if errors.Is(err, pgx.ErrNoRows) {
		protocolo.EscreverErro(w, http.StatusConflict, protocolo.ErroNaoConfigurado,
			"Cadastre o ID e a chave secreta do app do Mercado Livre antes de conectar.")
		return
	}
	if err != nil {
		s.erroInterno(w, r, "lendo o app", err)
		return
	}
	nonce := aleatorio(32)
	verificador := base64.RawURLEncoding.EncodeToString([]byte(aleatorio(32)))
	if err := s.q().CriarAutorizacaoPendente(r.Context(), banco.CriarAutorizacaoPendenteParams{
		Nonce: nonce, AccountID: conta, Verificador: verificador,
		ExpiraEm: pgtype.Timestamptz{Time: s.agora().Add(validadeDaAutorizacao), Valid: true},
	}); err != nil {
		s.erroInterno(w, r, "guardando a autorização", err)
		return
	}
	protocolo.EscreverJSON(w, http.StatusOK, protocolo.URLDeConexao{
		URL: s.ml.URLDeAutorizacao(app, s.cfg.URLDeRetorno(), nonce, desafioPKCE(verificador)),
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

// retornoDaAutorizacao é a volta do Mercado Livre: troca o código pelos
// tokens, lê o vendedor, guarda a conexão e avisa o núcleo.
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
	app, err := s.appDaConta(ctx, s.q(), conta)
	if err != nil {
		s.log.WarnContext(ctx, "retorno da autorização sem o app da conta", "conta", conta, "err", err)
		s.voltarAoPainel(w, r, "app_ausente")
		return
	}
	tokens, err := s.ml.TrocarCodigo(ctx, app, codigo, pendente.Verificador, s.cfg.URLDeRetorno())
	if err != nil {
		s.log.WarnContext(ctx, "o Mercado Livre não trocou o código", "conta", conta, "err", err)
		s.voltarAoPainel(w, r, "troca_recusada")
		return
	}
	eu, err := s.ml.Eu(ctx, tokens.Access)
	if err != nil {
		s.log.WarnContext(ctx, "não consegui ler o vendedor autorizado", "conta", conta, "err", err)
		s.voltarAoPainel(w, r, "vendedor_ilegivel")
		return
	}
	ev, err := s.guardarConexao(ctx, conta, eu, tokens)
	if err != nil {
		s.log.ErrorContext(ctx, "não consegui guardar a conexão", "conta", conta, "err", err)
		s.voltarAoPainel(w, r, "falha_interna")
		return
	}
	// O painel lê as contas assim que o navegador volta: entregar agora, e
	// não no próximo giro do laço, é o que faz a conta já aparecer lá.
	ctxEntrega, cancelar := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancelar()
	s.entregarJa(ctxEntrega, ev)
	s.log.InfoContext(ctx, "conta do Mercado Livre conectada", "conta", conta, "vendedor", eu.ID, "apelido", eu.Nickname)
	s.voltarAoPainel(w, r, "")
}

// guardarConexao grava a conexão, sela os tokens com o id dela e enfileira o
// aviso ao núcleo — tudo na mesma transação.
func (s *Servico) guardarConexao(ctx context.Context, conta uuid.UUID, eu ml.Usuario, t ml.Tokens) (string, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	q := banco.New(tx)
	c, err := q.GuardarConexao(ctx, banco.GuardarConexaoParams{AccountID: conta, SellerID: eu.ID, Apelido: eu.Nickname, Nome: eu.Nome()})
	if err != nil {
		return "", err
	}
	if err := s.gravarTokens(ctx, q, c.ID, t); err != nil {
		return "", err
	}
	ev := protocolo.Evento{
		ID:   fmt.Sprintf("conexao:%d:%s:%d", eu.ID, protocolo.ConexaoConectada, s.agora().UnixNano()),
		Tipo: protocolo.EventoConexao, ContaID: conta, ContaExterna: strconv.FormatInt(eu.ID, 10), Em: s.agora(),
		Conexao: &protocolo.Conexao{Status: protocolo.ConexaoConectada, Usuario: eu.Nickname, Nome: eu.Nome()},
	}
	if err := s.enfileirar(ctx, q, ev); err != nil {
		return "", err
	}
	return ev.ID, tx.Commit(ctx)
}

func (s *Servico) gravarTokens(ctx context.Context, q *banco.Queries, conexao uuid.UUID, t ml.Tokens) error {
	access, err := s.selar(t.Access, aadDoAccess(conexao))
	if err != nil {
		return err
	}
	refresh, err := s.selar(t.Refresh, aadDoRefresh(conexao))
	if err != nil {
		return err
	}
	return q.GravarTokens(ctx, banco.GravarTokensParams{
		ID: conexao, Access: access, Refresh: refresh,
		ExpiraEm: pgtype.Timestamptz{Time: t.ExpiraEm, Valid: true},
	})
}
