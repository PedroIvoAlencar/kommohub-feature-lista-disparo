package handlers

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/agenciabs7/kommohub/api/gen"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
	transport "github.com/agenciabs7/kommohub/internal/transport/http"
)

// A Máquina de Vendas é integração nativa, como o Hermes: aparece em toda
// instalação, ligar é a linha em integracoes_ativas, e o que ela mede vem do
// histórico de etapa (movimentos_de_etapa) que toda conta grava desde a 029,
// ligada ou não. Ligar mais tarde já encontra dados.

const slugMaquina = "maquinadevendas"

// periodoPadraoDaMaquina é o recorte do painel quando a tela não pede outro.
const periodoPadraoDaMaquina = 30

// periodoMaximoDaMaquina limita a coorte: um ano cobre a comparação com o ano
// passado, e mais que isso faz a consulta ler a conta inteira.
const periodoMaximoDaMaquina = 366

// integracaoMaquina é o card da Máquina no catálogo da página.
func integracaoMaquina(ligada map[string]time.Time) gen.Integration {
	funil := true
	i := gen.Integration{
		Slug:        gen.IntegrationSlug(slugMaquina),
		Name:        "Máquina de Vendas",
		Description: "Mede o funil da conta: quanto do que entra vira venda, onde ele vaza e quanto o lead espera pela resposta.",
		Available:   true,
		Capabilities: gen.IntegrationCapabilities{
			SalesFunnel: &funil,
		},
	}
	if em, ok := ligada[slugMaquina]; ok {
		i.Enabled = true
		i.EnabledAt = &em
	}
	return i
}

// ligarMaquina completa o ligar: o palpite do papel das etapas, para o painel
// já ter Novo, Ganho e Perdido numa conta do Kommo sem ninguém mapear nada.
// Falhar aqui não desfaz o ligar: o mapa pode ser feito à mão.
func (s *Servidor) ligarMaquina(ctx context.Context, contaID uuid.UUID) {
	err := postgres.InTenantTx(ctx, s.pool, contaID, func(tx pgx.Tx) error {
		return dbv1.New(tx).SugerirPapeisDaMaquinaV1(ctx, contaID)
	})
	if err != nil {
		s.log.WarnContext(ctx, "Máquina ligada sem o palpite das etapas", "conta", contaID, "err", err)
	}
}

// desligarMaquina tira a Máquina da conta sem apagar o mapa: religar devolve
// o que estava.
func (s *Servidor) desligarMaquina(ctx context.Context, contaID uuid.UUID) (gen.DisableIntegrationResponseObject, error) {
	if _, err := s.q().DesativarIntegracaoV1(ctx, dbv1.DesativarIntegracaoV1Params{AccountID: contaID, Integracao: slugMaquina}); err != nil {
		return nil, transport.Interno(err)
	}
	s.publicarIntegracao(ctx, contaID)
	return gen.DisableIntegration204Response{}, nil
}

// exigirMaquinaLigada: o painel e o mapa são da conta que ligou a Máquina.
func (s *Servidor) exigirMaquinaLigada(ctx context.Context, contaID uuid.UUID) error {
	ligada, err := s.q().IntegracaoAtivaV1(ctx, dbv1.IntegracaoAtivaV1Params{AccountID: contaID, Integracao: slugMaquina})
	if err != nil {
		return transport.Interno(err)
	}
	if !ligada {
		return transport.Conflict("sales_machine_not_enabled",
			"Adicione a Máquina de Vendas nesta conta, em Integrações, para ver o funil.")
	}
	return nil
}

// ---------------------------------------------------------------- o mapa

// GetSalesMachineConfig devolve o estado da Máquina e o papel de cada etapa.
func (s *Servidor) GetSalesMachineConfig(ctx context.Context, req gen.GetSalesMachineConfigRequestObject) (gen.GetSalesMachineConfigResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	var cfg gen.SalesMachineConfig
	err := postgres.InTenantTx(ctx, s.pool, req.AccountID, func(tx pgx.Tx) error {
		var err error
		cfg, err = configDaMaquina(ctx, dbv1.New(tx), req.AccountID)
		return err
	})
	if err != nil {
		return nil, transport.Interno(err)
	}
	return gen.GetSalesMachineConfig200JSONResponse(cfg), nil
}

// SetSalesMachineStageMap troca o mapa inteiro. Só admin: o mapa decide o que
// o painel chama de venda.
func (s *Servidor) SetSalesMachineStageMap(ctx context.Context, req gen.SetSalesMachineStageMapRequestObject) (gen.SetSalesMachineStageMapResponseObject, error) {
	if _, err := s.exigirAdminDaConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	if err := s.exigirMaquinaLigada(ctx, req.AccountID); err != nil {
		return nil, err
	}
	if req.Body == nil {
		return nil, transport.BadRequest("Envie o papel de cada etapa.")
	}

	etapas, err := s.q().ListarEtapasDaMaquinaV1(ctx, req.AccountID)
	if err != nil {
		return nil, transport.Interno(err)
	}
	daConta := make(map[uuid.UUID]dbv1.ListarEtapasDaMaquinaV1Row, len(etapas))
	for _, e := range etapas {
		daConta[e.StageID] = e
	}
	novo := map[uuid.UUID]gen.SalesMachineRole{}
	for _, item := range req.Body.StageMap {
		if _, ok := daConta[item.StageID]; !ok {
			return nil, transport.NotFound("Uma das etapas não existe nesta conta. Recarregue a página e tente de novo.")
		}
		if !item.Role.Valid() {
			return nil, transport.Invalido(map[string]string{"role": "Escolha um papel da lista para cada etapa."})
		}
		novo[item.StageID] = item.Role
	}

	papeis := make([]papelDaEtapa, 0, len(etapas))
	for _, e := range etapas {
		p := papelDaEtapa{funil: e.Funil, funilID: e.PipelineID}
		if r, ok := novo[e.StageID]; ok {
			p.papel = string(r)
		}
		papeis = append(papeis, p)
	}
	if sem := funisSemGanho(papeis); len(sem) > 0 {
		return nil, &transport.ErroAPI{
			Status: http.StatusUnprocessableEntity, Code: "won_stage_missing",
			Msg: "Escolha a etapa em que o negócio é dado como ganho no funil " + sem[0] + ".",
		}
	}

	var cfg gen.SalesMachineConfig
	err = postgres.InTenantTx(ctx, s.pool, req.AccountID, func(tx pgx.Tx) error {
		q := dbv1.New(tx)
		if err := q.LimparMapaDaMaquinaV1(ctx, req.AccountID); err != nil {
			return err
		}
		for etapa, papel := range novo {
			if err := q.GravarPapelDaEtapaV1(ctx, dbv1.GravarPapelDaEtapaV1Params{
				AccountID: req.AccountID, StageID: etapa, Papel: string(papel),
			}); err != nil {
				return err
			}
		}
		cfg, err = configDaMaquina(ctx, q, req.AccountID)
		return err
	})
	if err != nil {
		return nil, transport.Interno(err)
	}
	return gen.SetSalesMachineStageMap200JSONResponse(cfg), nil
}

type papelDaEtapa struct {
	funil   string
	funilID uuid.UUID
	papel   string
}

// funisSemGanho são os funis que têm papel em alguma etapa mas nenhuma etapa
// de ganho: o funil deles nunca fecha, e a conversão sairia zero sem motivo
// aparente.
func funisSemGanho(papeis []papelDaEtapa) []string {
	mapeado := map[uuid.UUID]bool{}
	ganho := map[uuid.UUID]bool{}
	var ordem []uuid.UUID
	nomes := map[uuid.UUID]string{}
	for _, p := range papeis {
		if _, visto := nomes[p.funilID]; !visto {
			ordem = append(ordem, p.funilID)
			nomes[p.funilID] = p.funil
		}
		if p.papel != "" && p.papel != "ignorar" {
			mapeado[p.funilID] = true
		}
		if p.papel == "ganho" {
			ganho[p.funilID] = true
		}
	}
	sem := []string{}
	for _, f := range ordem {
		if mapeado[f] && !ganho[f] {
			sem = append(sem, nomes[f])
		}
	}
	return sem
}

func configDaMaquina(ctx context.Context, q *dbv1.Queries, contaID uuid.UUID) (gen.SalesMachineConfig, error) {
	ligada, err := q.IntegracaoAtivaV1(ctx, dbv1.IntegracaoAtivaV1Params{AccountID: contaID, Integracao: slugMaquina})
	if err != nil {
		return gen.SalesMachineConfig{}, err
	}
	etapas, err := q.ListarEtapasDaMaquinaV1(ctx, contaID)
	if err != nil {
		return gen.SalesMachineConfig{}, err
	}
	cfg := gen.SalesMachineConfig{Enabled: ligada, StageMap: make([]gen.SalesMachineStage, 0, len(etapas))}
	papeis := make([]papelDaEtapa, 0, len(etapas))
	for _, e := range etapas {
		st := gen.SalesMachineStage{
			PipelineID: e.PipelineID, Pipeline: e.Funil, StageID: e.StageID, Stage: e.Etapa,
			Suggested: e.Sugerido != nil && *e.Sugerido,
		}
		p := papelDaEtapa{funil: e.Funil, funilID: e.PipelineID}
		if e.Papel != nil {
			r := gen.SalesMachineRole(*e.Papel)
			st.Role = &r
			p.papel = *e.Papel
		} else {
			cfg.UnmappedStages++
		}
		cfg.StageMap = append(cfg.StageMap, st)
		papeis = append(papeis, p)
	}
	cfg.PipelinesWithoutWon = funisSemGanho(papeis)
	if em, err := q.InicioDaMedicaoV1(ctx, contaID); err == nil {
		cfg.MeasuringSince = &em.Time
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return gen.SalesMachineConfig{}, err
	}
	return cfg, nil
}

// ---------------------------------------------------------------- o painel

// GetSalesMachineMetrics monta os números do painel no período.
func (s *Servidor) GetSalesMachineMetrics(ctx context.Context, req gen.GetSalesMachineMetricsRequestObject) (gen.GetSalesMachineMetricsResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	if err := s.exigirMaquinaLigada(ctx, req.AccountID); err != nil {
		return nil, err
	}

	loc := s.fusoDoPainel(ctx, req.AccountID)
	p := req.Params
	agora := time.Now().In(loc)
	ate := time.Date(agora.Year(), agora.Month(), agora.Day(), 0, 0, 0, 0, time.UTC)
	if p.To != nil {
		ate = p.To.Time
	}
	de := ate.AddDate(0, 0, -(periodoPadraoDaMaquina - 1))
	if p.From != nil {
		de = p.From.Time
	}
	if de.After(ate) {
		return nil, transport.BadRequest("O início do período vem depois do fim. Escolha as datas de novo.")
	}
	if ate.Sub(de) > periodoMaximoDaMaquina*24*time.Hour {
		return nil, transport.BadRequest("Escolha um período de até um ano.")
	}
	comeco, _ := diaNoFuso(de, loc)
	_, fim := diaNoFuso(ate, loc)

	canal := ""
	if p.Channel != nil {
		if !p.Channel.Valid() {
			return nil, transport.BadRequest("Esse canal não existe. Escolha um canal da lista.")
		}
		canal = string(*p.Channel)
	}
	funil := uuid.Nil
	if p.PipelineID != nil {
		if _, err := s.q().BuscarFunilV1(ctx, dbv1.BuscarFunilV1Params{ID: *p.PipelineID, AccountID: req.AccountID}); err != nil {
			return nil, transport.NotFound("Esse funil não existe nesta conta.")
		}
		funil = *p.PipelineID
	}

	desde := pgtype.Timestamptz{Time: comeco, Valid: true}
	ateFim := pgtype.Timestamptz{Time: fim, Valid: true}
	var (
		f   dbv1.FunilDaMaquinaV1Row
		g   dbv1.GanhosDaMaquinaV1Row
		r   dbv1.PrimeiraRespostaDaMaquinaV1Row
		cfg gen.SalesMachineConfig
	)
	err := postgres.InTenantTx(ctx, s.pool, req.AccountID, func(tx pgx.Tx) error {
		q := dbv1.New(tx)
		var err error
		if f, err = q.FunilDaMaquinaV1(ctx, dbv1.FunilDaMaquinaV1Params{
			AccountID: req.AccountID, De: desde, Ate: ateFim, Canal: canal, Funil: funil,
		}); err != nil {
			return err
		}
		if g, err = q.GanhosDaMaquinaV1(ctx, dbv1.GanhosDaMaquinaV1Params{
			AccountID: req.AccountID, De: desde, Ate: ateFim, Canal: canal, Funil: funil,
		}); err != nil {
			return err
		}
		if r, err = q.PrimeiraRespostaDaMaquinaV1(ctx, dbv1.PrimeiraRespostaDaMaquinaV1Params{
			AccountID: req.AccountID, De: desde, Ate: ateFim, Canal: canal, Funil: funil,
		}); err != nil {
			return err
		}
		cfg, err = configDaMaquina(ctx, q, req.AccountID)
		return err
	})
	if err != nil {
		return nil, transport.Interno(err)
	}

	m := gen.SalesMachineMetrics{
		Funnel:         degrausDaCoorte(f),
		Lost:           int(f.Perdidos),
		Won:            ganhosDoPeriodo(g),
		FirstResponse:  primeiraResposta(r),
		UnmappedStages: cfg.UnmappedStages,
		MeasuringSince: cfg.MeasuringSince,
	}
	m.Period.From = openapi_types.Date{Time: de}
	m.Period.To = openapi_types.Date{Time: ate}
	m.Period.Timezone = loc.String()
	return gen.GetSalesMachineMetrics200JSONResponse(m), nil
}

// degrausDaCoorte monta o funil do painel na ordem dele. Perdido e ignorar
// ficam fora: perdido é contado à parte, ignorar não conta. Os papéis são os
// valores do contrato: as constantes geradas mudam de nome quando outro enum
// colide.
func degrausDaCoorte(f dbv1.FunilDaMaquinaV1Row) []gen.SalesMachineFunnelStep {
	degraus := []struct {
		papel      gen.SalesMachineRole
		alcancados int32
	}{
		{"novo", f.Novos}, {"em_conversa", f.EmConversa}, {"qualificado", f.Qualificados},
		{"proposta", f.Propostas}, {"ganho", f.Ganhos},
	}
	out := make([]gen.SalesMachineFunnelStep, 0, len(degraus))
	var anterior int32
	for i, d := range degraus {
		passo := gen.SalesMachineFunnelStep{Role: d.papel, Reached: int(d.alcancados), RateFromTotal: fracao(d.alcancados, f.Novos)}
		if i > 0 && anterior > 0 {
			taxa := fracao(d.alcancados, anterior)
			passo.RateFromPrevious = &taxa
		}
		out = append(out, passo)
		anterior = d.alcancados
	}
	return out
}

func ganhosDoPeriodo(g dbv1.GanhosDaMaquinaV1Row) gen.SalesMachineWon {
	w := gen.SalesMachineWon{Count: int(g.Ganhos), ValueCents: g.ValorCentavos, WithoutValue: int(g.SemValor)}
	if g.Ganhos > 0 {
		dias := float32(g.MedianaSegundosAteGanhar / 86400)
		w.MedianDaysToWin = &dias
	}
	return w
}

func primeiraResposta(r dbv1.PrimeiraRespostaDaMaquinaV1Row) gen.SalesMachineFirstResponse {
	out := gen.SalesMachineFirstResponse{Conversations: int(r.Conversas), Unanswered: int(r.SemResposta)}
	if r.Conversas > 0 {
		mediana, p90, em5 := float32(r.MedianaSegundos), float32(r.P90Segundos), fracao(r.Em5Minutos, r.Conversas)
		out.MedianSeconds, out.P90Seconds, out.Within5MinRate = &mediana, &p90, &em5
	}
	out.By.Ai = respondente(r.PelaIa, r.MedianaIa)
	out.By.Team = respondente(r.PelaEquipe, r.MedianaEquipe)
	return out
}

func respondente(n int32, mediana float64) gen.SalesMachineResponder {
	out := gen.SalesMachineResponder{Count: int(n)}
	if n > 0 {
		m := float32(mediana)
		out.MedianSeconds = &m
	}
	return out
}

func fracao(parte, todo int32) float32 {
	if todo <= 0 {
		return 0
	}
	return float32(parte) / float32(todo)
}
