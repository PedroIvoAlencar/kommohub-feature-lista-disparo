package mercadolivre

import (
	"context"
	"time"
)

// Os laços de fundo: entregar ao núcleo, processar a caixa de entrada,
// conferir as perguntas sem resposta, ler os anúncios do catálogo, renovar
// tokens e limpar. Cada linha das filas é reivindicada com FOR UPDATE
// SKIP LOCKED e prazo, e a renovação trava a conexão — então duas réplicas
// (a velha e a nova, durante um deploy) podem rodar juntas sem pisar uma na
// outra, e uma réplica que morre no meio devolve o trabalho para a fila.

// De quanto em quanto tempo cada laço roda.
const (
	intervaloDaEntrega      = 3 * time.Second
	intervaloDaCaixa        = 2 * time.Second
	intervaloDaRenovacao    = time.Minute
	intervaloDaLimpeza      = 6 * time.Hour
	retencaoDoQueJaResolveu = 30 * 24 * time.Hour
)

// Trabalhar roda os laços até o contexto acabar.
func (s *Servico) Trabalhar(ctx context.Context) {
	go s.laco(ctx, "entrega", intervaloDaEntrega, s.acordarEntrega, func(ctx context.Context) {
		for s.entregarPendentes(ctx, "") > 0 { // fila cheia: esvazia antes de dormir
		}
	})
	go s.laco(ctx, "caixa de entrada", intervaloDaCaixa, s.acordarCaixa, func(ctx context.Context) {
		for s.processarNotificacoes(ctx) > 0 {
		}
	})
	go s.laco(ctx, "conferência das perguntas", intervaloDaReconciliacao, nil, s.reconciliar)
	go s.laco(ctx, "catálogo", intervaloDoCatalogo, s.acordarCatalogo, s.sincronizarCatalogos)
	go s.laco(ctx, "renovação", intervaloDaRenovacao, nil, s.renovarVencendo)
	go s.laco(ctx, "limpeza", intervaloDaLimpeza, nil, s.limpar)
}

// laco chama f a cada intervalo (ou quando acordado). Um pânico em f vira log
// e o laço segue: um recurso estranho do Mercado Livre não pode parar a
// entrega de todo mundo.
func (s *Servico) laco(ctx context.Context, nome string, intervalo time.Duration, acordar <-chan struct{}, f func(context.Context)) {
	t := time.NewTicker(intervalo)
	defer t.Stop()
	for {
		func() {
			defer func() {
				if p := recover(); p != nil {
					s.log.Error("laço do serviço do Mercado Livre entrou em pânico", "laco", nome, "panico", p)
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
	notif, err1 := s.q().ExpurgarNotificacoes(ctx, antes)
	eventos, err2 := s.q().ExpurgarEventos(ctx, antes)
	pend, err3 := s.q().LimparAutorizacoesVencidas(ctx)
	if err1 != nil || err2 != nil || err3 != nil {
		s.log.WarnContext(ctx, "limpeza do serviço do Mercado Livre incompleta", "err_notificacoes", err1, "err_eventos", err2, "err_pendentes", err3)
		return
	}
	if notif+eventos+pend > 0 {
		s.log.InfoContext(ctx, "limpeza do serviço do Mercado Livre", "notificacoes", notif, "eventos", eventos, "autorizacoes_vencidas", pend)
	}
}
