package mercadolivre

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/agenciabs7/kommohub/internal/integracao/mercadolivre/banco"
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
	pend, err := s.q().PendenciasPorVendedor(r.Context(), conta)
	if err != nil {
		s.erroInterno(w, r, "contando as pendências", err)
		return
	}
	porVendedor := map[int64]banco.PendenciasPorVendedorRow{}
	for _, p := range pend {
		porVendedor[p.SellerID] = p
	}
	resumo, err := s.q().ResumoDoCatalogo(r.Context(), conta)
	if err != nil {
		s.erroInterno(w, r, "contando os anúncios do catálogo", err)
		return
	}
	itens := map[int64]int{}
	for _, c := range resumo {
		itens[c.SellerID] = int(c.Itens)
	}
	out := make([]protocolo.ConexaoDoServico, 0, len(conexoes))
	for _, c := range conexoes {
		d := protocolo.ConexaoDoServico{
			ContaExterna: strconv.FormatInt(c.SellerID, 10), Usuario: c.Apelido, Nome: c.Nome,
			Status: c.Status, Motivo: c.Motivo, ConectadaEm: c.ConectadaEm.Time,
			Pendentes: int(porVendedor[c.SellerID].Pendentes), Falhas: int(porVendedor[c.SellerID].Falhas),
		}
		if c.UltimaNotificacaoEm.Valid {
			t := c.UltimaNotificacaoEm.Time
			d.UltimaNotificacaoEm = &t
		}
		if catalogoEmUso(c, s.agora()) {
			d.ItensNoCatalogo, d.ErroDoCatalogo = itens[c.SellerID], c.CatalogoErro
			if c.CatalogoSincronizadoEm.Valid {
				t := c.CatalogoSincronizadoEm.Time
				d.CatalogoSincronizadoEm = &t
			}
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
	vendedor, err := strconv.ParseInt(r.PathValue("externa"), 10, 64)
	if err != nil {
		protocolo.EscreverErro(w, http.StatusBadRequest, protocolo.ErroInvalido, "Conta do Mercado Livre inválida.")
		return banco.Conexao{}, false
	}
	c, err := s.q().ConexaoDoVendedor(r.Context(), banco.ConexaoDoVendedorParams{AccountID: conta, SellerID: vendedor})
	if errors.Is(err, pgx.ErrNoRows) {
		protocolo.EscreverErro(w, http.StatusNotFound, protocolo.ErroNaoEncontrado, "Esta conta do Mercado Livre não está conectada.")
		return banco.Conexao{}, false
	}
	if err != nil {
		s.erroInterno(w, r, "lendo a conexão", err)
		return banco.Conexao{}, false
	}
	return c, true
}

// desconectar apaga os tokens do vendedor. O núcleo já marcou o espelho;
// aqui é o que garante que ninguém mais fala com o Mercado Livre por ele.
func (s *Servico) desconectar(w http.ResponseWriter, r *http.Request) {
	c, ok := s.conexaoDaRota(w, r)
	if !ok {
		return
	}
	if err := s.q().MarcarConexao(r.Context(), banco.MarcarConexaoParams{
		ID: c.ID, Status: protocolo.ConexaoDesconectada, Motivo: "Desconectada pelo painel.",
	}); err != nil {
		s.erroInterno(w, r, "desconectando", err)
		return
	}
	s.log.InfoContext(r.Context(), "conta do Mercado Livre desconectada pelo painel", "conta", c.AccountID, "vendedor", c.SellerID)
	w.WriteHeader(http.StatusNoContent)
}

// removerConta apaga TUDO o que o serviço guarda da conta: o app, as
// conexões (e seus tokens), autorizações pendentes, as duas caixas.
func (s *Servico) removerConta(w http.ResponseWriter, r *http.Request) {
	conta, ok := contaDaRota(w, r)
	if !ok {
		return
	}
	if err := s.remover(r.Context(), conta); err != nil {
		s.erroInterno(w, r, "removendo a conta", err)
		return
	}
	s.log.InfoContext(r.Context(), "integração do Mercado Livre removida da conta", "conta", conta)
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
		q.RemoverEventosDaConta, q.RemoverNotificacoesDaConta, q.RemoverPendentesDaConta,
		q.RemoverConexoesDaConta, q.RemoverAppDaConta,
	} {
		if err := apagar(ctx, conta); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// sincronizar pede a conferência com o Mercado Livre agora: as perguntas sem
// resposta entram na caixa de entrada, e o catálogo em uso é lido de novo.
// Responde antes de terminar — com
// muitas perguntas a conferência passa do prazo do núcleo — e o resultado
// aparece na conversa (e no log).
func (s *Servico) sincronizar(w http.ResponseWriter, r *http.Request) {
	c, ok := s.conexaoDaRota(w, r)
	if !ok {
		return
	}
	if c.Status != protocolo.ConexaoConectada {
		protocolo.EscreverErro(w, http.StatusConflict, protocolo.ErroDesconectada,
			"Esta conta do Mercado Livre não está conectada. Conecte de novo em Integrações.")
		return
	}
	if n, err := s.q().PedirNovaVarredura(r.Context(), c.ID); err == nil && n > 0 {
		select {
		case s.acordarCatalogo <- struct{}{}:
		default:
		}
	}
	go func(ctx context.Context) {
		ctx, cancelar := context.WithTimeout(ctx, 5*time.Minute)
		defer cancelar()
		if n, err := s.reconciliarConexao(ctx, c); err != nil {
			s.log.WarnContext(ctx, "conferência pedida pelo painel falhou", "conta", c.AccountID, "vendedor", c.SellerID, "err", err)
		} else {
			s.log.InfoContext(ctx, "conferência pedida pelo painel", "conta", c.AccountID, "vendedor", c.SellerID, "perguntas", n)
		}
	}(context.WithoutCancel(r.Context()))
	w.WriteHeader(http.StatusAccepted)
}
