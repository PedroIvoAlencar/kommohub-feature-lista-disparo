package handlers

// Lacunas unitárias do módulo de automações: funções puras que decidem sem
// I/O. A camada é a mais baixa que reproduz cada pergunta — banco e provedor
// não entram aqui de propósito.

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/agenciabs7/kommohub/api/gen"
)

// gatilhoDoContrato decodifica um config de gatilho como ele chega do fio —
// o mesmo caminho do handler, sem montar a união na mão.
func gatilhoDoContrato(t *testing.T, corpo string) gen.TriggerConfig {
	t.Helper()
	var cfg gen.TriggerConfig
	if err := json.Unmarshal([]byte(corpo), &cfg); err != nil {
		t.Fatalf("montando o gatilho: %v", err)
	}
	return cfg
}

func TestValidarGatilhoRecusaPrazoInvalido(t *testing.T) {
	casos := []struct {
		nome  string
		tipo  gen.TriggerType
		cfg   string
		quero string // trecho da mensagem de erro; vazio = aceito
	}{
		{"sem_resposta com espera zero", gen.TriggerTypeSemResposta,
			`{"trigger_type":"sem_resposta","espera":{"valor":0,"unidade":"hora"}}`, "pelo menos 1"},
		{"sem_resposta com espera mínima", gen.TriggerTypeSemResposta,
			`{"trigger_type":"sem_resposta","espera":{"valor":1,"unidade":"hora"}}`, ""},
		{"periodico abaixo do tick", gen.TriggerTypePeriodico,
			`{"trigger_type":"periodico","intervalo":{"valor":4,"unidade":"minuto"}}`, "5 minutos"},
		{"periodico no mínimo", gen.TriggerTypePeriodico,
			`{"trigger_type":"periodico","intervalo":{"valor":5,"unidade":"minuto"}}`, ""},
		// A conversão de unidade é parte da validação: 1 hora só é aceitável
		// porque a comparação acontece em minutos.
		{"periodico escrito em horas", gen.TriggerTypePeriodico,
			`{"trigger_type":"periodico","intervalo":{"valor":1,"unidade":"hora"}}`, ""},
		{"agendado sem deslocamento", gen.TriggerTypeAgendado,
			`{"trigger_type":"agendado","deslocamento":{"valor":0,"unidade":"dia"}}`, "antes ou depois da âncora"},
		// Negativo é ANTES da âncora — o contrato documenta o sinal, e recusá-lo
		// mataria "lembrar 1 dia antes da visita".
		{"agendado antes da âncora", gen.TriggerTypeAgendado,
			`{"trigger_type":"agendado","deslocamento":{"valor":-1,"unidade":"dia"}}`, ""},
		{"gatilho de evento passa sem prazo", gen.TriggerTypeMensagemRecebida,
			`{"trigger_type":"mensagem_recebida"}`, ""},
		{"gatilho desconhecido", gen.TriggerType("virar_cambalhota"),
			`{"trigger_type":"virar_cambalhota"}`, "Gatilho desconhecido"},
	}
	for _, c := range casos {
		t.Run(c.nome, func(t *testing.T) {
			err := validarGatilho(c.tipo, gatilhoDoContrato(t, c.cfg))
			if c.quero == "" {
				if err != nil {
					t.Fatalf("recusou um gatilho válido: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), c.quero) {
				t.Fatalf("erro = %v, queria mensagem citando %q — o texto é o que o operador lê", err, c.quero)
			}
		})
	}
}

// TestGatilhoParaTextoEspelhaOsCamposDaV1: o trigger_desc gravado tem DOIS
// leitores — o tick da v2 lê a duração, o acervo da v1 só conhece hours,
// interval_minutes e offset_minutes. Perder o espelho quebra o leitor antigo
// em silêncio.
func TestGatilhoParaTextoEspelhaOsCamposDaV1(t *testing.T) {
	casos := []struct {
		nome  string
		cfg   string
		quero string
	}{
		{"espera vira hours", `{"trigger_type":"sem_resposta","espera":{"valor":3,"unidade":"dia"}}`, `"hours":72`},
		{"intervalo vira interval_minutes", `{"trigger_type":"periodico","intervalo":{"valor":2,"unidade":"hora"}}`, `"interval_minutes":120`},
		{"deslocamento vira offset_minutes com sinal", `{"trigger_type":"agendado","deslocamento":{"valor":-2,"unidade":"hora"}}`, `"offset_minutes":-120`},
		// Regra antiga editada sem mexer no prazo: só o campo legado existe e
		// ele passa intacto — reescrevê-lo do nada apagaria o prazo da regra.
		{"config sem duração passa intacto", `{"trigger_type":"sem_resposta","hours":24}`, `"hours":24`},
	}
	for _, c := range casos {
		t.Run(c.nome, func(t *testing.T) {
			texto := gatilhoParaTexto(gatilhoDoContrato(t, c.cfg))
			if !strings.Contains(texto, c.quero) {
				t.Fatalf("trigger_desc = %s, queria conter %s", texto, c.quero)
			}
		})
	}
}

// TestGatilhoParaTextoNaoTrocaOTipo: o lead_aguardando_equipe também tem
// `espera`, e a união aceita qualquer JSON como sem_resposta. Em 20/10 a
// primeira regra da Sonhar foi gravada como sem_resposta com hours=1 — e o tick
// pula regra cujo trigger_desc diz outro tipo, então ela nunca dispararia.
func TestGatilhoParaTextoNaoTrocaOTipo(t *testing.T) {
	texto := gatilhoParaTexto(gatilhoDoContrato(t,
		`{"trigger_type":"lead_aguardando_equipe","espera":{"valor":13,"unidade":"minuto"}}`))
	var cfg cfgGatilhoTick
	if err := json.Unmarshal([]byte(texto), &cfg); err != nil {
		t.Fatalf("trigger_desc ilegível: %s", texto)
	}
	if cfg.TriggerType != string(gen.TriggerTypeLeadAguardandoEquipe) {
		t.Fatalf("trigger_desc = %s, o tipo virou %q", texto, cfg.TriggerType)
	}
	if strings.Contains(texto, `"hours"`) {
		t.Fatalf("trigger_desc = %s, ganhou o hours do sem_resposta", texto)
	}
}

// TestCondicoesDaRegraTraduzOOperadorDaV1: o acervo da v1 grava "op"; o
// contrato fala "operator". Regra já convertida manda no que ela diz.
func TestCondicoesDaRegraTraduzOOperadorDaV1(t *testing.T) {
	conds := condicoesDaRegra([]byte(`[{"field":"mensagem","op":"contains","value":"orçamento"}]`))
	if len(conds) != 1 || conds[0].Operator != gen.Contains {
		t.Fatalf("conds = %+v, queria o op da v1 traduzido para contains", conds)
	}
	conds = condicoesDaRegra([]byte(`[{"field":"mensagem","op":"eq","operator":"ne","value":"x"}]`))
	if len(conds) != 1 || conds[0].Operator != gen.Ne {
		t.Fatalf("conds = %+v — \"operator\" presente tem que vencer o \"op\" antigo", conds)
	}
	if condicoesDaRegra([]byte(`{quebrado`)) != nil {
		t.Error("JSON quebrado tem que virar nil, não pânico nem condição fantasma")
	}
	if condicoesDaRegra(nil) != nil {
		t.Error("sem bytes, sem condições")
	}
}

func TestAcoesDaRegraNaoInventaAcao(t *testing.T) {
	acoes := acoesDaRegra([]byte(`[{"type":"enviar_mensagem","text":"oi"}]`))
	if len(acoes) != 1 {
		t.Fatalf("acoes = %+v, queria 1", acoes)
	}
	if tipo, err := acoes[0].Discriminator(); err != nil || tipo != string(gen.ActionTypeEnviarMensagem) {
		t.Fatalf("discriminador = %q (err %v), queria enviar_mensagem", tipo, err)
	}
	if acoesDaRegra([]byte(`{quebrado`)) != nil || acoesDaRegra(nil) != nil {
		t.Error("bytes inválidos têm que virar nil — ação fantasma executa de verdade")
	}
}

// TestComparaTextoRespeitaCaseSensitive cobre o ramo que NUNCA tinha sido
// exercitado: case_sensitive=true. O padrão dobra para minúsculas porque o
// cliente escreve "Orçamento" e a mensagem chega "orçamento".
func TestComparaTextoRespeitaCaseSensitive(t *testing.T) {
	cond := func(bruto string) gen.AutomationCondition {
		t.Helper()
		cs := condicoesDaRegra([]byte("[" + bruto + "]"))
		if len(cs) != 1 {
			t.Fatalf("condição não decodificou: %s", bruto)
		}
		return cs[0]
	}
	casos := []struct {
		nome  string
		atual string
		cond  string
		quero bool
	}{
		{"eq ignora caixa por padrão", "orçamento",
			`{"field":"mensagem","operator":"eq","value":"Orçamento"}`, true},
		{"eq sensível distingue", "orçamento",
			`{"field":"mensagem","operator":"eq","value":"Orçamento","case_sensitive":true}`, false},
		{"contains sensível acha a caixa exata", "Quero um Orçamento",
			`{"field":"mensagem","operator":"contains","value":"Orçamento","case_sensitive":true}`, true},
		{"contains sensível recusa a caixa errada", "Quero um Orçamento",
			`{"field":"mensagem","operator":"contains","value":"orçamento","case_sensitive":true}`, false},
		{"ne compara dobrado", "OI", `{"field":"mensagem","operator":"ne","value":"oi"}`, false},
		// gte/lte não fazem sentido em texto: regra malformada NÃO dispara —
		// disparar por engano é mensagem automática para o lead errado.
		{"operador numérico em texto não dispara", "10",
			`{"field":"mensagem","operator":"gte","value":"5"}`, false},
	}
	for _, c := range casos {
		t.Run(c.nome, func(t *testing.T) {
			if got := comparaTexto(c.atual, cond(c.cond)); got != c.quero {
				t.Fatalf("comparaTexto(%q, %s) = %v, queria %v", c.atual, c.cond, got, c.quero)
			}
		})
	}
}

// TestRegraTemAcaoDeMensagem: é a guarda que decide se o cooldown de fala
// automática se aplica — errar para um lado silencia regra legítima, para o
// outro solta rajada no lead.
func TestRegraTemAcaoDeMensagem(t *testing.T) {
	fala := func(bruto string) bool {
		t.Helper()
		return regraTemAcaoDeMensagem(acoesDaRegra([]byte(bruto)))
	}
	if !fala(`[{"type":"toggle_agente","enabled":true},{"type":"enviar_mensagem","text":"oi"}]`) {
		t.Error("enviar_mensagem no meio das ações é fala com o lead")
	}
	if !fala(`[{"type":"enviar_mensagem_ia","instrucao":"cumprimente"}]`) {
		t.Error("a variante IA também fala com o lead")
	}
	if fala(`[{"type":"toggle_agente","enabled":false},{"type":"notificar_equipe","channel":"in_app"}]`) {
		t.Error("notificar a EQUIPE não é falar com o lead — não pode armar o cooldown")
	}
	if fala(`[]`) || fala(``) {
		t.Error("sem ações, sem fala")
	}
}

// TestUsaResumoEResponsavelSoPagamQuemPergunta: as duas guardas decidem se a
// avaliação paga uma ida ao CRM/banco. Falso positivo é custo em todo tick;
// falso negativo é condição que nunca casa.
func TestUsaResumoEResponsavelSoPagamQuemPergunta(t *testing.T) {
	de := func(bruto string) []gen.AutomationCondition { return condicoesDaRegra([]byte(bruto)) }

	comResponsavel := de(`[{"field":"mensagem","operator":"contains","value":"oi"},{"field":"responsavel","operator":"eq","value":"7"}]`)
	if !usaResponsavel(comResponsavel) {
		t.Error("condição de responsável presente e a guarda disse que não")
	}
	if usaResumo(comResponsavel) {
		t.Error("ninguém perguntou pelo resumo e a guarda mandaria ler")
	}

	comResumo := de(`[{"field":"resumo_intencao","operator":"contains","value":"comprar"}]`)
	if !usaResumo(comResumo) {
		t.Error("condição de resumo presente e a guarda disse que não")
	}
	if usaResponsavel(comResumo) {
		t.Error("ninguém perguntou pelo responsável e a guarda mandaria ler o card")
	}

	if usaResumo(nil) || usaResponsavel(nil) {
		t.Error("sem condições, nenhuma leitura extra")
	}
}

// TestRegraNaoPodeRepetir é a guarda do freio de rajada — e a fronteira entre
// ela e regraTemAcaoDeMensagem é o que impede um alerta interno de calar a
// conversa do lead.
func TestRegraNaoPodeRepetir(t *testing.T) {
	freia := func(bruto string) bool {
		t.Helper()
		return regraNaoPodeRepetir(acoesDaRegra([]byte(bruto)))
	}
	if !freia(`[{"type":"enviar_mensagem","text":"oi"}]`) {
		t.Error("falar com o lead precisa de freio")
	}
	if !freia(`[{"type":"enviar_mensagem_ia","instrucao":"cumprimente"}]`) {
		t.Error("a variante IA também")
	}
	if !freia(`[{"type":"toggle_agente","enabled":false},{"type":"notificar_equipe","channel":"whatsapp","phone":"8399","message":"venda"}]`) {
		t.Error("avisar a equipe precisa de freio — alerta repetido vira alerta ignorado")
	}
	// Ação que só mexe no estado interno não precisa de freio: religar a IA
	// duas vezes é idempotente e invisível para qualquer pessoa.
	if freia(`[{"type":"toggle_agente","enabled":true}]`) {
		t.Error("toggle_agente sozinho não tem efeito visível para ninguém")
	}
	if freia(`[]`) {
		t.Error("sem ações, sem freio")
	}
}
