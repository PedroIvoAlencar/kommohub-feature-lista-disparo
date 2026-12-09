package handlers

import (
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/agenciabs7/kommohub/api/gen"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
	"github.com/agenciabs7/kommohub/internal/domain/account"
)

// O motor de automação avalia uma regra contra o estado da conversa no instante
// do gatilho e, se as condições batem, executa as ações. Este arquivo tem a parte
// pura — a avaliação das condições. A execução das ações (que resolve o card mais
// antigo antes de tocar o Kommo) vem em automacao_acoes.go.

// contextoAutomacao é o retrato da conversa/lead quando o gatilho aconteceu. Os
// ids são LOCAIS (uuid do v2), como no contrato: a condição referencia entidade
// por id, nunca por nome — é o que conserta a lacuna 11 da v1.
type contextoAutomacao struct {
	Mensagem         string               // texto da última mensagem (campo "mensagem")
	LinkDaPublicacao string               // post ou reels comentado (campo "publicacao")
	NomeLead         string               // nome do lead (campo "nome")
	HorasSemResposta float64              // horas desde a última resposta (campo "horas")
	TagsAtuais       map[uuid.UUID]bool   // tags que o lead tem agora (campo "tag")
	FunilID          uuid.UUID            // funil atual (campo "funil")
	EtapaID          uuid.UUID            // etapa atual (campo "etapa")
	EtapaAnteriorID  uuid.UUID            // etapa de onde saiu (campo "etapa_anterior")
	Campos           map[uuid.UUID]string // valor por campo personalizado (campo "campo")

	// Tarefas em aberto do card no Kommo (campos "tarefa_*"). Só é preenchido
	// quando alguma condição da regra pede — ler as tarefas é uma ida ao CRM por
	// conversa, e o orçamento da conta é de ~7 requisições por segundo.
	TarefasAbertas []account.Tarefa

	// Dono do card no Kommo (campo "responsavel"). Zero quando não se sabe —
	// e aí nenhuma condição de responsável casa, que é melhor do que casar com
	// o id zero e direcionar o lead errado. Carregado sob demanda, como as
	// tarefas.
	ResponsavelID int64

	// Último resumo da conversa (campos "resumo_*"): o contexto que a IA já
	// calculou. Nulo quando a conversa ainda não tem resumo — e nulo NÃO é
	// "diferente de", ver comparaResumo. Carregado sob demanda: é uma consulta
	// a mais no banco, barata, mas inútil para a regra que não pergunta.
	Resumo *dbv1.Summary

	// Intencoes é o veredito da IA sobre a MENSAGEM que acabou de chegar, por
	// intenção perguntada (campo "intencao"). A chave é o texto que a regra
	// escreveu ("fechamento de venda"); o valor, se a mensagem expressa aquilo.
	//
	// Chave AUSENTE não é "não expressa": é "não deu para classificar" — conta
	// sem chave da OpenAI, falha da API, mensagem vazia. Ver comparaIntencao, que
	// trata ausência como não-casa nos dois operadores, pelo mesmo motivo de
	// comparaResumo: não saber não é o mesmo que saber que não.
	Intencoes map[string]bool
	// Agora é o instante do gatilho. Entra no contexto em vez de vir de
	// time.Now() dentro do avaliador para o avaliador continuar puro — e
	// testável sem relógio.
	Agora time.Time
}

// usaTarefa diz se alguma condição da regra olha tarefa. É o que autoriza a ida
// ao Kommo: regra que não pergunta por tarefa não paga por ela.
func usaTarefa(conds []gen.AutomationCondition) bool {
	for _, c := range conds {
		switch c.Field {
		case gen.ConditionFieldTarefaAberta, gen.ConditionFieldTarefaVencida,
			gen.ConditionFieldTarefaVenceEmHoras, gen.ConditionFieldTarefaCriadaHaHoras:
			return true
		}
	}
	return false
}

// usaResponsavel: ler o dono do card é outra ida ao CRM, com a mesma regra de
// só pagar quem pergunta.
func usaResponsavel(conds []gen.AutomationCondition) bool {
	for _, c := range conds {
		if c.Field == gen.ConditionFieldResponsavel {
			return true
		}
	}
	return false
}

// usaResumo: o resumo sai do nosso banco, não do CRM. Barato, mas continua
// valendo não consultar para quem não pergunta — o tick passa por centena e
// meia de conversas por rodada.
func usaResumo(conds []gen.AutomationCondition) bool {
	for _, c := range conds {
		switch c.Field {
		case gen.ConditionFieldResumoIntencao, gen.ConditionFieldResumoObjecoes,
			gen.ConditionFieldResumoProximosPassos, gen.ConditionFieldResumoSentimento,
			gen.ConditionFieldResumoAuditoria:
			return true
		}
	}
	return false
}

// intencoesPedidas devolve as intenções que as condições desta regra perguntam,
// já normalizadas e sem repetição. Vazio significa que a regra não usa IA — e a
// avaliação não gasta nenhuma.
func intencoesPedidas(conds []gen.AutomationCondition) []string {
	vistas := map[string]bool{}
	var out []string
	for _, c := range conds {
		if c.Field != gen.ConditionFieldIntencao || c.Value == nil {
			continue
		}
		k := chaveDeIntencao(*c.Value)
		if k == "" || vistas[k] {
			continue
		}
		vistas[k] = true
		out = append(out, k)
	}
	return out
}

// avaliarCondicoes junta as condições em blocos: dentro de um bloco vale E,
// entre blocos vale OU. A lista vazia é sempre verdadeira — a regra dispara
// direto no gatilho, sem filtro.
//
// O bloco ausente é o zero, e é assim que todo o acervo está gravado: uma regra
// antiga cai inteira no bloco 0 e continua sendo um E de tudo, como sempre foi.
// Por isso a expressividade nova não custou uma migração.
//
// É deliberadamente só um nível — blocos de OU sobre Es. Aninhar de verdade
// pede um editor de árvore, e o que aparece na prática ("está na etapa X e sem
// resposta, OU tem a tag quente") cabe em dois blocos.
func avaliarCondicoes(conds []gen.AutomationCondition, ctx contextoAutomacao) bool {
	if len(conds) == 0 {
		return true
	}

	// Um bloco só é verdadeiro se todas as suas condições forem. Percorre uma
	// vez só, guardando o veredito parcial de cada bloco.
	blocos := map[int]bool{}
	for _, c := range conds {
		g := grupoDaCondicao(c)
		anterior, visto := blocos[g]
		if visto && !anterior {
			continue // bloco já reprovado; não custa avaliar o resto dele
		}
		blocos[g] = avaliarCondicao(c, ctx)
	}

	for _, ok := range blocos {
		if ok {
			return true
		}
	}
	return false
}

// grupoDaCondicao lê o bloco da condição, tratando o ausente como zero.
func grupoDaCondicao(c gen.AutomationCondition) int {
	if c.Grupo == nil {
		return 0
	}
	return *c.Grupo
}

func avaliarCondicao(c gen.AutomationCondition, ctx contextoAutomacao) bool {
	switch c.Field {
	case gen.ConditionFieldMensagem:
		return comparaTexto(ctx.Mensagem, c)
	case gen.ConditionFieldPublicacao:
		return comparaPublicacao(ctx.LinkDaPublicacao, c)
	case gen.ConditionFieldNome:
		return comparaTexto(ctx.NomeLead, c)
	case gen.ConditionFieldCampo:
		return comparaTexto(ctx.Campos[uuidOpc(c.FieldID)], c)
	case gen.ConditionFieldHoras:
		return comparaHoras(ctx.HorasSemResposta, c)
	case gen.ConditionFieldTag:
		return comparaPresenca(ctx.TagsAtuais[uuidOpc(c.TagID)], c.Operator)
	case gen.ConditionFieldFunil:
		return comparaEntidade(ctx.FunilID, uuidOpc(c.PipelineID), c.Operator)
	case gen.ConditionFieldEtapa:
		return comparaEntidade(ctx.EtapaID, uuidOpc(c.StageID), c.Operator)
	case gen.ConditionFieldEtapaAnterior:
		return comparaEntidade(ctx.EtapaAnteriorID, uuidOpc(c.StageID), c.Operator)
	case gen.ConditionFieldTarefaAberta:
		return comparaPresenca(len(tarefasDoTipoCond(ctx.TarefasAbertas, c.TaskTypeID)) > 0, c.Operator)
	case gen.ConditionFieldTarefaVencida:
		return comparaPresenca(temVencida(tarefasDoTipoCond(ctx.TarefasAbertas, c.TaskTypeID), ctx.Agora), c.Operator)
	case gen.ConditionFieldTarefaVenceEmHoras:
		h, tem := horasAteOPrazo(tarefasDoTipoCond(ctx.TarefasAbertas, c.TaskTypeID), ctx.Agora)
		if !tem {
			// Sem tarefa em aberto não há prazo: nenhuma comparação numérica é
			// verdadeira. Quem quer "não tem tarefa" usa tarefa_aberta ne true —
			// senão "vence em menos de 2h" pegaria todo card sem tarefa.
			return false
		}
		return comparaHoras(h, c)
	case gen.ConditionFieldTarefaCriadaHaHoras:
		h, tem := horasDesdeACriacao(tarefasDoTipoCond(ctx.TarefasAbertas, c.TaskTypeID), ctx.Agora)
		if !tem {
			return false
		}
		return comparaHoras(h, c)
	case gen.ConditionFieldResponsavel:
		return comparaInteiro(ctx.ResponsavelID, c.ResponsibleUserID, c.Operator)
	case gen.ConditionFieldResumoIntencao:
		return comparaResumo(ctx, func(r dbv1.Summary) string { return r.Intent }, c)
	case gen.ConditionFieldResumoObjecoes:
		return comparaResumo(ctx, func(r dbv1.Summary) string { return r.Objections }, c)
	case gen.ConditionFieldResumoProximosPassos:
		return comparaResumo(ctx, func(r dbv1.Summary) string { return r.NextSteps }, c)
	case gen.ConditionFieldResumoSentimento:
		return comparaResumo(ctx, func(r dbv1.Summary) string { return sentimentoLegivel(r.Sentiment) }, c)
	case gen.ConditionFieldResumoAuditoria:
		return comparaResumo(ctx, func(r dbv1.Summary) string { return auditoriaLegivel(r.AuditStatus) }, c)
	case gen.ConditionFieldIntencao:
		return comparaIntencao(ctx, c)
	default:
		return false
	}
}

// comparaResumo aplica a condição sobre um campo do último resumo da conversa.
//
// Sem resumo, NADA casa — nem `ne`. Não ter resumo não é ter um resumo
// diferente, e tratar os dois igual faria "sentimento diferente de positivo"
// disparar para toda conversa que a IA ainda não resumiu, que é justamente o
// grosso delas.
// comparaIntencao lê o veredito que a IA já deu sobre a mensagem desta rodada.
//
// Intenção que não foi classificada não casa com NADA — nem com `ne`. É a mesma
// regra de comparaResumo, e pela mesma razão: uma conta sem chave da OpenAI
// faria "intenção diferente de fechamento" disparar em toda mensagem que chega,
// que é o oposto de um alerta útil.
func comparaIntencao(ctx contextoAutomacao, c gen.AutomationCondition) bool {
	if c.Value == nil || strings.TrimSpace(*c.Value) == "" {
		return false
	}
	expressa, classificou := ctx.Intencoes[chaveDeIntencao(*c.Value)]
	if !classificou {
		return false
	}
	switch c.Operator {
	case gen.Ne:
		return !expressa
	default:
		return expressa
	}
}

// chaveDeIntencao normaliza o texto da regra para que "Fechamento de Venda" e
// "fechamento de venda" sejam UMA classificação, não duas chamadas de IA.
func chaveDeIntencao(v string) string {
	return strings.ToLower(strings.TrimSpace(v))
}

func comparaResumo(ctx contextoAutomacao, campo func(dbv1.Summary) string, c gen.AutomationCondition) bool {
	if ctx.Resumo == nil {
		return false
	}
	return comparaTexto(campo(*ctx.Resumo), c)
}

// sentimentoLegivel traduz o código gravado no banco para o valor que a regra
// escreve. O schema guarda pos/neu/neg (CHECK da tabela); quem monta a regra
// escolhe "positivo" numa lista, e é esse texto que a condição compara.
func sentimentoLegivel(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "pos":
		return "positivo"
	case "neg":
		return "negativo"
	case "neu":
		return "neutro"
	default:
		return s
	}
}

// auditoriaLegivel normaliza o status da auditoria para os três valores do
// contrato. O v1 grava com acento e maiúscula ("Violação"); a regra compara em
// minúscula e sem acento, que é o que sobrevive a uma troca de banco.
func auditoriaLegivel(s string) string {
	switch t := strings.ToLower(strings.TrimSpace(s)); t {
	case "conforme":
		return "conforme"
	case "alerta":
		return "alerta"
	case "violação", "violacao":
		return "violacao"
	default:
		return t
	}
}

// comparaInteiro trata o responsável do card: id contra id, nunca nome.
func comparaInteiro(atual int64, esperado *int64, op gen.ConditionOperator) bool {
	if esperado == nil {
		return false
	}
	switch op {
	case gen.Eq:
		return atual == *esperado
	case gen.Ne:
		return atual != *esperado
	default:
		return false
	}
}

// tarefasDoTipoCond peneira por tipo quando a condição pede um. Sem tipo, olha
// todas — "tem tarefa aberta" costuma valer para qualquer uma, mas "a reunião
// está perto" não pode casar com uma ligação de follow-up.
func tarefasDoTipoCond(tarefas []account.Tarefa, tipo *int64) []account.Tarefa {
	if tipo == nil || *tipo == 0 {
		return tarefas
	}
	out := make([]account.Tarefa, 0, len(tarefas))
	for _, t := range tarefas {
		if t.TipoID == *tipo {
			out = append(out, t)
		}
	}
	return out
}

func temVencida(tarefas []account.Tarefa, agora time.Time) bool {
	for _, t := range tarefas {
		if !t.Prazo.IsZero() && t.Prazo.Before(agora) {
			return true
		}
	}
	return false
}

// horasAteOPrazo devolve as horas até o prazo MAIS PRÓXIMO. Fica negativo
// quando esse prazo já passou, e é isso que faz "lte 0" significar vencida e
// "lte 2" significar perto de vencer, com o mesmo campo.
func horasAteOPrazo(tarefas []account.Tarefa, agora time.Time) (float64, bool) {
	var melhor time.Time
	for _, t := range tarefas {
		if t.Prazo.IsZero() {
			continue
		}
		if melhor.IsZero() || t.Prazo.Before(melhor) {
			melhor = t.Prazo
		}
	}
	if melhor.IsZero() {
		return 0, false
	}
	return melhor.Sub(agora).Hours(), true
}

// horasDesdeACriacao usa a tarefa aberta MAIS RECENTE: "acabou de ser criada" é
// pergunta sobre a última, não sobre a mais velha esquecida no card.
func horasDesdeACriacao(tarefas []account.Tarefa, agora time.Time) (float64, bool) {
	var maisNova time.Time
	for _, t := range tarefas {
		if t.Criada.IsZero() {
			continue
		}
		if maisNova.IsZero() || t.Criada.After(maisNova) {
			maisNova = t.Criada
		}
	}
	if maisNova.IsZero() {
		return 0, false
	}
	return agora.Sub(maisNova).Hours(), true
}

// comparaTexto trata mensagem, nome e campo personalizado. Sem case_sensitive
// (o padrão), compara em minúsculas — o cliente escreve "Orçamento" e a mensagem
// chega "orçamento".
func comparaTexto(atual string, c gen.AutomationCondition) bool {
	esperado := textoDe(c.Value)
	if !boolDe(c.CaseSensitive) {
		atual, esperado = strings.ToLower(atual), strings.ToLower(esperado)
	}
	switch c.Operator {
	case gen.Contains:
		return strings.Contains(atual, esperado)
	case gen.Eq:
		return atual == esperado
	case gen.Ne:
		return atual != esperado
	default:
		// gte/lte não fazem sentido em texto; regra malformada não dispara.
		return false
	}
}

// comparaHoras é a comparação dos três campos que medem tempo — e, hoje, a
// única comparação numérica que existe. O valor da
// condição pode ter sido escrito em outra unidade — `lte 2` com `unidade: dia` é
// "48 horas ou menos" —, e a conversão acontece aqui, no lado esperado, porque o
// lado atual sempre vem em horas de quem mediu.
//
// Unidade ausente é hora: é assim que o acervo da v1 está gravado, e o silêncio
// dele não pode virar outra leitura.
func comparaHoras(atual float64, c gen.AutomationCondition) bool {
	esperado, err := strconv.ParseFloat(strings.TrimSpace(textoDe(c.Value)), 64)
	if err != nil {
		return false
	}
	if c.Unidade != nil {
		esperado = esperado * float64(minutosDaUnidade(*c.Unidade)) / float64(minutosPorHora)
	}
	return aplicaOperadorNumerico(atual, esperado, c.Operator)
}

func aplicaOperadorNumerico(atual, esperado float64, op gen.ConditionOperator) bool {
	switch op {
	case gen.Gte:
		return atual >= esperado
	case gen.Lte:
		return atual <= esperado
	case gen.Eq:
		return atual == esperado
	case gen.Ne:
		return atual != esperado
	default:
		return false
	}
}

// comparaPresenca trata tag: eq = o lead TEM a tag; ne = NÃO tem.
func comparaPresenca(tem bool, op gen.ConditionOperator) bool {
	switch op {
	case gen.Eq:
		return tem
	case gen.Ne:
		return !tem
	default:
		return false
	}
}

// comparaEntidade trata funil e etapa: eq = é aquela entidade; ne = não é.
func comparaEntidade(atual, esperado uuid.UUID, op gen.ConditionOperator) bool {
	switch op {
	case gen.Eq:
		return atual == esperado
	case gen.Ne:
		return atual != esperado
	default:
		return false
	}
}

func textoDe(v *string) string {
	if v == nil {
		return ""
	}
	return *v
}

func boolDe(v *bool) bool { return v != nil && *v }

// uuidOpc lê um id opcional do contrato (openapi_types.UUID é alias de uuid.UUID);
// ausente vira uuid.Nil, que nenhum id real casa.
func uuidOpc(v *openapi_types.UUID) uuid.UUID {
	if v == nil {
		return uuid.Nil
	}
	return *v
}

// codigoDaPublicacaoNoLink acha o código do post ou reels num link do
// Instagram: instagram.com/p/<código>, /reel/<código>, /reels/, /tv/, com ou
// sem o @ da conta no caminho e os parâmetros do fim.
var codigoDaPublicacaoNoLink = regexp.MustCompile(`instagram\.com/(?:[^/?#]+/)?(?:p|reel|reels|tv)/([A-Za-z0-9_-]+)`)

func codigoDaPublicacao(link string) string {
	if m := codigoDaPublicacaoNoLink.FindStringSubmatch(link); m != nil {
		return m[1]
	}
	return ""
}

// comparaPublicacao compara a publicação comentada com a da regra pelo código
// — o link que o cliente copia do app muda de forma, o código não. Sem código
// dos dois lados não há como dizer que é a mesma: a regra não dispara.
func comparaPublicacao(comentada string, c gen.AutomationCondition) bool {
	atual, esperado := codigoDaPublicacao(comentada), codigoDaPublicacao(textoDe(c.Value))
	if atual == "" || esperado == "" {
		return false
	}
	switch c.Operator {
	case gen.Eq:
		return atual == esperado
	case gen.Ne:
		return atual != esperado
	}
	return false
}
