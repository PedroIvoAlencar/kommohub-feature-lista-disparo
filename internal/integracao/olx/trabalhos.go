package olx

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
)

// Os laços de fundo: entregar ao núcleo e limpar. Cada linha da fila de
// saída é reivindicada com FOR UPDATE SKIP LOCKED e prazo — então duas
// réplicas (a velha e a nova, durante um deploy) podem rodar juntas sem
// pisar uma na outra, e uma réplica que morre no meio devolve o trabalho
// para a fila.
//
// A caixa de entrada ainda não tem laço: o que os webhooks entregam fica
// guardado até o processamento do chat, dos leads e dos avisos de anúncio
// entrar (fases O2 a O4 de docs/plano-integracao-olx.md).

// De quanto em quanto tempo cada laço roda.
const (
	intervaloDaEntrega      = 3 * time.Second
	intervaloDaLimpeza      = 6 * time.Hour
	retencaoDoQueJaResolveu = 30 * 24 * time.Hour
)

// Trabalhar roda os laços até o contexto acabar.
func (s *Servico) Trabalhar(ctx context.Context) {
	go s.laco(ctx, "entrega", intervaloDaEntrega, s.acordarEntrega, func(ctx context.Context) {
		for s.entregarPendentes(ctx, "") > 0 { // fila cheia: esvazia antes de dormir
		}
	})
	go s.laco(ctx, "limpeza", intervaloDaLimpeza, nil, s.limpar)
}

// laco chama f a cada intervalo (ou quando acordado). Um pânico em f vira log
// e o laço segue.
func (s *Servico) laco(ctx context.Context, nome string, intervalo time.Duration, acordar <-chan struct{}, f func(context.Context)) {
	t := time.NewTicker(intervalo)
	defer t.Stop()
	for {
		func() {
			defer func() {
				if p := recover(); p != nil {
					s.log.Error("laço do serviço da OLX entrou em pânico", "laco", nome, "panico", p)
				}
			}()
			f(ctx)
		}()
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-acordar:
		}
	}
}

func (s *Servico) limpar(ctx context.Context) {
	antes := pgTempo(s.agora().Add(-retencaoDoQueJaResolveu))
	entradas, err1 := s.q().ExpurgarEntradas(ctx, antes)
	eventos, err2 := s.q().ExpurgarEventos(ctx, antes)
	pend, err3 := s.q().LimparAutorizacoesVencidas(ctx)
	if err1 != nil || err2 != nil || err3 != nil {
		s.log.WarnContext(ctx, "limpeza do serviço da OLX incompleta", "err_entradas", err1, "err_eventos", err2, "err_pendentes", err3)
		return
	}
	if entradas+eventos+pend > 0 {
		s.log.InfoContext(ctx, "limpeza do serviço da OLX", "entradas", entradas, "eventos", eventos, "autorizacoes_vencidas", pend)
	}
}

func pgTempo(t time.Time) pgtype.Timestamptz { return pgtype.Timestamptz{Time: t, Valid: true} }
