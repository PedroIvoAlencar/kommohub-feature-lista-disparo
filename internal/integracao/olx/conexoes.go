package olx

import (
	"context"
	"errors"
	"net/http"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/agenciabs7/kommohub/internal/integracao/olx/banco"
	"github.com/agenciabs7/kommohub/internal/integracao/protocolo"
)

// listarConexoes é o diagnóstico de cada vendedor: o núcleo tem o espelho
// (estado e interruptores), e junta isto para o painel mostrar a saúde.
func (s *Servico) listarConexoes(w http.ResponseWriter, r *http.Request) {
	conta, ok := contaDaRota(w, r)
	if !ok {
		return
	}
	conexoes, err := s.q().ConexoesDaConta(r.Context(), conta)
	if err != nil {
		s.erroInterno(w, r, "listando as conexões", err)
		return
	}
	pend, err := s.q().PendenciasPorConexao(r.Context(), conta)
	if err != nil {
		s.erroInterno(w, r, "contando as pendências", err)
		return
	}
	porConexao := map[uuid.UUID]banco.PendenciasPorConexaoRow{}
	for _, p := range pend {
		porConexao[p.ConexaoID] = p
	}
	out := make([]protocolo.ConexaoDoServico, 0, len(conexoes))
	for _, c := range conexoes {
		p, temEntrada := porConexao[c.ID]
		d := protocolo.ConexaoDoServico{
			ContaExterna: c.Externo, Usuario: c.Email, Nome: c.Nome, Status: c.Status, Motivo: c.Motivo,
			ConectadaEm: c.ConectadaEm.Time, Pendentes: int(p.Pendentes), Falhas: int(p.Falhas),
		}
		if c.Status == protocolo.ConexaoConectada {
			d.Motivo = c.WebhooksErro
		}
		if temEntrada {
			t := p.Ultima
			d.UltimaNotificacaoEm = &t
		}
		out = append(out, d)
	}
	protocolo.EscreverJSON(w, http.StatusOK, out)
}

func (s *Servico) conexaoDaRota(w http.ResponseWriter, r *http.Request) (banco.Conexao, bool) {
	conta, ok := contaDaRota(w, r)
	if !ok {
		return banco.Conexao{}, false
	}
	c, err := s.q().ConexaoDoVendedor(r.Context(), banco.ConexaoDoVendedorParams{AccountID: conta, Externo: r.PathValue("externa")})
	if errors.Is(err, pgx.ErrNoRows) {
		protocolo.EscreverErro(w, http.StatusNotFound, protocolo.ErroNaoEncontrado, "Esta conta da OLX não está conectada.")
		return banco.Conexao{}, false
	}
	if err != nil {
		s.erroInterno(w, r, "lendo a conexão", err)
		return banco.Conexao{}, false
	}
	return c, true
}

// desconectar desfaz os webhooks na OLX e apaga o token. O núcleo já marcou
// o espelho; aqui é o que garante que a OLX para de mandar o chat e os leads
// para cá.
func (s *Servico) desconectar(w http.ResponseWriter, r *http.Request) {
	c, ok := s.conexaoDaRota(w, r)
	if !ok {
		return
	}
	if token, err := s.tokenDaConexao(c); err == nil {
		s.desativarWebhooks(r.Context(), c, token)
	}
	if err := s.q().MarcarConexao(r.Context(), banco.MarcarConexaoParams{
		ID: c.ID, Status: protocolo.ConexaoDesconectada, Motivo: "Desconectada pelo painel.",
	}); err != nil {
		s.erroInterno(w, r, "desconectando", err)
		return
	}
	s.log.InfoContext(r.Context(), "conta da OLX desconectada pelo painel", "conta", c.AccountID, "vendedor", c.Externo)
	w.WriteHeader(http.StatusNoContent)
}

// removerConta desfaz os webhooks de cada vendedor e apaga TUDO o que o
// serviço guarda da conta: o app, as conexões (e seus tokens), autorizações
// pendentes, as duas caixas.
func (s *Servico) removerConta(w http.ResponseWriter, r *http.Request) {
	conta, ok := contaDaRota(w, r)
	if !ok {
		return
	}
	if conexoes, err := s.q().ConexoesDaConta(r.Context(), conta); err == nil {
		for _, c := range conexoes {
			if token, err := s.tokenDaConexao(c); err == nil {
				s.desativarWebhooks(r.Context(), c, token)
			}
		}
	}
	if err := s.remover(r.Context(), conta); err != nil {
		s.erroInterno(w, r, "removendo a conta", err)
		return
	}
	s.log.InfoContext(r.Context(), "integração da OLX removida da conta", "conta", conta)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Servico) remover(ctx context.Context, conta uuid.UUID) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	q := banco.New(tx)
	for _, apagar := range []func(context.Context, uuid.UUID) error{
		q.RemoverEventosDaConta, q.RemoverPendentesDaConta, q.RemoverConexoesDaConta, q.RemoverAppDaConta,
	} {
		if err := apagar(ctx, conta); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// sincronizar cadastra de novo na OLX o webhook que faltar (o que ela recusou
// ao conectar, ou que sumiu de lá) e diz o que ainda ficou de fora.
func (s *Servico) sincronizar(w http.ResponseWriter, r *http.Request) {
	c, ok := s.conexaoDaRota(w, r)
	if !ok {
		return
	}
	token, err := s.tokenDaConexao(c)
	if err != nil {
		protocolo.EscreverErro(w, http.StatusConflict, protocolo.ErroDesconectada,
			"Esta conta da OLX não está conectada. Conecte de novo em Integrações.")
		return
	}
	antes := c.WebhooksErro
	c, err = s.ativarWebhooks(r.Context(), c, token)
	if err != nil {
		s.erroInterno(w, r, "cadastrando os webhooks", err)
		return
	}
	if c.Status != protocolo.ConexaoConectada {
		protocolo.EscreverErro(w, http.StatusConflict, protocolo.ErroDesconectada,
			"A OLX não aceitou mais o acesso a esta conta. Conecte de novo em Integrações.")
		return
	}
	if c.WebhooksErro != antes {
		// O motivo mostrado no painel vem do espelho do núcleo.
		if _, err := s.avisarConexao(r.Context(), c); err != nil {
			s.log.WarnContext(r.Context(), "estado dos webhooks não avisado ao núcleo", "conexao", c.ID, "err", err)
		}
	}
	if c.WebhooksErro != "" {
		protocolo.EscreverErro(w, http.StatusConflict, protocolo.ErroNaoPermitido, c.WebhooksErro)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}
