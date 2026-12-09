// Lógica pura do builder de automações — sem componentes, para o fast-refresh do
// Vite não reclamar de arquivo que mistura componente e utilitário, e para o
// rascunho poder ser testado sem montar React.
import {
  ActionType,
  AnchorType,
  ConditionField,
  ConditionOperator,
  NotificationChannel,
  TriggerResponderLeadMode,
  TriggerType,
  type Automation,
  type AutomationAction,
  type AutomationCondition,
  type Duracao,
  type TriggerAgendado,
  type TriggerConfig,
  type UnidadeTempo,
} from '@/api/gen/model'

// O rascunho carrega o formato já tipado do contrato — trigger_config, conditions
// e actions vão para o servidor sem tradução. É o oposto da v1, onde tudo virava
// string de JSON no trigger_desc (lacuna 12).
export type RascunhoRegra = {
  id?: string
  name: string
  trigger_type: TriggerType
  trigger_config: TriggerConfig
  conditions: AutomationCondition[]
  actions: AutomationAction[]
  active: boolean
}

/** rascunhoNovo monta um rascunho em branco já com um gatilho válido. */
export function rascunhoNovo(
  trigger_type: TriggerType = TriggerType.mensagem_recebida,
): RascunhoRegra {
  return {
    name: '',
    trigger_type,
    trigger_config: configPadrao(trigger_type),
    conditions: [],
    actions: [],
    active: true,
  }
}

/** paraRascunho abre uma automação existente para edição. */
export function paraRascunho(a: Automation): RascunhoRegra {
  return {
    id: a.id,
    name: a.name,
    trigger_type: a.trigger_type,
    trigger_config: a.trigger_config ?? configPadrao(a.trigger_type),
    conditions: a.conditions ?? [],
    actions: a.actions ?? [],
    active: a.active,
  }
}

// configPadrao devolve a variante mínima válida de cada gatilho — os campos
// obrigatórios já preenchidos com um valor razoável.
export function configPadrao(tt: TriggerType): TriggerConfig {
  switch (tt) {
    case TriggerType.mensagem_recebida:
      return { trigger_type: TriggerType.mensagem_recebida }
    case TriggerType.comentario_instagram:
      return { trigger_type: TriggerType.comentario_instagram }
    case TriggerType.mensagem_enviada:
      return { trigger_type: TriggerType.mensagem_enviada }
    case TriggerType.lead_criado:
      return { trigger_type: TriggerType.lead_criado }
    case TriggerType.etapa_alterada:
      return { trigger_type: TriggerType.etapa_alterada }
    // Os três gatilhos de tempo nascem com a unidade preenchida ao lado do campo
    // numérico. Sem isso a regra nova abriria em minutos e o operador teria de
    // trocar a unidade toda vez.
    case TriggerType.sem_resposta:
      return { trigger_type: TriggerType.sem_resposta, hours: 24, espera: { valor: 1, unidade: 'dia' } }
    case TriggerType.agendado:
      return {
        trigger_type: TriggerType.agendado,
        anchor_type: AnchorType.lead_created,
        offset_minutes: 1440,
        deslocamento: { valor: 1, unidade: 'dia' },
      }
    case TriggerType.periodico:
      return {
        trigger_type: TriggerType.periodico,
        interval_minutes: 60,
        intervalo: { valor: 1, unidade: 'hora' },
      }
    case TriggerType.responder_lead:
      return { trigger_type: TriggerType.responder_lead, mode: TriggerResponderLeadMode.allow }
    case TriggerType.lead_aguardando_equipe:
      return { trigger_type: TriggerType.lead_aguardando_equipe, espera: { valor: 15, unidade: 'minuto' } }
  }
}

// acaoPadrao devolve a variante mínima válida de cada ação.
export function acaoPadrao(type: ActionType): AutomationAction {
  switch (type) {
    case ActionType.enviar_mensagem:
    case ActionType.responder_comentario_no_direct:
      return { type, text: '' }
    case ActionType.enviar_mensagem_ia:
      return { type, instruction: '' }
    case ActionType.iniciar_cadencia:
      return { type, cadence_id: '' }
    case ActionType.parar_cadencia:
      return { type }
    case ActionType.mover_card:
      return { type, stage_id: '' }
    case ActionType.adicionar_tag:
      return { type, tag_id: '' }
    case ActionType.remover_tag:
      return { type, tag_id: '' }
    case ActionType.distribuir_lead:
      // A ação não tem o que configurar: a fila é a da conta e o cursor é do
      // servidor. É justamente o que a diferencia de atribuir_responsavel.
      return { type }
    case ActionType.atribuir_responsavel:
      // Nasce SEM pessoa escolhida, e sem escolher por qual dos dois caminhos:
      // o seletor decide entre a equipe do Kommo (id inteiro) e a equipe da casa
      // (uuid do membro, o caminho de quem não tem CRM). Um zero aqui iria para
      // o servidor como "responsável 0" e voltaria em erro.
      //
      // somente_se_vago começa DESLIGADO: quem monta a regra pediu para
      // direcionar, e silenciosamente não direcionar seria pior surpresa do que
      // direcionar demais — que ao menos aparece no histórico de execuções.
      return { type, somente_se_vago: false }
    case ActionType.criar_tarefa:
      // due_in_minutes e skip_if_open já vêm com o padrão que o servidor usaria;
      // deixá-los explícitos faz o formulário abrir mostrando o que vai acontecer,
      // em vez de campos vazios que escondem o comportamento.
      return { type, text: '', due_in_minutes: 1440, skip_if_open: true }
    case ActionType.concluir_tarefas:
      return { type, result: '' }
    case ActionType.preencher_campo:
      return { type, field_id: '', value: '' }
    case ActionType.notificar_equipe:
      return { type, message: '', channel: NotificationChannel.in_app }
    case ActionType.toggle_agente:
      return { type, enabled: true }
    case ActionType.chamar_webhook_externo:
      return { type, url: '' }
    case ActionType.reavaliar_ficha:
      return { type }
    case ActionType.reavaliar_ficha_etapa:
      return { type }
  }
}

// operadoresPara restringe os operadores ao que faz sentido para cada campo:
// texto compara por conter/igual, número por ordem, entidade por igual/diferente.
export function operadoresPara(field: ConditionField): ConditionOperator[] {
  switch (field) {
    case ConditionField.mensagem:
    case ConditionField.nome:
    case ConditionField.campo:
      return [ConditionOperator.contains, ConditionOperator.eq, ConditionOperator.ne]
    case ConditionField.resumo_intencao:
    case ConditionField.resumo_objecoes:
    case ConditionField.resumo_proximos_passos:
      return [ConditionOperator.contains, ConditionOperator.eq, ConditionOperator.ne]
    case ConditionField.horas:
    case ConditionField.tarefa_vence_em_horas:
    case ConditionField.tarefa_criada_ha_horas:
      return [
        ConditionOperator.gte,
        ConditionOperator.lte,
        ConditionOperator.eq,
        ConditionOperator.ne,
      ]
    default:
      return [ConditionOperator.eq, ConditionOperator.ne]
  }
}

/** condicaoDoCampo cria uma condição zerada, com o primeiro operador do campo. */
export function condicaoDoCampo(field: ConditionField): AutomationCondition {
  return { field, operator: operadoresPara(field)[0] ?? ConditionOperator.eq }
}

// ---------------------------------------------------------------- duração

// Espelho em TypeScript da conversão do servidor (automacao_duracao.go). Existe
// aqui porque o builder precisa converter enquanto o operador digita — mostrar
// "3 dias" e mandar 4320 no mesmo instante, sem uma ida ao servidor.

const MINUTOS_POR_UNIDADE: Record<UnidadeTempo, number> = {
  minuto: 1,
  hora: 60,
  dia: 1440,
}

/** minutosDaDuracao converte para minutos. As três unidades são exatas. */
export function minutosDaDuracao(d: Duracao): number {
  return d.valor * MINUTOS_POR_UNIDADE[d.unidade]
}

/** horasDaDuracao arredonda para cima, com mínimo 1 — o espelho de `hours`. */
export function horasDaDuracao(d: Duracao): number {
  return Math.max(1, Math.ceil(Math.abs(minutosDaDuracao(d)) / 60))
}

/**
 * duracaoDeMinutos escolhe a maior unidade que divide exato: 4320 vira 3 dias,
 * 90 continua 90 minutos. É como um prazo gravado só em número reaparece já na
 * unidade certa, sem precisar converter nada no banco.
 */
export function duracaoDeMinutos(minutos: number): Duracao {
  if (minutos === 0) return { valor: 0, unidade: 'minuto' }
  const ordem: UnidadeTempo[] = ['dia', 'hora']
  const sinal = minutos < 0 ? -1 : 1
  const abs = Math.abs(minutos)
  for (const u of ordem) {
    const passo = MINUTOS_POR_UNIDADE[u]
    if (abs % passo === 0) return { valor: sinal * (abs / passo), unidade: u }
  }
  return { valor: minutos, unidade: 'minuto' }
}

/** duracaoDeHoras é o mesmo, partindo de horas. */
export function duracaoDeHoras(horas: number): Duracao {
  return duracaoDeMinutos(horas * 60)
}

/** absDuracao devolve a duração sem sinal, para o campo numérico da tela. */
export function absDuracao(d: Duracao): Duracao {
  return { ...d, valor: Math.abs(d.valor) }
}

export type Direcao = 'antes' | 'depois'

/** direcaoDe lê o sinal do deslocamento do gatilho agendado. */
export function direcaoDe(cfg: TriggerAgendado): Direcao {
  const valor = cfg.deslocamento ? cfg.deslocamento.valor : cfg.offset_minutes
  return valor < 0 ? 'antes' : 'depois'
}

/**
 * comDeslocamento remonta o gatilho agendado a partir do prazo sem sinal mais a
 * direção, mantendo `offset_minutes` gravado ao lado como espelho.
 */
export function comDeslocamento(
  cfg: TriggerAgendado,
  prazo: Duracao,
  direcao: Direcao,
): TriggerAgendado {
  const sinal = direcao === 'antes' ? -1 : 1
  const deslocamento: Duracao = { ...prazo, valor: sinal * Math.abs(prazo.valor) }
  return { ...cfg, deslocamento, offset_minutes: minutosDaDuracao(deslocamento) }
}

// ---------------------------------------------------------------- blocos

/**
 * blocosDeCondicoes agrupa as condições por bloco, preservando o índice de cada
 * uma na lista original — é por esse índice que a edição e a remoção mexem no
 * rascunho, então agrupar não pode perder a posição.
 *
 * Bloco ausente é o zero: é como está gravado todo o acervo, e é o que mantém
 * uma regra antiga sendo um E de tudo.
 */
export function blocosDeCondicoes(
  conditions: AutomationCondition[],
): { grupo: number; itens: { cond: AutomationCondition; indice: number }[] }[] {
  const porGrupo = new Map<number, { cond: AutomationCondition; indice: number }[]>()
  conditions.forEach((cond, indice) => {
    const g = cond.grupo ?? 0
    const lista = porGrupo.get(g) ?? []
    lista.push({ cond, indice })
    porGrupo.set(g, lista)
  })
  return [...porGrupo.entries()]
    .sort((a, b) => a[0] - b[0])
    .map(([grupo, itens]) => ({ grupo, itens }))
}
