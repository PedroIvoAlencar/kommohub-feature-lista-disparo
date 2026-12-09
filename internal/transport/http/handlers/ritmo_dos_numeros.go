package handlers

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/agenciabs7/kommohub/api/gen"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
	"github.com/agenciabs7/kommohub/internal/domain/ritmo"
	transport "github.com/agenciabs7/kommohub/internal/transport/http"
)

// O painel do ritmo: a configuração e o estado de cada número que faz envio
// automático, a fila, e o botão de retomar.
//
// Existe porque a fila sem tela é uma caixa-preta: a cadência "parou" e
// ninguém sabe que o número está esperando a janela das 08h, que bateu o teto
// do dia ou que pausou depois de três recusas do WhatsApp.

const (
	// optoutsParaPausar: 5% dos últimos 50 envios que puxaram conversa
	// (o 50 mora em OptoutsDepoisDosProativosV1), arredondado para cima. Lead
	// pedindo para parar é o sinal mais direto de que o número está sendo
	// denunciado — é o que leva o WhatsApp a restringir.
	optoutsParaPausar = 3
	ultimosProativos  = 50
)

// pausaAteRetomar é o "até" da pausa que não acaba sozinha. Um instante
// distante, e não 'infinity', para a comparação com o relógio funcionar igual
// no SQL e no Go.
var pausaAteRetomar = time.Date(9999, 12, 31, 0, 0, 0, 0, time.UTC)

func pausaSoRetomando(t time.Time) bool { return !t.Before(pausaAteRetomar) }

// ---------------------------------------------------------------- números

// filaDoNumeroDaConta é a fila do número das credenciais da conta, e se a
// conta tem um. Quando o mesmo número também foi trazido para a lista de
// números, a fila é a dele: é o mesmo aparelho, e duas filas dobrariam o ritmo
// de um número só.
func (s *Servidor) filaDoNumeroDaConta(ctx context.Context, contaID uuid.UUID) (string, bool) {
	if s.credenciais == nil {
		return numeroPrincipal, false
	}
	dados, err := s.credenciais.Uazapi(ctx, contaID)
	if err != nil || dados.InstanceToken == "" {
		return numeroPrincipal, false
	}
	if inst, ok := s.instanciaDoToken(ctx, contaID, dados.InstanceToken); ok {
		return inst.ID.String(), true
	}
	return numeroPrincipal, true
}

// faixa é um número como a fila o conhece.
type faixa struct {
	chave     string
	instancia *dbv1.WhatsappInstance
	// rotulo nomeia a fila que não é de número de WhatsApp (a do Instagram).
	rotulo string
}

func (f faixa) nome() string {
	switch {
	case f.instancia != nil:
		return f.instancia.Name
	case f.rotulo != "":
		return f.rotulo
	case f.chave == numeroPrincipal:
		return "Número principal"
	default:
		return "Número removido"
	}
}

// faixasDaConta são os números que a tela mostra: o principal (quando não é
// também um número da lista), cada número que tem token para enviar, e o de um
// número já removido que ainda tem fila — esconder fila é pior que mostrar um
// número que não existe mais.
func (s *Servidor) faixasDaConta(ctx context.Context, contaID uuid.UUID) ([]faixa, error) {
	q := s.q()
	var out []faixa
	vistas := map[string]bool{}
	if chave, tem := s.filaDoNumeroDaConta(ctx, contaID); tem && chave == numeroPrincipal {
		out = append(out, faixa{chave: numeroPrincipal})
		vistas[numeroPrincipal] = true
	}
	insts, err := q.ListarInstanciasWhatsappV1(ctx, contaID)
	if err != nil {
		return nil, err
	}
	for i := range insts {
		if insts[i].TokenRef == "" {
			continue
		}
		out = append(out, faixa{chave: insts[i].ID.String(), instancia: &insts[i]})
		vistas[insts[i].ID.String()] = true
	}
	comFila, err := q.FaixasComFilaDaContaV1(ctx, contaID)
	if err != nil {
		return nil, err
	}
	for _, n := range comFila {
		if vistas[n] {
			continue
		}
		f := faixa{chave: n}
		if id, ok := strings.CutPrefix(n, prefixoFilaInstagram); ok {
			f.rotulo = "Instagram"
			if igID, err := uuid.Parse(id); err == nil {
				if ig, err := q.BuscarInstagramContaV1(ctx, dbv1.BuscarInstagramContaV1Params{ID: igID, AccountID: contaID}); err == nil {
					f.rotulo = "Instagram @" + ig.Usuario
				}
			}
		}
		// A fila de uma conta conectada de integração (o pós-venda do Mercado
		// Livre): sem isto, aparecia como "Número removido".
		if id, ok := strings.CutPrefix(n, prefixoFilaIntegracao); ok {
			f.rotulo = "Integração"
			if icID, err := uuid.Parse(id); err == nil {
				if ic, err := q.BuscarIntegracaoContaPorIDV1(ctx, dbv1.BuscarIntegracaoContaPorIDV1Params{ID: icID, AccountID: contaID}); err == nil {
					m, _ := s.manifestoDe(ctx, ic.Integracao)
					f.rotulo = nomeDaIntegracao(ic.Integracao, m) + " " + quemNaIntegracao(ic)
				}
			}
		}
		out = append(out, f)
		vistas[n] = true
	}
	return out, nil
}

func (s *Servidor) faixaDaConta(ctx context.Context, contaID uuid.UUID, chave string) (faixa, error) {
	faixas, err := s.faixasDaConta(ctx, contaID)
	if err != nil {
		return faixa{}, transport.Interno(err)
	}
	for _, f := range faixas {
		if f.chave == chave {
			return f, nil
		}
	}
	return faixa{}, transport.NotFound("Este número não faz envios automáticos nesta conta. Confira a lista em Configurações › WhatsApp.")
}

// ritmoGravado é a configuração do número; sem linha, os padrões — os mesmos
// que a tabela dá à linha nova (o teste de aceitação confere que não divergem).
func (s *Servidor) ritmoGravado(ctx context.Context, contaID uuid.UUID, chave string) (dbv1.RitmoDosNumero, error) {
	l, err := s.q().BuscarRitmoDoNumeroV1(ctx, dbv1.BuscarRitmoDoNumeroV1Params{AccountID: contaID, Numero: chave})
	if errors.Is(err, pgx.ErrNoRows) {
		p := ritmo.Padrao(nil)
		l = dbv1.RitmoDosNumero{
			AccountID: contaID, Numero: chave,
			IntervaloMinS: i32(int(p.IntervaloMin / time.Second)), IntervaloMaxS: i32(int(p.IntervaloMax / time.Second)),
			TetoHora: i32(p.TetoPorHora), TetoDia: i32(p.TetoPorDia),
			JanelaInicioMin: i32(p.JanelaInicio), JanelaFimMin: i32(p.JanelaFim),
			Dias: diasGravados(p.Dias),
		}
		return l, nil
	}
	return l, err
}

func diasGravados(dias [7]bool) []int32 {
	out := make([]int32, 0, 7)
	for d, abre := range dias {
		if abre {
			out = append(out, i32(d))
		}
	}
	return out
}

func paraPacingSettings(l dbv1.RitmoDosNumero) gen.PacingSettings {
	dias := make([]int, 0, len(l.Dias))
	for _, d := range l.Dias {
		dias = append(dias, int(d))
	}
	return gen.PacingSettings{
		IntervalMinSeconds: int(l.IntervaloMinS), IntervalMaxSeconds: int(l.IntervaloMaxS),
		MaxPerHour: int(l.TetoHora), MaxPerDay: int(l.TetoDia),
		WindowStartMinute: int(l.JanelaInicioMin), WindowEndMinute: int(l.JanelaFimMin),
		Weekdays: dias,
	}
}

var motivoDaEspera = map[ritmo.Motivo]gen.PacingWaitReason{
	ritmo.PorIntervalo:  gen.Interval,
	ritmo.PorJanela:     gen.Window,
	ritmo.PorTetoDaHora: gen.HourCap,
	ritmo.PorTetoDoDia:  gen.DayCap,
}

// ritmoDaFaixa é a configuração e o estado do número agora, com a mesma
// decisão que o despachante toma (ritmo.Liberado): a tela não pode dizer
// "enviando" de um número que o despachante segura.
func (s *Servidor) ritmoDaFaixa(ctx context.Context, contaID uuid.UUID, f faixa, agora time.Time) (gen.NumberPacing, error) {
	q := s.q()
	linha, err := s.ritmoGravado(ctx, contaID, f.chave)
	if err != nil {
		return gen.NumberPacing{}, err
	}
	naFila, err := q.ContarNaFilaDoNumeroV1(ctx, dbv1.ContarNaFilaDoNumeroV1Params{AccountID: contaID, Numero: f.chave})
	if err != nil {
		return gen.NumberPacing{}, err
	}
	estado := s.estadoDoNumero(ctx, linha, agora)
	out := gen.NumberPacing{
		Lane: f.chave, Name: f.nome(), Settings: paraPacingSettings(linha),
		Queued: int(naFila), SentLastDay: len(estado.Envios),
	}
	for _, t := range estado.Envios {
		if t.After(agora.Add(-time.Hour)) {
			out.SentLastHour++
		}
	}
	if f.instancia != nil {
		id, fone := f.instancia.ID, f.instancia.Phone
		out.NumberID, out.Phone = &id, &fone
	}

	switch {
	case linha.PausadoAte.Valid && linha.PausadoAte.Time.After(agora):
		out.Status = gen.PacingStatusPaused
		motivo := linha.PausaMotivo
		out.PauseReason = &motivo
		if ate := linha.PausadoAte.Time; !pausaSoRetomando(ate) {
			out.PausedUntil = &ate
		}
	case naFila == 0:
		out.Status = gen.PacingStatusIdle
	case f.instancia != nil && f.instancia.Status == "disconnected":
		out.Status = gen.PacingStatusScheduled
		m := gen.NumberDisconnected
		out.WaitReason = &m
	default:
		proximo, err := q.ProximoDaFilaV1(ctx, dbv1.ProximoDaFilaV1Params{AccountID: contaID, Numero: f.chave})
		if err != nil {
			return gen.NumberPacing{}, err
		}
		cfg := configDoRitmo(linha, s.fusoDoPainel(ctx, contaID))
		quando, motivo := ritmo.Liberado(agora, estado, cfg, proximo.Prioridade == 1)
		if !quando.After(agora) {
			out.Status = gen.PacingStatusSending
			break
		}
		out.Status = gen.PacingStatusScheduled
		out.NextSendAt = &quando
		if m, ok := motivoDaEspera[motivo]; ok {
			out.WaitReason = &m
		}
	}
	return out, nil
}

// ---------------------------------------------------------------- rotas

// ListOutboundPacing lista o ritmo e o estado de cada número.
func (s *Servidor) ListOutboundPacing(ctx context.Context, req gen.ListOutboundPacingRequestObject) (gen.ListOutboundPacingResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	faixas, err := s.faixasDaConta(ctx, req.AccountID)
	if err != nil {
		return nil, transport.Interno(err)
	}
	agora := time.Now()
	out := make([]gen.NumberPacing, 0, len(faixas))
	for _, f := range faixas {
		r, err := s.ritmoDaFaixa(ctx, req.AccountID, f, agora)
		if err != nil {
			return nil, transport.Interno(err)
		}
		out = append(out, r)
	}
	return gen.ListOutboundPacing200JSONResponse(out), nil
}

// UpdateOutboundPacing grava o ritmo de um número.
func (s *Servidor) UpdateOutboundPacing(ctx context.Context, req gen.UpdateOutboundPacingRequestObject) (gen.UpdateOutboundPacingResponseObject, error) {
	if _, err := s.autorizarEscritaNaConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	if req.Body == nil {
		return nil, transport.BadRequest("Informe o ritmo do número: intervalo, tetos e janela de horário.")
	}
	f, err := s.faixaDaConta(ctx, req.AccountID, req.Lane)
	if err != nil {
		return nil, err
	}
	b := *req.Body
	cfg := ritmo.Config{
		IntervaloMin: time.Duration(b.IntervalMinSeconds) * time.Second,
		IntervaloMax: time.Duration(b.IntervalMaxSeconds) * time.Second,
		TetoPorHora:  b.MaxPerHour, TetoPorDia: b.MaxPerDay,
		JanelaInicio: b.WindowStartMinute, JanelaFim: b.WindowEndMinute,
	}
	for _, d := range b.Weekdays {
		if d < 0 || d > 6 {
			return nil, ritmoInvalido("Os dias da semana vão de 0 (domingo) a 6 (sábado).")
		}
		cfg.Dias[d] = true
	}
	if err := cfg.Validar(); err != nil {
		return nil, ritmoInvalido(primeiraMaiuscula(err.Error()) + ".")
	}
	if _, err := s.q().GuardarRitmoDoNumeroV1(ctx, dbv1.GuardarRitmoDoNumeroV1Params{
		AccountID: req.AccountID, Numero: f.chave,
		IntervaloMinS: i32(b.IntervalMinSeconds), IntervaloMaxS: i32(b.IntervalMaxSeconds),
		TetoHora: i32(b.MaxPerHour), TetoDia: i32(b.MaxPerDay),
		JanelaInicioMin: i32(b.WindowStartMinute), JanelaFimMin: i32(b.WindowEndMinute),
		Dias: diasGravados(cfg.Dias),
	}); err != nil {
		return nil, transport.Interno(err)
	}
	out, err := s.ritmoDaFaixa(ctx, req.AccountID, f, time.Now())
	if err != nil {
		return nil, transport.Interno(err)
	}
	return gen.UpdateOutboundPacing200JSONResponse(out), nil
}

func ritmoInvalido(msg string) error {
	return &transport.ErroAPI{Status: http.StatusUnprocessableEntity, Code: "ritmo_invalido", Msg: msg}
}

// ResumeOutboundPacing tira a pausa de um número.
func (s *Servidor) ResumeOutboundPacing(ctx context.Context, req gen.ResumeOutboundPacingRequestObject) (gen.ResumeOutboundPacingResponseObject, error) {
	if _, err := s.autorizarEscritaNaConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	f, err := s.faixaDaConta(ctx, req.AccountID, req.Lane)
	if err != nil {
		return nil, err
	}
	if err := s.q().RetomarNumeroV1(ctx, dbv1.RetomarNumeroV1Params{AccountID: req.AccountID, Numero: f.chave}); err != nil {
		return nil, transport.Interno(err)
	}
	out, err := s.ritmoDaFaixa(ctx, req.AccountID, f, time.Now())
	if err != nil {
		return nil, transport.Interno(err)
	}
	return gen.ResumeOutboundPacing200JSONResponse(out), nil
}

var situacaoDoEnvio = map[string]gen.OutboundStatus{
	"fila": gen.OutboundStatusQueued, "enviando": gen.OutboundStatusSending, "enviado": gen.OutboundStatusSent,
	"falhou": gen.OutboundStatusFailed, "cancelado": gen.OutboundStatusCanceled, "incerto": gen.OutboundStatusUncertain,
}

var origemDoEnvio = map[string]gen.OutboundItemOrigin{
	"cadencia": gen.OutboundItemOriginCadence, "automacao": gen.OutboundItemOriginAutomation, "disparo": gen.OutboundItemOriginBroadcast,
}

// ListOutboundQueue lista a fila, com a previsão de saída do que espera a vez.
func (s *Servidor) ListOutboundQueue(ctx context.Context, req gen.ListOutboundQueueRequestObject) (gen.ListOutboundQueueResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	situacoes := make([]string, 0, len(req.Params.Status))
	for _, st := range req.Params.Status {
		achou := false
		for banco, api := range situacaoDoEnvio {
			if api == st {
				situacoes = append(situacoes, banco)
				achou = true
			}
		}
		if !achou {
			return nil, transport.BadRequest(fmt.Sprintf("Situação desconhecida: %q.", st))
		}
	}
	pagina, porPagina := paginacao(req.Params.Page, req.Params.PerPage)
	q := s.q()
	linhas, err := q.ListarFilaDeEnviosV1(ctx, dbv1.ListarFilaDeEnviosV1Params{
		AccountID: req.AccountID, Numero: req.Params.Lane, Situacoes: situacoes,
		Lim: i32(porPagina), Desloc: i32((pagina - 1) * porPagina),
	})
	if err != nil {
		return nil, transport.Interno(err)
	}
	total, err := q.ContarFilaDeEnviosV1(ctx, dbv1.ContarFilaDeEnviosV1Params{
		AccountID: req.AccountID, Numero: req.Params.Lane, Situacoes: situacoes,
	})
	if err != nil {
		return nil, transport.Interno(err)
	}

	agora := time.Now()
	previsoes := map[string]*previsaoDaFaixa{}
	itens := make([]gen.OutboundItem, 0, len(linhas))
	for _, l := range linhas {
		it := gen.OutboundItem{
			ID: l.ID, Lane: l.Numero, ConversationID: l.ConversationID, ConversationName: l.ConversaNome,
			Origin: origemDoEnvio[l.Origem], Kind: gen.Proactive, Text: l.Texto,
			Status: situacaoDoEnvio[l.Status], CreatedAt: l.CriadoEm.Time,
		}
		if l.Prioridade == 0 {
			it.Kind = gen.Reply
		}
		if l.Motivo != "" {
			motivo := l.Motivo
			it.Reason = &motivo
		}
		if l.EnviadoEm.Valid {
			t := l.EnviadoEm.Time
			it.SentAt = &t
		}
		if l.Status == "fila" {
			p, ok := previsoes[l.Numero]
			if !ok {
				p = s.previsaoDaFaixa(ctx, req.AccountID, l.Numero, agora)
				previsoes[l.Numero] = p
			}
			it.EstimatedAt = p.para(l.Prioridade == 1, int(l.AFrente))
		}
		itens = append(itens, it)
	}
	return gen.ListOutboundQueue200JSONResponse{
		Items: itens, Total: total, Page: pagina, PerPage: porPagina,
		HasNext: int64(pagina*porPagina) < total,
	}, nil
}

// previsaoDaFaixa é lida uma vez por número na página: a estimativa de cada
// item é a vez do número mais um intervalo médio por item à frente — a mesma
// conta de previsaoDoEnvio.
type previsaoDaFaixa struct {
	agora  time.Time
	cfg    ritmo.Config
	estado ritmo.Estado
	// parada: a fila não anda sozinha (pausa até retomar, número
	// desconectado) — não há previsão honesta a dar.
	parada bool
}

func (s *Servidor) previsaoDaFaixa(ctx context.Context, contaID uuid.UUID, chave string, agora time.Time) *previsaoDaFaixa {
	linha, err := s.ritmoGravado(ctx, contaID, chave)
	if err != nil {
		return &previsaoDaFaixa{parada: true}
	}
	p := &previsaoDaFaixa{agora: agora, cfg: configDoRitmo(linha, s.fusoDoPainel(ctx, contaID)), estado: s.estadoDoNumero(ctx, linha, agora)}
	if linha.PausadoAte.Valid && pausaSoRetomando(linha.PausadoAte.Time) {
		p.parada = true
	}
	if id, err := uuid.Parse(chave); err == nil {
		if st, err := s.q().StatusDoNumeroV1(ctx, dbv1.StatusDoNumeroV1Params{ID: id, AccountID: contaID}); err == nil && st == "disconnected" {
			p.parada = true
		}
	}
	return p
}

func (p *previsaoDaFaixa) para(proativa bool, aFrente int) *time.Time {
	if p.parada {
		return nil
	}
	quando, _ := ritmo.Liberado(p.agora, p.estado, p.cfg, proativa)
	quando = quando.Add(time.Duration(aFrente) * (p.cfg.IntervaloMin + p.cfg.IntervaloMax) / 2)
	return &quando
}

// ---------------------------------------------------------------- pedidos para parar

// conferirPedidosParaParar roda quando um lead pede para parar. Se o pedido
// veio depois de uma mensagem nossa que puxou conversa, e já são
// optoutsParaPausar entre os últimos envios assim do mesmo número, o número
// para de puxar conversa até alguém retomar: a pausa não acaba sozinha porque
// o problema é o que se está mandando, e isso só uma pessoa conserta.
func (s *Servidor) conferirPedidosParaParar(ctx context.Context, contaID, conversaID uuid.UUID) {
	q := s.q()
	numero, err := q.NumeroDoUltimoProativoV1(ctx, dbv1.NumeroDoUltimoProativoV1Params{AccountID: contaID, ConversationID: conversaID})
	if err != nil {
		return // o pedido não veio de mensagem automática nossa
	}
	n, err := q.OptoutsDepoisDosProativosV1(ctx, dbv1.OptoutsDepoisDosProativosV1Params{AccountID: contaID, Numero: numero})
	if err != nil || n < optoutsParaPausar {
		return
	}
	motivo := fmt.Sprintf("%d leads pediram para parar depois de receber mensagem automática (entre os últimos %d envios que puxaram conversa)", n, ultimosProativos)
	pausou, err := q.PausarNumeroAteV1(ctx, dbv1.PausarNumeroAteV1Params{
		Ate: pgTimestamptz(pausaAteRetomar), Motivo: motivo, AccountID: contaID, Numero: numero,
	})
	if err != nil || pausou == 0 {
		return // já estava pausado assim: a equipe já foi avisada
	}
	s.log.WarnContext(ctx, "número pausado por pedidos para parar", "conta", contaID, "numero", numero, "pedidos", n)
	if _, err := q.CriarNotificacaoV1(ctx, dbv1.CriarNotificacaoV1Params{
		AccountID: pgUUID(contaID), Event: "whatsapp", Category: "envios", Level: "warning",
		Title: "Envios automáticos pausados: leads pedindo para parar",
		Body: fmt.Sprintf("%d leads pediram para parar depois de receber mensagem automática. Revise o texto e o público das cadências e automações e retome o número em Configurações › WhatsApp. "+
			"Pedidos para parar levam o WhatsApp a restringir o número.", n),
	}); err != nil {
		s.log.WarnContext(ctx, "não consegui avisar a equipe da pausa", "err", err)
	}
}
