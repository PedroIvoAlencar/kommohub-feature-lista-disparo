package mercadolivre

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/agenciabs7/kommohub/internal/integracao/mercadolivre/banco"
	"github.com/agenciabs7/kommohub/internal/integracao/mercadolivre/ml"
	"github.com/agenciabs7/kommohub/internal/integracao/protocolo"
)

// O access token do Mercado Livre dura poucas horas, e o refresh token é de
// uso único: cada renovação devolve um par novo e invalida o velho. Daí as
// duas regras deste arquivo — renovar com a linha travada (duas renovações
// ao mesmo tempo gastariam o mesmo refresh, e a segunda derrubaria a conta), e
// gravar o par novo na mesma transação que leu o velho.

// antecedenciaDaRenovacao: renova antes de vencer, para nenhuma chamada usar
// um token que expira no meio dela.
const antecedenciaDaRenovacao = 15 * time.Minute

// ErrConexaoInativa: a conexão não está conectada (expirou, foi desconectada).
var ErrConexaoInativa = errors.New("a conta do Mercado Livre não está conectada")

// renovarVencendo renova as conexões perto de vencer. É o laço de fundo; o
// uso no caminho de uma chamada passa por tokenDaConexao.
func (s *Servico) renovarVencendo(ctx context.Context) {
	ids, err := s.q().ConexoesAVencer(ctx, pgTempo(s.agora().Add(antecedenciaDaRenovacao)))
	if err != nil {
		s.log.WarnContext(ctx, "não consegui listar as conexões a renovar", "err", err)
		return
	}
	for _, id := range ids {
		if _, err := s.renovar(ctx, id, false); err != nil && !errors.Is(err, ErrConexaoInativa) {
			s.log.WarnContext(ctx, "renovação do token falhou; tenta de novo no próximo giro", "conexao", id, "err", err)
		}
	}
}

// tokenDaConexao devolve um access token válido, renovando se for preciso.
func (s *Servico) tokenDaConexao(ctx context.Context, conexao uuid.UUID) (string, error) {
	return s.renovar(ctx, conexao, true)
}

// renovar trava a conexão, e só chama o Mercado Livre se o token ainda
// estiver perto de vencer DEPOIS de travar — quem chegou antes pode já ter
// renovado. Com devolver, abre e devolve o access token vigente.
func (s *Servico) renovar(ctx context.Context, conexao uuid.UUID, devolver bool) (string, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	q := banco.New(tx)

	c, err := q.ConexaoParaRenovar(ctx, conexao)
	if err != nil {
		return "", err
	}
	if c.Status != protocolo.ConexaoConectada || c.Refresh == nil {
		return "", ErrConexaoInativa
	}
	if c.ExpiraEm.Valid && c.ExpiraEm.Time.After(s.agora().Add(antecedenciaDaRenovacao)) {
		if !devolver {
			return "", tx.Commit(ctx)
		}
		access, err := s.abrir(c.Access, aadDoAccess(c.ID))
		if err != nil {
			return "", fmt.Errorf("abrindo o token de acesso: %w", err)
		}
		return access, tx.Commit(ctx)
	}

	app, err := s.appDaConta(ctx, q, c.AccountID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", s.expirar(ctx, q, tx, c, "O app do Mercado Livre foi removido desta conta. Cadastre o app e conecte de novo.")
	}
	if err != nil {
		return "", err
	}
	refresh, err := s.abrir(c.Refresh, aadDoRefresh(c.ID))
	if err != nil {
		return "", fmt.Errorf("abrindo o refresh token: %w", err)
	}
	novos, err := s.ml.Renovar(ctx, app, refresh)
	if errors.Is(err, ml.ErrAutorizacaoRevogada) {
		return "", s.expirar(ctx, q, tx, c,
			"O Mercado Livre não aceitou mais a autorização desta conta (o vendedor pode ter revogado o acesso ou trocado a senha).")
	}
	if err != nil {
		return "", err
	}
	if err := s.gravarTokens(ctx, q, c.ID, novos); err != nil {
		return "", err
	}
	if err := tx.Commit(ctx); err != nil {
		// O Mercado Livre já invalidou o refresh velho e o novo não foi
		// gravado: a conta vai expirar na próxima renovação. É raro (o banco
		// caiu entre a resposta e o commit), mas tem de aparecer no log.
		s.log.ErrorContext(ctx, "TOKEN RENOVADO E NÃO GRAVADO — a conta vai precisar reconectar",
			"conexao", c.ID, "vendedor", c.SellerID, "err", err)
		return "", err
	}
	s.log.InfoContext(ctx, "token do Mercado Livre renovado", "conexao", c.ID, "vendedor", c.SellerID, "expira", novos.ExpiraEm)
	return novos.Access, nil
}

// expirar marca a conexão como expirada, apaga os tokens e avisa o núcleo —
// na mesma transação, para o aviso não se perder.
func (s *Servico) expirar(ctx context.Context, q *banco.Queries, tx pgx.Tx, c banco.Conexao, motivo string) error {
	if err := q.MarcarConexao(ctx, banco.MarcarConexaoParams{ID: c.ID, Status: protocolo.ConexaoExpirada, Motivo: motivo}); err != nil {
		return err
	}
	ev := protocolo.Evento{
		ID:   fmt.Sprintf("conexao:%d:%s:%d", c.SellerID, protocolo.ConexaoExpirada, s.agora().UnixNano()),
		Tipo: protocolo.EventoConexao, ContaID: c.AccountID, ContaExterna: strconv.FormatInt(c.SellerID, 10), Em: s.agora(),
		Conexao: &protocolo.Conexao{Status: protocolo.ConexaoExpirada, Motivo: motivo},
	}
	if err := s.enfileirar(ctx, q, ev); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	s.log.WarnContext(ctx, "conta do Mercado Livre expirou", "conta", c.AccountID, "vendedor", c.SellerID, "motivo", motivo)
	return ErrConexaoInativa
}
