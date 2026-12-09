package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/agenciabs7/kommohub/api/gen"
)

// A Máquina de Vendas lê o funil do histórico de etapa (029) e do papel que a
// conta deu a cada etapa (030). Estes testes semeiam um mês de leads com datas
// conhecidas e conferem cada número do painel contra a conta feita à mão: o
// erro que importa aqui é o número plausível e errado, que ninguém percebe.

// funilDaMaquina são dois funis do Kommo, com os status globais 142 e 143 em
// cada um. Devolve o id de cada etapa pelo nome (os nomes não se repetem).
func (s *suite) funilDaMaquina() (map[string]uuid.UUID, map[string]uuid.UUID) {
	s.T.Helper()
	funis := map[string]uuid.UUID{"Vendas": uuid.New(), "Pós-venda": uuid.New()}
	mustExec(s.T, s.DB, `INSERT INTO pipelines (id, account_id, external_id, name, sort) VALUES ($1,$2,77,'Vendas',0)`, funis["Vendas"], s.ContaID)
	mustExec(s.T, s.DB, `INSERT INTO pipelines (id, account_id, external_id, name, sort) VALUES ($1,$2,78,'Pós-venda',1)`, funis["Pós-venda"], s.ContaID)
	etapas := map[string]uuid.UUID{}
	semear := func(funil string, nomes []string, externos []int64) {
		for i, nome := range nomes {
			etapas[nome] = uuid.New()
			mustExec(s.T, s.DB, `INSERT INTO pipeline_stages (id, account_id, pipeline_id, external_id, name, sort) VALUES ($1,$2,$3,$4,$5,$6)`,
				etapas[nome], s.ContaID, funis[funil], externos[i], nome, int32(i*10))
		}
	}
	semear("Vendas", []string{"Novo lead", "Em atendimento", "Qualificado", "Proposta", "Ganho", "Perdido"},
		[]int64{1001, 1002, 1003, 1004, 142, 143})
	semear("Pós-venda", []string{"Entrega", "Fechado", "Cancelado"}, []int64{2001, 142, 143})
	return funis, etapas
}

func (s *suite) ligarMaquina() {
	s.T.Helper()
	if st, corpo := s.fazerJSON(http.MethodPost, s.contaPath("/integrations/maquinadevendas"), nil); st != http.StatusOK {
		s.T.Fatalf("ligar a Máquina = %d %s", st, corpo)
	}
}

func (s *suite) configDaMaquina() gen.SalesMachineConfig {
	s.T.Helper()
	st, corpo := s.fazerJSON(http.MethodGet, s.contaPath("/integrations/maquinadevendas/config"), nil)
	if st != http.StatusOK {
		s.T.Fatalf("config da Máquina = %d %s", st, corpo)
	}
	var cfg gen.SalesMachineConfig
	if err := json.Unmarshal(corpo, &cfg); err != nil {
		s.T.Fatal(err)
	}
	return cfg
}

// papeisDoMapa é o mapa como a tela mostra: etapa → papel ("" sem papel).
func papeisDoMapa(cfg gen.SalesMachineConfig) map[string]string {
	out := map[string]string{}
	for _, e := range cfg.StageMap {
		out[e.Stage] = ""
		if e.Role != nil {
			out[e.Stage] = string(*e.Role)
		}
	}
	return out
}

type papelPedido struct {
	Role    string    `json:"role"`
	StageID uuid.UUID `json:"stage_id"`
}

func (s *suite) gravarMapa(etapas map[string]uuid.UUID, papeis map[string]string) (int, []byte) {
	s.T.Helper()
	pedido := struct {
		StageMap []papelPedido `json:"stage_map"`
	}{StageMap: []papelPedido{}}
	for nome, papel := range papeis {
		pedido.StageMap = append(pedido.StageMap, papelPedido{Role: papel, StageID: etapas[nome]})
	}
	return s.fazerJSON(http.MethodPut, s.contaPath("/integrations/maquinadevendas/stage-map"), pedido)
}

func (s *suite) virarOperador() {
	s.T.Helper()
	mustExec(s.T, s.DB, `UPDATE account_members SET role='operator' WHERE account_id=$1 AND user_id=$2`, s.ContaID, s.UsuarioID)
}

func TestMaquinaDeVendas_LigarSugereOPapelDasEtapas_Aceitacao(t *testing.T) {
	s := novaSuite(t, comHTTP())
	_, etapas := s.funilDaMaquina()

	// O card é de toda instalação, sem serviço a configurar.
	st, corpo := s.fazerJSON(http.MethodGet, s.contaPath("/integrations"), nil)
	var catalogo []gen.Integration
	_ = json.Unmarshal(corpo, &catalogo)
	i := slices.IndexFunc(catalogo, func(i gen.Integration) bool { return i.Slug == "maquinadevendas" })
	if st != http.StatusOK || i < 0 || catalogo[i].Enabled || !catalogo[i].Available ||
		catalogo[i].Capabilities.SalesFunnel == nil || !*catalogo[i].Capabilities.SalesFunnel {
		t.Fatalf("catálogo = %d %s", st, corpo)
	}

	// Desligada: o painel e o mapa dizem onde ligar.
	if st, corpo := s.fazerJSON(http.MethodGet, s.contaPath("/sales-machine/metrics"), nil); st != http.StatusConflict ||
		!strings.Contains(string(corpo), "sales_machine_not_enabled") {
		t.Errorf("painel desligado = %d %s; queria 409", st, corpo)
	}
	if st, corpo := s.gravarMapa(etapas, map[string]string{"Ganho": "ganho"}); st != http.StatusConflict {
		t.Errorf("mapa desligado = %d %s; queria 409", st, corpo)
	}

	// Ligar é de admin: decide o que a conta chama de venda.
	s.virarOperador()
	if st, corpo := s.fazerJSON(http.MethodPost, s.contaPath("/integrations/maquinadevendas"), nil); st != http.StatusForbidden {
		t.Errorf("operador ligando = %d %s; queria 403", st, corpo)
	}
	mustExec(t, s.DB, `UPDATE account_members SET role='admin' WHERE account_id=$1 AND user_id=$2`, s.ContaID, s.UsuarioID)
	s.ligarMaquina()

	// O palpite: 142 e 143 em todo funil, e a primeira etapa de cada um.
	cfg := s.configDaMaquina()
	quer := map[string]string{
		"Novo lead": "novo", "Em atendimento": "", "Qualificado": "", "Proposta": "", "Ganho": "ganho", "Perdido": "perdido",
		"Entrega": "novo", "Fechado": "ganho", "Cancelado": "perdido",
	}
	if got := papeisDoMapa(cfg); !maps.Equal(got, quer) {
		t.Fatalf("palpite = %v; queria %v", got, quer)
	}
	if !cfg.Enabled || cfg.UnmappedStages != 3 || len(cfg.PipelinesWithoutWon) != 0 {
		t.Errorf("config = enabled %v, sem papel %d, sem ganho %v", cfg.Enabled, cfg.UnmappedStages, cfg.PipelinesWithoutWon)
	}
	for _, e := range cfg.StageMap {
		if (e.Role != nil) != e.Suggested {
			t.Errorf("etapa %q: papel %v, sugerido %v; o palpite tem de vir marcado", e.Stage, e.Role, e.Suggested)
		}
	}
	if cfg.StageMap[0].Stage != "Novo lead" || cfg.StageMap[6].Stage != "Entrega" {
		t.Errorf("o mapa devia vir na ordem do funil: %+v", cfg.StageMap)
	}

	// Desligar guarda o mapa; religar devolve o que estava, sem novo palpite.
	if st, corpo := s.gravarMapa(etapas, map[string]string{"Novo lead": "novo", "Ganho": "ganho"}); st != http.StatusOK {
		t.Fatalf("mapa = %d %s", st, corpo)
	}
	if st, corpo := s.fazerJSON(http.MethodDelete, s.contaPath("/integrations/maquinadevendas"), nil); st != http.StatusNoContent {
		t.Fatalf("desligar = %d %s", st, corpo)
	}
	if cfg := s.configDaMaquina(); cfg.Enabled {
		t.Error("desligada, a config devia dizer")
	}
	s.ligarMaquina()
	if got := papeisDoMapa(s.configDaMaquina()); got["Perdido"] != "" || got["Ganho"] != "ganho" {
		t.Errorf("religar refez o palpite por cima do mapa: %v", got)
	}
}

func TestMaquinaDeVendas_MapaDeEtapas_Aceitacao(t *testing.T) {
	s := novaSuite(t, comHTTP())
	ctx := context.Background()
	_, etapas := s.funilDaMaquina()
	s.ligarMaquina()

	// Funil com papel e sem ganho nunca fecha: a conversão sairia zero.
	// "ignorar" em tudo não é mapear o funil.
	st, corpo := s.gravarMapa(etapas, map[string]string{
		"Novo lead": "novo", "Em atendimento": "em_conversa", "Ganho": "ignorar",
		"Entrega": "ignorar", "Fechado": "ignorar", "Cancelado": "ignorar",
	})
	if st != http.StatusUnprocessableEntity || !strings.Contains(string(corpo), "won_stage_missing") || !strings.Contains(string(corpo), "funil Vendas") {
		t.Errorf("mapa sem ganho = %d %s; queria 422 apontando Vendas", st, corpo)
	}

	// Etapa de outra conta não entra no mapa desta.
	outra, funilAlheio, etapaAlheia := uuid.New(), uuid.New(), uuid.New()
	t.Cleanup(func() {
		_, _ = s.DB.Exec(ctx, `DELETE FROM pipeline_stages WHERE account_id=$1`, outra)
		_, _ = s.DB.Exec(ctx, `DELETE FROM pipelines WHERE account_id=$1`, outra)
		_, _ = s.DB.Exec(ctx, `DELETE FROM accounts WHERE id=$1`, outra)
	})
	mustExec(t, s.DB, `INSERT INTO accounts (id, name, subdomain) VALUES ($1,'Outra','')`, outra)
	mustExec(t, s.DB, `INSERT INTO pipelines (id, account_id, name) VALUES ($1,$2,'Alheio')`, funilAlheio, outra)
	mustExec(t, s.DB, `INSERT INTO pipeline_stages (id, account_id, pipeline_id, name) VALUES ($1,$2,$3,'Ganho alheio')`, etapaAlheia, outra, funilAlheio)
	etapas["Ganho alheio"] = etapaAlheia
	if st, corpo := s.gravarMapa(etapas, map[string]string{"Ganho": "ganho", "Ganho alheio": "ganho"}); st != http.StatusNotFound {
		t.Errorf("etapa de outra conta = %d %s; queria 404", st, corpo)
	}
	if n := contar(t, s.DB, `SELECT count(*) FROM maquina_etapas WHERE account_id=$1`, outra); n != 0 {
		t.Errorf("a outra conta ganhou %d papéis", n)
	}

	if st, corpo := s.gravarMapa(etapas, map[string]string{"Ganho": "fechou"}); st != http.StatusUnprocessableEntity ||
		!strings.Contains(string(corpo), "validation_failed") {
		t.Errorf("papel fora da lista = %d %s; queria 422", st, corpo)
	}

	// O mapa recusado não mexeu no palpite.
	if got := papeisDoMapa(s.configDaMaquina()); got["Perdido"] != "perdido" {
		t.Errorf("mapa recusado apagou o palpite: %v", got)
	}

	// O mapa inteiro troca o anterior, e o que a pessoa escolheu deixa de ser palpite.
	st, corpo = s.gravarMapa(etapas, map[string]string{
		"Novo lead": "novo", "Em atendimento": "em_conversa", "Qualificado": "qualificado", "Proposta": "proposta",
		"Ganho": "ganho", "Perdido": "perdido", "Entrega": "ignorar",
	})
	if st != http.StatusOK {
		t.Fatalf("mapa = %d %s", st, corpo)
	}
	var cfg gen.SalesMachineConfig
	_ = json.Unmarshal(corpo, &cfg)
	if got := papeisDoMapa(cfg); got["Fechado"] != "" || got["Proposta"] != "proposta" || got["Entrega"] != "ignorar" {
		t.Errorf("mapa gravado = %v", got)
	}
	if cfg.UnmappedStages != 2 || slices.ContainsFunc(cfg.StageMap, func(e gen.SalesMachineStage) bool { return e.Suggested }) {
		t.Errorf("config = sem papel %d, mapa %+v; queria 2 sem papel e nada sugerido", cfg.UnmappedStages, cfg.StageMap)
	}

	// Ver o mapa é de qualquer membro; mudar é de admin.
	s.virarOperador()
	if cfg := s.configDaMaquina(); len(cfg.StageMap) != 9 {
		t.Errorf("operador vendo o mapa: %d etapas", len(cfg.StageMap))
	}
	if st, corpo := s.gravarMapa(etapas, map[string]string{"Ganho": "ganho"}); st != http.StatusForbidden {
		t.Errorf("operador mudando o mapa = %d %s; queria 403", st, corpo)
	}
}

// quando é um instante no fuso padrão do painel, em 2026.
func quando(t *testing.T, mes time.Month, dia, hora, minuto, segundo int) time.Time {
	t.Helper()
	loc, err := time.LoadLocation(fusoPadraoDoPainel)
	if err != nil {
		t.Fatal(err)
	}
	return time.Date(2026, mes, dia, hora, minuto, segundo, 0, loc)
}

type leadDaMaquina struct {
	nome, funil, etapa, canal string
	criado                    time.Time
	valor                     *int64
	// caminho é por onde passou, com a hora de cada entrada.
	caminho []passagem
	// mensagens: direção, autor e hora.
	mensagens []mensagemDaMaquina
}

type passagem struct {
	etapa string
	em    time.Time
}

type mensagemDaMaquina struct {
	direcao, autor string
	em             time.Time
}

// semearLeads grava os leads e troca o histórico que o trigger escreveu (com o
// relógio de agora) pelo caminho de cada um, com as datas do cenário.
func (s *suite) semearLeads(etapas map[string]uuid.UUID, leads []leadDaMaquina) map[string]uuid.UUID {
	s.T.Helper()
	ids := map[string]uuid.UUID{}
	for i, l := range leads {
		id := uuid.New()
		ids[l.nome] = id
		canal := l.canal
		if canal == "" {
			canal = "whatsapp"
		}
		mustExec(s.T, s.DB, `INSERT INTO conversations (id, account_id, name, phone, funnel, stage, canal, created_at, valor_centavos)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)`,
			id, s.ContaID, l.nome, fmt.Sprintf("5583900%05d", i), l.funil, l.etapa, canal, l.criado, l.valor)
	}
	mustExec(s.T, s.DB, `DELETE FROM movimentos_de_etapa WHERE account_id=$1`, s.ContaID)
	for _, l := range leads {
		for _, p := range l.caminho {
			mustExec(s.T, s.DB, `INSERT INTO movimentos_de_etapa (account_id, conversation_id, etapa_para, etapa_para_id, origem, em)
				VALUES ($1,$2,$3,$4,'kommo',$5)`, s.ContaID, ids[l.nome], p.etapa, etapas[p.etapa], p.em)
		}
		for _, m := range l.mensagens {
			mustExec(s.T, s.DB, `INSERT INTO messages (account_id, conversation_id, direction, author, body, created_at)
				VALUES ($1,$2,$3,$4,'oi',$5)`, s.ContaID, ids[l.nome], m.direcao, m.autor, m.em)
		}
	}
	return ids
}

func (s *suite) painelDaMaquina(consulta string) gen.SalesMachineMetrics {
	s.T.Helper()
	st, corpo := s.fazerJSON(http.MethodGet, s.contaPath("/sales-machine/metrics"+consulta), nil)
	if st != http.StatusOK {
		s.T.Fatalf("painel %s = %d %s", consulta, st, corpo)
	}
	var m gen.SalesMachineMetrics
	if err := json.Unmarshal(corpo, &m); err != nil {
		s.T.Fatal(err)
	}
	return m
}

func perto(t *testing.T, nome string, got *float32, quer, tolerancia float64) {
	t.Helper()
	if got == nil {
		t.Errorf("%s ausente; queria %v", nome, quer)
		return
	}
	if math.Abs(float64(*got)-quer) > tolerancia {
		t.Errorf("%s = %v; queria %v", nome, *got, quer)
	}
}

func alcancados(m gen.SalesMachineMetrics) []int {
	out := make([]int, 0, len(m.Funnel))
	for _, d := range m.Funnel {
		out = append(out, d.Reached)
	}
	return out
}

func TestMaquinaDeVendas_PainelDoPeriodo_Aceitacao(t *testing.T) {
	s := novaSuite(t, comHTTP())
	funis, etapas := s.funilDaMaquina()
	s.ligarMaquina()
	if st, corpo := s.gravarMapa(etapas, map[string]string{
		"Novo lead": "novo", "Em atendimento": "em_conversa", "Qualificado": "qualificado", "Proposta": "proposta",
		"Ganho": "ganho", "Perdido": "perdido", "Entrega": "novo", "Fechado": "ganho",
	}); st != http.StatusOK {
		t.Fatalf("mapa = %d %s", st, corpo)
	}

	set := func(dia, hora, minuto, segundo int) time.Time {
		return quando(t, time.September, dia, hora, minuto, segundo)
	}
	valor := func(v int64) *int64 { return &v }
	in := func(em time.Time) mensagemDaMaquina { return mensagemDaMaquina{"in", "lead", em} }
	out := func(autor string, em time.Time) mensagemDaMaquina { return mensagemDaMaquina{"out", autor, em} }

	s.semearLeads(etapas, []leadDaMaquina{
		// Ana fez o funil inteiro: ganhou em 10 dias, R$ 1.500, a IA respondeu em 30 s.
		{nome: "Ana", funil: "Vendas", etapa: "Ganho", criado: set(2, 10, 0, 0), valor: valor(150000),
			caminho:   []passagem{{"Novo lead", set(2, 10, 0, 0)}, {"Em atendimento", set(2, 11, 0, 0)}, {"Qualificado", set(3, 10, 0, 0)}, {"Proposta", set(5, 10, 0, 0)}, {"Ganho", set(12, 10, 0, 0)}},
			mensagens: []mensagemDaMaquina{in(set(2, 10, 0, 0)), out("system", set(2, 10, 0, 10)), out("ai", set(2, 10, 0, 30))}},
		// Beto pulou a proposta: ganhar conta como ter passado por ela. Sem valor.
		{nome: "Beto", funil: "Vendas", etapa: "Ganho", criado: set(3, 10, 0, 0),
			caminho:   []passagem{{"Novo lead", set(3, 10, 0, 0)}, {"Em atendimento", set(3, 11, 0, 0)}, {"Qualificado", set(4, 10, 0, 0)}, {"Ganho", set(7, 10, 0, 0)}},
			mensagens: []mensagemDaMaquina{in(set(3, 10, 0, 0)), out("human", set(3, 10, 4, 0))}},
		// Caio conversou e foi perdido; a equipe levou 20 min.
		{nome: "Caio", funil: "Vendas", etapa: "Perdido", criado: set(4, 10, 0, 0),
			caminho:   []passagem{{"Novo lead", set(4, 10, 0, 0)}, {"Em atendimento", set(4, 11, 0, 0)}, {"Perdido", set(5, 10, 0, 0)}},
			mensagens: []mensagemDaMaquina{in(set(4, 10, 0, 0)), out("human", set(4, 10, 20, 0))}},
		// Duda escreveu e ninguém respondeu: espera até o fim do período.
		{nome: "Duda", funil: "Vendas", etapa: "Novo lead", criado: set(5, 10, 0, 0),
			caminho:   []passagem{{"Novo lead", set(5, 10, 0, 0)}},
			mensagens: []mensagemDaMaquina{in(set(5, 10, 0, 0))}},
		// Edu está em Qualificado sem histórico (anterior à 029): conta onde está.
		// Quem falou primeiro fomos nós, então não entra na primeira resposta.
		{nome: "Edu", funil: "Vendas", etapa: "Qualificado", criado: set(6, 10, 0, 0),
			mensagens: []mensagemDaMaquina{out("human", set(6, 10, 0, 0)), in(set(6, 10, 5, 0))}},
		// Gil veio pelo Instagram; a IA respondeu em 1 min.
		{nome: "Gil", funil: "Vendas", etapa: "Em atendimento", canal: "instagram", criado: set(8, 10, 0, 0),
			caminho:   []passagem{{"Novo lead", set(8, 10, 0, 0)}, {"Em atendimento", set(8, 10, 1, 0)}},
			mensagens: []mensagemDaMaquina{in(set(8, 10, 0, 0)), out("ai", set(8, 10, 1, 0))}},
		// Hugo está no outro funil.
		{nome: "Hugo", funil: "Pós-venda", etapa: "Entrega", criado: set(9, 10, 0, 0),
			caminho: []passagem{{"Entrega", set(9, 10, 0, 0)}}},
		// Juca chegou às 22h do dia 30 em São Paulo — 01/10 em UTC — e é de setembro.
		{nome: "Juca", funil: "Vendas", etapa: "Novo lead", criado: time.Date(2026, time.October, 1, 1, 0, 0, 0, time.UTC),
			caminho: []passagem{{"Novo lead", time.Date(2026, time.October, 1, 1, 0, 0, 0, time.UTC)}}},
		// Kika chegou às 23h do dia 31/08 em São Paulo — 01/09 em UTC — e é de agosto.
		{nome: "Kika", funil: "Vendas", etapa: "Em atendimento", criado: time.Date(2026, time.September, 1, 2, 0, 0, 0, time.UTC),
			caminho: []passagem{{"Novo lead", time.Date(2026, time.September, 1, 2, 0, 0, 0, time.UTC)}, {"Em atendimento", set(1, 9, 0, 0)}}},
		// Fábio é de agosto e ganhou em setembro: fora da coorte, dentro dos ganhos.
		{nome: "Fábio", funil: "Vendas", etapa: "Ganho", criado: quando(t, time.August, 20, 10, 0, 0), valor: valor(50000),
			caminho: []passagem{{"Novo lead", quando(t, time.August, 20, 10, 0, 0)}, {"Ganho", set(10, 10, 0, 0)}}},
		// Lia ganhou em agosto, voltou à proposta e ganhou de novo em setembro:
		// a venda é de agosto, não conta outra vez.
		{nome: "Lia", funil: "Vendas", etapa: "Ganho", criado: quando(t, time.July, 1, 10, 0, 0), valor: valor(990000),
			caminho: []passagem{{"Novo lead", quando(t, time.July, 1, 10, 0, 0)}, {"Ganho", quando(t, time.August, 15, 10, 0, 0)},
				{"Proposta", quando(t, time.August, 20, 10, 0, 0)}, {"Ganho", set(15, 10, 0, 0)}}},
	})

	setembro := "?from=2026-09-01&to=2026-09-30"
	m := s.painelDaMaquina(setembro)

	// A coorte: Ana, Beto, Caio, Duda, Edu, Gil, Hugo e Juca.
	if got, quer := alcancados(m), []int{8, 5, 3, 2, 2}; !slices.Equal(got, quer) {
		t.Errorf("funil = %v; queria %v", got, quer)
	}
	if m.Funnel[0].Role != "novo" || m.Funnel[4].Role != "ganho" || m.Funnel[0].RateFromPrevious != nil {
		t.Errorf("degraus = %+v", m.Funnel)
	}
	perto(t, "conversão até Ganho", &m.Funnel[4].RateFromTotal, 0.25, 1e-6)
	perto(t, "Qualificado sobre Em conversa", m.Funnel[2].RateFromPrevious, 0.6, 1e-6)
	perto(t, "Ganho sobre Proposta", m.Funnel[4].RateFromPrevious, 1, 1e-6)
	if m.Lost != 1 {
		t.Errorf("perdidos = %d; queria 1 (Caio)", m.Lost)
	}

	// Os ganhos: Ana (10 dias), Beto (4, sem valor) e Fábio (21). Lia não.
	if m.Won.Count != 3 || m.Won.ValueCents != 200000 || m.Won.WithoutValue != 1 {
		t.Errorf("ganhos = %+v; queria 3, R$ 2.000 e 1 sem valor", m.Won)
	}
	perto(t, "dias até ganhar", m.Won.MedianDaysToWin, 10, 1e-4)

	// A primeira resposta: Ana 30 s (IA), Gil 60 s (IA), Beto 240 s e Caio
	// 1200 s (equipe), Duda sem resposta desde 05/09 10h até o fim de 30/09.
	fr := m.FirstResponse
	if fr.Conversations != 5 || fr.Unanswered != 1 {
		t.Errorf("primeira resposta = %d conversas, %d sem resposta; queria 5 e 1", fr.Conversations, fr.Unanswered)
	}
	duda := quando(t, time.September, 30, 23, 59, 59).Add(999999 * time.Microsecond).Sub(set(5, 10, 0, 0)).Seconds()
	perto(t, "mediana", fr.MedianSeconds, 240, 1e-3)
	perto(t, "p90", fr.P90Seconds, 1200+0.6*(duda-1200), 1)
	perto(t, "em até 5 min", fr.Within5MinRate, 0.6, 1e-6)
	if fr.By.Ai.Count != 2 || fr.By.Team.Count != 2 {
		t.Errorf("por quem = IA %d, equipe %d; queria 2 e 2", fr.By.Ai.Count, fr.By.Team.Count)
	}
	perto(t, "mediana da IA", fr.By.Ai.MedianSeconds, 45, 1e-3)
	perto(t, "mediana da equipe", fr.By.Team.MedianSeconds, 720, 1e-3)

	if m.Period.Timezone != fusoPadraoDoPainel || m.Period.From.String() != "2026-09-01" || m.Period.To.String() != "2026-09-30" {
		t.Errorf("período = %+v", m.Period)
	}
	if m.UnmappedStages != 1 {
		t.Errorf("sem papel = %d; queria 1 (Cancelado)", m.UnmappedStages)
	}
	if m.MeasuringSince == nil || !m.MeasuringSince.Equal(quando(t, time.July, 1, 10, 0, 0)) {
		t.Errorf("medindo desde %v; queria o primeiro movimento, de Lia", m.MeasuringSince)
	}

	// Um funil: só quem está ou passou por ele.
	pos := s.painelDaMaquina(setembro + "&pipeline_id=" + funis["Pós-venda"].String())
	if got := alcancados(pos); !slices.Equal(got, []int{1, 0, 0, 0, 0}) || pos.Won.Count != 0 || pos.FirstResponse.Conversations != 0 {
		t.Errorf("Pós-venda = funil %v, ganhos %d, respostas %d; queria só Hugo", got, pos.Won.Count, pos.FirstResponse.Conversations)
	}
	if vendas := s.painelDaMaquina(setembro + "&pipeline_id=" + funis["Vendas"].String()); vendas.Won.Count != 3 || alcancados(vendas)[0] != 7 {
		t.Errorf("Vendas = funil %v, ganhos %d; queria 7 leads e 3 ganhos", alcancados(vendas), vendas.Won.Count)
	}

	// Um canal: só o Instagram de Gil.
	ig := s.painelDaMaquina(setembro + "&channel=instagram")
	if got := alcancados(ig); !slices.Equal(got, []int{1, 1, 0, 0, 0}) || ig.Won.Count != 0 ||
		ig.FirstResponse.Conversations != 1 || ig.FirstResponse.By.Ai.Count != 1 {
		t.Errorf("Instagram = funil %v, ganhos %d, respostas %+v", got, ig.Won.Count, ig.FirstResponse)
	}

	// Sem datas, os últimos 30 dias até hoje no fuso do painel.
	padrao := s.painelDaMaquina("")
	if dias := padrao.Period.To.Sub(padrao.Period.From.Time).Hours() / 24; dias != periodoPadraoDaMaquina-1 {
		t.Errorf("período padrão = %v a %v", padrao.Period.From, padrao.Period.To)
	}

	// Pedidos que não fazem sentido dizem por quê.
	for consulta, quer := range map[string]int{
		"?from=2026-09-30&to=2026-09-01":                                 http.StatusBadRequest,
		"?from=2025-01-01&to=2026-09-30":                                 http.StatusBadRequest,
		"?channel=fax":                                                   http.StatusBadRequest,
		"?pipeline_id=" + uuid.NewString():                               http.StatusNotFound,
		"?from=2026-09-01&to=2026-09-30&pipeline_id=" + uuid.NewString(): http.StatusNotFound,
	} {
		if st, corpo := s.fazerJSON(http.MethodGet, s.contaPath("/sales-machine/metrics"+consulta), nil); st != quer {
			t.Errorf("painel %s = %d %s; queria %d", consulta, st, corpo, quer)
		}
	}
}

func TestMaquinaDeVendas_PainelSemHistorico_Aceitacao(t *testing.T) {
	s := novaSuite(t, comHTTP())
	s.funilDaMaquina()
	s.ligarMaquina()

	// Conta sem nenhum lead: zeros, nada de divisão por zero, e o painel sabe
	// que ainda não começou a medir.
	m := s.painelDaMaquina("?from=2026-09-01&to=2026-09-30")
	if !slices.Equal(alcancados(m), []int{0, 0, 0, 0, 0}) || m.Won.Count != 0 || m.Won.MedianDaysToWin != nil ||
		m.FirstResponse.MedianSeconds != nil || m.MeasuringSince != nil {
		t.Errorf("painel vazio = %+v", m)
	}
	for _, d := range m.Funnel {
		if d.RateFromTotal != 0 || d.RateFromPrevious != nil {
			t.Errorf("degrau %s com taxa sem leads: %+v", d.Role, d)
		}
	}
}

func TestPonteDoKommoGuardaOValorDoNegocio_Aceitacao(t *testing.T) {
	s := novaSuite(t)
	ctx := context.Background()
	conv := uuid.New()
	mustExec(t, s.DB, `INSERT INTO conversations (id, account_id, name, phone, external_lead_id, funnel, stage)
		VALUES ($1,$2,'Lead do Valor','5583900007777',8230491,'','')`, conv, s.ContaID)
	valor := func() *int64 {
		t.Helper()
		var v *int64
		if err := s.DB.QueryRow(ctx, `SELECT valor_centavos FROM conversations WHERE id=$1`, conv).Scan(&v); err != nil {
			t.Fatal(err)
		}
		return v
	}

	// O Kommo manda o price em reais; o painel soma em centavos.
	if _, err := s.Srv.ProcessarEventoKommo(ctx, s.ContaID, gen.WebhookPayload{
		"leads[status][0][id]": "8230491", "leads[status][0][status_id]": "142", "leads[status][0][price]": "1500",
	}); err != nil {
		t.Fatal(err)
	}
	if v := valor(); v == nil || *v != 150000 {
		t.Fatalf("valor = %v; queria 150000", v)
	}

	// Evento sem price não apaga o valor; price zerado no CRM, sim.
	if _, err := s.Srv.ProcessarEventoKommo(ctx, s.ContaID, gen.WebhookPayload{"leads[status][0][id]": "8230491"}); err != nil {
		t.Fatal(err)
	}
	if v := valor(); v == nil || *v != 150000 {
		t.Errorf("evento sem price mexeu no valor: %v", v)
	}
	if _, err := s.Srv.ProcessarEventoKommo(ctx, s.ContaID, gen.WebhookPayload{
		"leads": map[string]any{"add": []any{map[string]any{"id": float64(8230491), "price": float64(0)}}},
	}); err != nil {
		t.Fatal(err)
	}
	if v := valor(); v == nil || *v != 0 {
		t.Errorf("price zerado = %v; queria 0", v)
	}
}
