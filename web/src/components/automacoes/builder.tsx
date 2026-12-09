import { Plus, X } from 'lucide-react'
import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { useListCadences } from '@/api/gen/endpoints/cadences/cadences'
import { useListAssignees } from '@/api/gen/endpoints/conversations/conversations'
import { useListKommoUsers } from '@/api/gen/endpoints/kommo-sync/kommo-sync'
import { useListFields, useListTags } from '@/api/gen/endpoints/fields/fields'
import { useListAllStages, useListPipelines } from '@/api/gen/endpoints/pipelines/pipelines'
import {
  ActionChamarWebhookExternoMethod,
  ActionType,
  AnchorType,
  ConditionField,
  type ConditionOperator,
  EntityType,
  FieldType,
  MessageAuthor,
  NotificationChannel,
  NotificationLevel,
  TriggerResponderLeadMode,
  TriggerType,
  type AutomationAction,
  type AutomationCondition,
  type Cadence,
  type CustomField,
  type Duracao,
  type Assignee,
  type KommoUser,
  type Pipeline,
  type Stage,
  type Tag,
  type TriggerConfig,
  type UnidadeTempo,
} from '@/api/gen/model'
import { tentarSalvoNaoImplementado } from '@/api/erros'
import { dados } from '@/api/unwrap'
import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Switch } from '@/components/ui/switch'
import { Textarea } from '@/components/ui/textarea'

import {
  absDuracao,
  acaoPadrao,
  blocosDeCondicoes,
  comDeslocamento,
  condicaoDoCampo,
  configPadrao,
  direcaoDe,
  duracaoDeHoras,
  duracaoDeMinutos,
  horasDaDuracao,
  minutosDaDuracao,
  operadoresPara,
  type Direcao,
  type RascunhoRegra,
} from './rascunho'

// Sentinela para o "— qualquer —" dos selects opcionais: o Radix não aceita
// item de valor vazio, então mapeamos essa string para undefined na leitura.
const NENHUM = '__nenhum__'

// ---------------------------------------------------------------- catálogos

type Catalogos = {
  funis: Pipeline[]
  etapas: Stage[]
  tags: Tag[]
  campos: CustomField[]
  cadencias: Cadence[]
  responsaveis: KommoUser[]
  /** A equipe da CASA — quem recebe lead na conta, com ou sem Kommo. */
  membros: Assignee[]
}

/** useCatalogos busca de uma vez tudo que os seletores precisam. */
function useCatalogos(accountId: string): Catalogos {
  const opts = { query: { enabled: accountId !== '', retry: tentarSalvoNaoImplementado } }
  const funis = useListPipelines(accountId, opts)
  const etapas = useListAllStages(accountId, opts)
  const tags = useListTags(accountId, undefined, opts)
  const campos = useListFields(accountId, { entity: EntityType.lead }, opts)
  const cadencias = useListCadences(accountId, undefined, opts)
  // A equipe do Kommo alimenta o direcionamento. Conta sem CRM responde 424, e
  // o retry padrão já não insiste nisso — a lista fica vazia e o seletor diz.
  const responsaveis = useListKommoUsers(accountId, opts)
  // E a equipe da casa alimenta o mesmo direcionamento em conta SEM Kommo: é o
  // rodízio manual, escolhendo a pessoa em vez de deixar a fila escolher.
  const membros = useListAssignees(accountId, opts)
  return {
    funis: useMemo(() => dados(funis.data) ?? [], [funis.data]),
    etapas: useMemo(() => dados(etapas.data) ?? [], [etapas.data]),
    tags: useMemo(() => dados(tags.data) ?? [], [tags.data]),
    campos: useMemo(() => dados(campos.data) ?? [], [campos.data]),
    cadencias: useMemo(() => dados(cadencias.data)?.items ?? [], [cadencias.data]),
    responsaveis: useMemo(() => dados(responsaveis.data)?.items ?? [], [responsaveis.data]),
    membros: useMemo(() => dados(membros.data)?.items ?? [], [membros.data]),
  }
}

type Opcao = { id: string; label: string }

// etapaComFunil rotula a etapa como "Funil › Etapa" para desambiguar etapas
// homônimas de funis diferentes.
function etapasComFunil(cat: Catalogos): Opcao[] {
  const nomeFunil = new Map(cat.funis.map((f) => [f.id, f.name]))
  return cat.etapas.map((e) => ({
    id: e.id,
    label: nomeFunil.has(e.pipeline_id) ? `${nomeFunil.get(e.pipeline_id)} › ${e.name}` : e.name,
  }))
}

// ---------------------------------------------------------------- diálogo

export function DialogoRegra({
  rascunho,
  accountId,
  pendente,
  onCancelar,
  onSalvar,
}: {
  rascunho: RascunhoRegra
  accountId: string
  pendente: boolean
  onCancelar: () => void
  onSalvar: (r: RascunhoRegra) => void
}) {
  const { t } = useTranslation()
  const [r, setR] = useState(rascunho)
  const cat = useCatalogos(accountId)

  // responder_lead é um filtro: sem ao menos um critério ele não distingue
  // ninguém, então exigimos condição nesse caso (espelha o CHECK do schema v2).
  const faltaCondicaoDeFiltro =
    r.trigger_type === TriggerType.responder_lead && r.conditions.length === 0
  const podeSalvar = r.name.trim() !== '' && !faltaCondicaoDeFiltro

  return (
    <Dialog open onOpenChange={(o) => !o && onCancelar()}>
      <DialogContent className="max-h-[88vh] max-w-2xl overflow-y-auto">
        <DialogHeader>
          <DialogTitle>{rascunho.id ? t('pages.automacoes.editRule') : t('pages.automacoes.newRule')}</DialogTitle>
          <DialogDescription>{t('pages.automacoes.builderIntro')}</DialogDescription>
        </DialogHeader>

        <form
          className="flex flex-col gap-5"
          onSubmit={(e) => {
            e.preventDefault()
            if (podeSalvar) onSalvar({ ...r, name: r.name.trim() })
          }}
        >
          <div className="flex flex-col gap-1.5">
            <Label htmlFor="nome">{t('pages.automacoes.ruleName')}</Label>
            <Input
              id="nome"
              value={r.name}
              onChange={(e) => setR({ ...r, name: e.target.value })}
              placeholder={t('pages.automacoes.ruleNamePlaceholder')}
              autoFocus
            />
            <p className="text-caption text-muted-foreground">{t('pages.automacoes.ruleNameHelp')}</p>
          </div>

          <Passo numero={1} titulo={t('pages.automacoes.stepWhen')}>
            <PassoQuando
              trigger_type={r.trigger_type}
              config={r.trigger_config}
              cat={cat}
              onTrigger={(tt) =>
                setR({ ...r, trigger_type: tt, trigger_config: configPadrao(tt) })
              }
              onConfig={(cfg) => setR({ ...r, trigger_config: cfg })}
            />
          </Passo>

          <Passo
            numero={2}
            titulo={t('pages.automacoes.stepIf')}
            etiqueta={t('pages.automacoes.stepIfTag')}
          >
            <ListaCondicoes
              conditions={r.conditions}
              cat={cat}
              obrigatoria={faltaCondicaoDeFiltro}
              onChange={(conditions) => setR({ ...r, conditions })}
            />
          </Passo>

          <Passo numero={3} titulo={t('pages.automacoes.stepThen')}>
            <ListaAcoes
              actions={r.actions}
              cat={cat}
              onChange={(actions) => setR({ ...r, actions })}
            />
          </Passo>

          <label className="flex items-center gap-2 text-callout">
            <Switch checked={r.active} onCheckedChange={(v) => setR({ ...r, active: v })} />
            {t('common.active')}
          </label>

          <DialogFooter>
            <Button type="button" variant="outline" onClick={onCancelar} disabled={pendente}>
              {t('common.cancel')}
            </Button>
            <Button type="submit" disabled={pendente || !podeSalvar}>
              {pendente
                ? t('common.saving')
                : rascunho.id
                  ? t('common.save')
                  : t('pages.automacoes.create')}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}

function Passo({
  numero,
  titulo,
  etiqueta,
  children,
}: {
  numero: number
  titulo: string
  etiqueta?: string
  children: React.ReactNode
}) {
  return (
    <div className="flex flex-col gap-2">
      <div className="flex items-center gap-2">
        <span className="flex size-5 items-center justify-center rounded-full bg-primary/10 text-caption font-semibold text-primary">
          {numero}
        </span>
        <span className="text-callout font-semibold">{titulo}</span>
        {etiqueta ? <span className="text-caption text-muted-foreground">{etiqueta}</span> : null}
      </div>
      <div className="flex flex-col gap-3 pl-7">{children}</div>
    </div>
  )
}

// ---------------------------------------------------------------- passo 1

function PassoQuando({
  trigger_type,
  config,
  cat,
  onTrigger,
  onConfig,
}: {
  trigger_type: TriggerType
  config: TriggerConfig
  cat: Catalogos
  onTrigger: (tt: TriggerType) => void
  onConfig: (cfg: TriggerConfig) => void
}) {
  const { t } = useTranslation()
  return (
    <>
      <Select value={trigger_type} onValueChange={(v) => onTrigger(v as TriggerType)}>
        <SelectTrigger>
          <SelectValue />
        </SelectTrigger>
        <SelectContent>
          {Object.values(TriggerType).map((tt) => (
            <SelectItem key={tt} value={tt}>
              {t(`pages.automacoes.trigger.${tt}`)}
            </SelectItem>
          ))}
        </SelectContent>
      </Select>
      <p className="text-caption text-muted-foreground">{t(`pages.automacoes.triggerHelp.${trigger_type}`)}</p>
      <ConfigDoGatilho config={config} cat={cat} onConfig={onConfig} />
    </>
  )
}

function ConfigDoGatilho({
  config,
  cat,
  onConfig,
}: {
  config: TriggerConfig
  cat: Catalogos
  onConfig: (cfg: TriggerConfig) => void
}) {
  const { t } = useTranslation()

  switch (config.trigger_type) {
    case TriggerType.comentario_instagram:
      return <p className="text-caption text-muted-foreground">{t('pages.automacoes.comentarioDica')}</p>
    case TriggerType.mensagem_recebida:
      return (
        <Caixa
          checked={config.only_first_message ?? false}
          onChange={(v) => onConfig({ ...config, only_first_message: v })}
          label={t('pages.automacoes.cfg.onlyFirstMessage')}
        />
      )
    case TriggerType.mensagem_enviada:
      return (
        <Campo label={t('pages.automacoes.cfg.author')}>
          <Select
            value={config.author ?? NENHUM}
            onValueChange={(v) =>
              onConfig({ ...config, author: v === NENHUM ? undefined : (v as MessageAuthor) })
            }
          >
            <SelectTrigger>
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value={NENHUM}>{t('pages.automacoes.anyOption')}</SelectItem>
              {Object.values(MessageAuthor).map((a) => (
                <SelectItem key={a} value={a}>
                  {t(`pages.automacoes.author.${a}`)}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </Campo>
      )
    case TriggerType.lead_criado:
      return (
        <Campo label={t('pages.automacoes.cfg.pipeline')}>
          <SeletorEntidade
            items={cat.funis.map((f) => ({ id: f.id, label: f.name }))}
            value={config.pipeline_id}
            onChange={(id, label) => onConfig({ ...config, pipeline_id: id, pipeline_label: label })}
            comQualquer
          />
        </Campo>
      )
    case TriggerType.etapa_alterada: {
      const etapas = etapasComFunil(cat)
      return (
        <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
          <Campo label={t('pages.automacoes.cfg.fromStage')}>
            <SeletorEntidade
              items={etapas}
              value={config.from_stage_id}
              onChange={(id, label) => onConfig({ ...config, from_stage_id: id, from_stage_label: label })}
              comQualquer
            />
          </Campo>
          <Campo label={t('pages.automacoes.cfg.toStage')}>
            <SeletorEntidade
              items={etapas}
              value={config.to_stage_id}
              onChange={(id, label) => onConfig({ ...config, to_stage_id: id, to_stage_label: label })}
              comQualquer
            />
          </Campo>
        </div>
      )
    }
    case TriggerType.sem_resposta:
      return (
        <div className="flex flex-col gap-3">
          <Campo label={t('pages.automacoes.cfg.espera')}>
            <Prazo
              value={config.espera ?? duracaoDeHoras(config.hours)}
              min={1}
              onChange={(d) =>
                // O campo em horas segue gravado ao lado: é o que as regras
                // antigas e o v1 sabem ler.
                onConfig({ ...config, espera: d, hours: horasDaDuracao(d) })
              }
            />
          </Campo>
          <Caixa
            checked={config.business_hours_only ?? false}
            onChange={(v) => onConfig({ ...config, business_hours_only: v })}
            label={t('pages.automacoes.cfg.businessHoursOnly')}
          />
        </div>
      )
    case TriggerType.lead_aguardando_equipe:
      return (
        <div className="flex flex-col gap-3">
          <Campo label={t('pages.automacoes.cfg.esperaEquipe')}>
            <Prazo value={config.espera} min={1} onChange={(d) => onConfig({ ...config, espera: d })} />
          </Campo>
          <Caixa
            checked={config.business_hours_only ?? false}
            onChange={(v) => onConfig({ ...config, business_hours_only: v })}
            label={t('pages.automacoes.cfg.businessHoursOnly')}
          />
        </div>
      )
    case TriggerType.agendado: {
      const datas = cat.campos.filter(
        (c) => c.field_type === FieldType.date || c.field_type === FieldType.datetime,
      )
      return (
        <div className="flex flex-col gap-3">
          <Campo label={t('pages.automacoes.cfg.anchorType')}>
            <Select
              value={config.anchor_type}
              onValueChange={(v) => onConfig({ ...config, anchor_type: v as AnchorType })}
            >
              <SelectTrigger>
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                {Object.values(AnchorType).map((a) => (
                  <SelectItem key={a} value={a}>
                    {t(`pages.automacoes.anchor.${a}`)}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </Campo>
          {config.anchor_type === AnchorType.field ? (
            <Campo label={t('pages.automacoes.cfg.anchorField')}>
              <SeletorEntidade
                items={datas.map((c) => ({ id: c.id, label: c.name }))}
                value={config.anchor_field_id}
                onChange={(id, label) =>
                  onConfig({ ...config, anchor_field_id: id, anchor_field_label: label })
                }
              />
            </Campo>
          ) : null}
          <Campo label={t('pages.automacoes.cfg.deslocamento')}>
            {/* O sinal do contrato vira um seletor de antes/depois: "-3 dias" é
                fácil de escrever errado e impossível de ler em diagonal. */}
            <div className="flex flex-wrap items-center gap-2">
              <Prazo
                value={absDuracao(config.deslocamento ?? duracaoDeMinutos(config.offset_minutes))}
                min={1}
                onChange={(d) => onConfig(comDeslocamento(config, d, direcaoDe(config)))}
              />
              <Select
                value={direcaoDe(config)}
                onValueChange={(v) =>
                  onConfig(
                    comDeslocamento(
                      config,
                      absDuracao(config.deslocamento ?? duracaoDeMinutos(config.offset_minutes)),
                      v as Direcao,
                    ),
                  )
                }
              >
                <SelectTrigger className="w-44">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="depois">{t('pages.automacoes.cfg.depois')}</SelectItem>
                  <SelectItem value="antes">{t('pages.automacoes.cfg.antes')}</SelectItem>
                </SelectContent>
              </Select>
            </div>
          </Campo>
        </div>
      )
    }
    case TriggerType.periodico:
      return (
        <div className="flex flex-col gap-3">
          <Campo label={t('pages.automacoes.cfg.intervalo')}>
            <Prazo
              value={config.intervalo ?? duracaoDeMinutos(config.interval_minutes)}
              min={1}
              onChange={(d) =>
                onConfig({ ...config, intervalo: d, interval_minutes: minutosDaDuracao(d) })
              }
            />
            <p className="text-caption text-muted-foreground">{t('pages.automacoes.cfg.intervalHelp')}</p>
          </Campo>
          <Caixa
            checked={config.business_hours_only ?? false}
            onChange={(v) => onConfig({ ...config, business_hours_only: v })}
            label={t('pages.automacoes.cfg.businessHoursOnly')}
          />
        </div>
      )
    case TriggerType.responder_lead:
      return (
        <Campo label={t('pages.automacoes.cfg.mode')}>
          <Select
            value={config.mode ?? TriggerResponderLeadMode.allow}
            onValueChange={(v) => onConfig({ ...config, mode: v as TriggerResponderLeadMode })}
          >
            <SelectTrigger>
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              {Object.values(TriggerResponderLeadMode).map((m) => (
                <SelectItem key={m} value={m}>
                  {t(`pages.automacoes.mode.${m}`)}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </Campo>
      )
  }
}

// ---------------------------------------------------------------- passo 2

function ListaCondicoes({
  conditions,
  cat,
  obrigatoria,
  onChange,
}: {
  conditions: AutomationCondition[]
  cat: Catalogos
  obrigatoria: boolean
  onChange: (cs: AutomationCondition[]) => void
}) {
  const { t } = useTranslation()
  const trocar = (i: number, c: AutomationCondition) =>
    onChange(conditions.map((cur, idx) => (idx === i ? c : cur)))
  const remover = (i: number) => onChange(conditions.filter((_, idx) => idx !== i))

  // A tela mostra o que o motor faz: dentro do bloco vale E, entre blocos vale
  // OU. A condição guarda o número do bloco; a ordem na lista não importa, então
  // agrupar aqui é só uma leitura da mesma lista.
  const blocos = blocosDeCondicoes(conditions)
  const proximoBloco = blocos.length === 0 ? 0 : Math.max(...blocos.map((b) => b.grupo)) + 1

  return (
    <>
      {conditions.length === 0 ? (
        <p className="text-caption text-muted-foreground">
          {obrigatoria ? t('pages.automacoes.needsAction') : t('pages.automacoes.noConditions')}
        </p>
      ) : (
        blocos.map((bloco, b) => (
          <div key={bloco.grupo} className="flex flex-col gap-2">
            {b > 0 ? (
              <div className="flex items-center gap-2">
                <div className="h-px flex-1 bg-border" />
                <span className="text-caption font-medium text-muted-foreground">
                  {t('pages.automacoes.ou')}
                </span>
                <div className="h-px flex-1 bg-border" />
              </div>
            ) : null}
            {bloco.itens.map(({ cond, indice }, i) => (
              <div key={indice} className="flex flex-col gap-2">
                {i > 0 ? (
                  <span className="text-caption font-medium text-muted-foreground">
                    {t('pages.automacoes.e')}
                  </span>
                ) : null}
                <LinhaCondicao
                  cond={cond}
                  cat={cat}
                  onChange={(nova) => trocar(indice, nova)}
                  onRemover={() => remover(indice)}
                />
              </div>
            ))}
            <Button
              type="button"
              variant="ghost"
              size="sm"
              className="self-start"
              onClick={() =>
                onChange([
                  ...conditions,
                  { ...condicaoDoCampo(ConditionField.mensagem), grupo: bloco.grupo },
                ])
              }
            >
              <Plus className="size-4" />
              {t('pages.automacoes.addConditionE')}
            </Button>
          </div>
        ))
      )}
      <Button
        type="button"
        variant="outline"
        size="sm"
        className="self-start"
        onClick={() =>
          onChange([
            ...conditions,
            { ...condicaoDoCampo(ConditionField.mensagem), grupo: conditions.length === 0 ? 0 : proximoBloco },
          ])
        }
      >
        <Plus className="size-4" />
        {conditions.length === 0
          ? t('pages.automacoes.addCondition')
          : t('pages.automacoes.addConditionOu')}
      </Button>
    </>
  )
}

function LinhaCondicao({
  cond,
  cat,
  onChange,
  onRemover,
}: {
  cond: AutomationCondition
  cat: Catalogos
  onChange: (c: AutomationCondition) => void
  onRemover: () => void
}) {
  const { t } = useTranslation()
  const operadores = operadoresPara(cond.field)

  return (
    <div className="flex flex-col gap-2 rounded-md border p-3">
      <div className="flex items-start gap-2">
        <div className="grid flex-1 grid-cols-1 gap-2 sm:grid-cols-2">
          <Select
            value={cond.field}
            onValueChange={(v) => onChange(condicaoDoCampo(v as ConditionField))}
          >
            <SelectTrigger>
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              {Object.values(ConditionField).map((f) => (
                <SelectItem key={f} value={f}>
                  {t(`pages.automacoes.field.${f}`)}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
          <Select
            value={cond.operator}
            onValueChange={(v) => onChange({ ...cond, operator: v as ConditionOperator })}
          >
            <SelectTrigger>
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              {operadores.map((op) => (
                <SelectItem key={op} value={op}>
                  {t(`pages.automacoes.operator.${op}`)}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </div>
        <button
          type="button"
          aria-label={t('pages.automacoes.removeCondition')}
          className="mt-1.5 text-muted-foreground hover:text-destructive"
          onClick={onRemover}
        >
          <X className="size-4" />
        </button>
      </div>
      <ValorCondicao cond={cond} cat={cat} onChange={onChange} />
    </div>
  )
}

function ValorCondicao({
  cond,
  cat,
  onChange,
}: {
  cond: AutomationCondition
  cat: Catalogos
  onChange: (c: AutomationCondition) => void
}) {
  const { t } = useTranslation()

  switch (cond.field) {
    case ConditionField.tag:
      return (
        <SeletorEntidade
          items={cat.tags.map((x) => ({ id: x.id, label: x.name }))}
          value={cond.tag_id}
          onChange={(id, label) => onChange({ ...cond, tag_id: id, label })}
        />
      )
    case ConditionField.funil:
      return (
        <SeletorEntidade
          items={cat.funis.map((x) => ({ id: x.id, label: x.name }))}
          value={cond.pipeline_id}
          onChange={(id, label) => onChange({ ...cond, pipeline_id: id, label })}
        />
      )
    case ConditionField.etapa:
    case ConditionField.etapa_anterior:
      return (
        <SeletorEntidade
          items={etapasComFunil(cat)}
          value={cond.stage_id}
          onChange={(id, label) => onChange({ ...cond, stage_id: id, label })}
        />
      )
    case ConditionField.campo:
      return (
        <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
          <SeletorEntidade
            items={cat.campos.map((x) => ({ id: x.id, label: x.name }))}
            value={cond.field_id}
            onChange={(id, label) => onChange({ ...cond, field_id: id, label })}
          />
          <Input
            value={cond.value ?? ''}
            onChange={(e) => onChange({ ...cond, value: e.target.value })}
            placeholder={t('pages.automacoes.condition.value')}
          />
        </div>
      )
    case ConditionField.horas:
      return <ValorEmTempo cond={cond} onChange={onChange} />
    case ConditionField.responsavel:
      return (
        <SeletorResponsavel
          items={cat.responsaveis}
          value={cond.responsible_user_id}
          onChange={(id, label) =>
            onChange({ ...cond, responsible_user_id: id, responsible_user_label: label })
          }
        />
      )
    case ConditionField.resumo_sentimento:
      return (
        <ValorDeLista
          cond={cond}
          onChange={onChange}
          opcoes={[
            { valor: 'positivo', rotulo: t('pages.automacoes.sentimento.positivo') },
            { valor: 'neutro', rotulo: t('pages.automacoes.sentimento.neutro') },
            { valor: 'negativo', rotulo: t('pages.automacoes.sentimento.negativo') },
          ]}
        />
      )
    case ConditionField.resumo_auditoria:
      return (
        <ValorDeLista
          cond={cond}
          onChange={onChange}
          opcoes={[
            { valor: 'conforme', rotulo: t('pages.automacoes.auditoria.conforme') },
            { valor: 'alerta', rotulo: t('pages.automacoes.auditoria.alerta') },
            { valor: 'violacao', rotulo: t('pages.automacoes.auditoria.violacao') },
          ]}
        />
      )

    // As duas de presença não têm valor: o operador (é / não é) já diz tudo.
    // Mostrar uma caixa de texto aqui só convidaria a digitar algo ignorado.
    case ConditionField.tarefa_aberta:
    case ConditionField.tarefa_vencida:
      return <p className="text-sm text-muted-foreground">{t('pages.automacoes.condition.taskPresence')}</p>
    case ConditionField.tarefa_vence_em_horas:
    case ConditionField.tarefa_criada_ha_horas:
      return (
        <div className="flex flex-col gap-2">
          <ValorEmTempo cond={cond} onChange={onChange} />
          <p className="text-sm text-muted-foreground">
            {t(`pages.automacoes.condition.${cond.field}Help`)}
          </p>
        </div>
      )
    // A intenção é texto livre, mas NÃO é busca por palavra: quem escreve
    // descreve o que o lead quer, e a IA decide se a mensagem expressa aquilo.
    // Sem a ajuda embaixo, o campo parece um "contém" e é preenchido como tal.
    case ConditionField.publicacao:
      return (
        <div className="flex flex-col gap-2">
          <Input
            value={cond.value ?? ''}
            onChange={(e) => onChange({ ...cond, value: e.target.value })}
            placeholder={t('pages.automacoes.condition.publicacaoPlaceholder')}
            aria-label={t('pages.automacoes.field.publicacao')}
          />
          <p className="text-sm text-muted-foreground">{t('pages.automacoes.condition.publicacaoHelp')}</p>
        </div>
      )
    case ConditionField.intencao:
      return (
        <div className="flex flex-col gap-2">
          <Input
            value={cond.value ?? ''}
            onChange={(e) => onChange({ ...cond, value: e.target.value })}
            placeholder={t('pages.automacoes.condition.intencaoPlaceholder')}
          />
          <p className="text-sm text-muted-foreground">
            {t('pages.automacoes.condition.intencaoHelp')}
          </p>
        </div>
      )
    default:
      return (
        <div className="flex flex-col gap-2">
          <Input
            value={cond.value ?? ''}
            onChange={(e) => onChange({ ...cond, value: e.target.value })}
            placeholder={t('pages.automacoes.condition.value')}
          />
          <Caixa
            checked={cond.case_sensitive ?? false}
            onChange={(v) => onChange({ ...cond, case_sensitive: v })}
            label={t('pages.automacoes.condition.caseSensitive')}
          />
        </div>
      )
  }
}

// ---------------------------------------------------------------- passo 3

function ListaAcoes({
  actions,
  cat,
  onChange,
}: {
  actions: AutomationAction[]
  cat: Catalogos
  onChange: (as: AutomationAction[]) => void
}) {
  const { t } = useTranslation()
  const trocar = (i: number, a: AutomationAction) =>
    onChange(actions.map((cur, idx) => (idx === i ? a : cur)))
  const remover = (i: number) => onChange(actions.filter((_, idx) => idx !== i))

  return (
    <>
      {actions.length === 0 ? (
        <p className="text-caption text-muted-foreground">{t('pages.automacoes.needsAction')}</p>
      ) : (
        actions.map((a, i) => (
          <LinhaAcao
            key={i}
            acao={a}
            cat={cat}
            onChange={(nova) => trocar(i, nova)}
            onRemover={() => remover(i)}
          />
        ))
      )}
      <Button
        type="button"
        variant="outline"
        size="sm"
        className="self-start"
        onClick={() => onChange([...actions, acaoPadrao(ActionType.enviar_mensagem)])}
      >
        <Plus className="size-4" />
        {t('pages.automacoes.addAction')}
      </Button>
    </>
  )
}

function LinhaAcao({
  acao,
  cat,
  onChange,
  onRemover,
}: {
  acao: AutomationAction
  cat: Catalogos
  onChange: (a: AutomationAction) => void
  onRemover: () => void
}) {
  const { t } = useTranslation()

  return (
    <div className="flex flex-col gap-2 rounded-md border p-3">
      <div className="flex items-start gap-2">
        <div className="flex-1">
          <Select
            value={acao.type}
            onValueChange={(v) => onChange(acaoPadrao(v as ActionType))}
          >
            <SelectTrigger>
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              {Object.values(ActionType).map((tp) => (
                <SelectItem key={tp} value={tp}>
                  {t(`pages.automacoes.action.${tp}`)}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </div>
        <button
          type="button"
          aria-label={t('pages.automacoes.removeAction')}
          className="mt-1.5 text-muted-foreground hover:text-destructive"
          onClick={onRemover}
        >
          <X className="size-4" />
        </button>
      </div>
      <p className="text-caption text-muted-foreground">{t(`pages.automacoes.actionHelp.${acao.type}`)}</p>
      <ConfigDaAcao acao={acao} cat={cat} onChange={onChange} />
    </div>
  )
}

function ConfigDaAcao({
  acao,
  cat,
  onChange,
}: {
  acao: AutomationAction
  cat: Catalogos
  onChange: (a: AutomationAction) => void
}) {
  const { t } = useTranslation()

  switch (acao.type) {
    case ActionType.responder_comentario_no_direct:
      return (
        <Campo label={t('pages.automacoes.act.commentReply')}>
          <Textarea
            rows={3}
            value={acao.text}
            onChange={(e) => onChange({ ...acao, text: e.target.value })}
            placeholder={t('pages.automacoes.act.commentReplyPlaceholder')}
          />
          <p className="text-caption text-muted-foreground">{t('pages.automacoes.act.commentReplyHelp')}</p>
        </Campo>
      )
    case ActionType.enviar_mensagem:
      return (
        <Campo label={t('pages.automacoes.act.text')}>
          <Textarea
            rows={3}
            value={acao.text}
            onChange={(e) => onChange({ ...acao, text: e.target.value })}
            placeholder={t('pages.automacoes.act.textPlaceholder')}
          />
          <p className="text-caption text-muted-foreground">{t('pages.automacoes.act.textHelp')}</p>
        </Campo>
      )
    case ActionType.enviar_mensagem_ia:
      return (
        <Campo label={t('pages.automacoes.act.instruction')}>
          <Textarea
            rows={3}
            value={acao.instruction}
            onChange={(e) => onChange({ ...acao, instruction: e.target.value })}
            placeholder={t('pages.automacoes.act.instructionPlaceholder')}
          />
          <p className="text-caption text-muted-foreground">{t('pages.automacoes.act.instructionHelp')}</p>
        </Campo>
      )
    case ActionType.iniciar_cadencia:
      return (
        <div className="flex flex-col gap-2">
          <Campo label={t('pages.automacoes.act.cadence')}>
            <SeletorEntidade
              items={cat.cadencias.map((c) => ({ id: c.id, label: c.name }))}
              value={acao.cadence_id}
              onChange={(id, label) => onChange({ ...acao, cadence_id: id ?? '', cadence_label: label })}
            />
          </Campo>
          <Caixa
            checked={acao.restart_if_active ?? false}
            onChange={(v) => onChange({ ...acao, restart_if_active: v })}
            label={t('pages.automacoes.act.restartIfActive')}
          />
        </div>
      )
    case ActionType.parar_cadencia:
      return (
        <Campo label={t('pages.automacoes.act.cadence')}>
          <SeletorEntidade
            items={cat.cadencias.map((c) => ({ id: c.id, label: c.name }))}
            value={acao.cadence_id}
            onChange={(id, label) => onChange({ ...acao, cadence_id: id, cadence_label: label })}
            comQualquer
            rotuloQualquer={t('pages.automacoes.allCadences')}
          />
        </Campo>
      )
    case ActionType.mover_card:
      return (
        <Campo label={t('pages.automacoes.act.stage')}>
          <SeletorEntidade
            items={etapasComFunil(cat)}
            value={acao.stage_id}
            onChange={(id, label) => onChange({ ...acao, stage_id: id ?? '', stage_label: label })}
          />
        </Campo>
      )
    case ActionType.adicionar_tag:
      return (
        <Campo label={t('pages.automacoes.act.tag')}>
          <SeletorEntidade
            items={cat.tags.map((x) => ({ id: x.id, label: x.name }))}
            value={acao.tag_id}
            onChange={(id, label) => onChange({ ...acao, tag_id: id ?? '', tag_label: label })}
          />
        </Campo>
      )
    case ActionType.remover_tag:
      return (
        <Campo label={t('pages.automacoes.act.tag')}>
          <SeletorEntidade
            items={cat.tags.map((x) => ({ id: x.id, label: x.name }))}
            value={acao.tag_id}
            onChange={(id, label) => onChange({ ...acao, tag_id: id ?? '', tag_label: label })}
          />
        </Campo>
      )
    case ActionType.atribuir_responsavel:
      return (
        <div className="flex flex-col gap-2">
          <Campo label={t('pages.automacoes.act.responsible')}>
            {/* Sem equipe do Kommo (conta solo, ou token sem permissao de ler a
                equipe), o direcionamento e feito na equipe da CASA. Antes disso
                a acao simplesmente nao tinha como funcionar sem CRM. */}
            {cat.responsaveis.length === 0 ? (
              <SeletorMembro
                items={cat.membros}
                value={acao.assignee_user_id}
                onChange={(id, label) =>
                  onChange({
                    ...acao,
                    assignee_user_id: id,
                    responsible_user_label: label,
                  })
                }
              />
            ) : (
              <SeletorResponsavel
                items={cat.responsaveis}
                value={acao.responsible_user_id}
                onChange={(id, label) =>
                  onChange({
                    ...acao,
                    responsible_user_id: id ?? 0,
                    responsible_user_label: label,
                  })
                }
              />
            )}
          </Campo>
          <Caixa
            checked={acao.somente_se_vago ?? false}
            onChange={(v) => onChange({ ...acao, somente_se_vago: v })}
            label={t('pages.automacoes.act.onlyIfUnassigned')}
          />
        </div>
      )
    case ActionType.criar_tarefa:
      return (
        <div className="flex flex-col gap-2">
          <Campo label={t('pages.automacoes.act.taskText')}>
            <Input value={acao.text} onChange={(e) => onChange({ ...acao, text: e.target.value })} />
          </Campo>
          <Campo label={t('pages.automacoes.act.taskDue')}>
            {/* Era uma lista de cinco prazos prontos. Cinco cobrem o comum e
                nenhum cobre "em 3 horas" — agora é o mesmo par valor + unidade
                dos gatilhos. */}
            <Prazo
              value={duracaoDeMinutos(acao.due_in_minutes ?? 1440)}
              min={1}
              onChange={(d) => onChange({ ...acao, due_in_minutes: minutosDaDuracao(d) })}
            />
            <p className="text-caption text-muted-foreground">{t('pages.automacoes.act.taskDueHelp')}</p>
          </Campo>
          <Caixa
            checked={acao.skip_if_open ?? true}
            onChange={(v) => onChange({ ...acao, skip_if_open: v })}
            label={t('pages.automacoes.act.skipIfOpen')}
          />
        </div>
      )
    case ActionType.concluir_tarefas:
      return (
        <Campo label={t('pages.automacoes.act.taskResult')}>
          <Input value={acao.result} onChange={(e) => onChange({ ...acao, result: e.target.value })} />
        </Campo>
      )
    case ActionType.preencher_campo:
      return (
        <div className="flex flex-col gap-2">
          <Campo label={t('pages.automacoes.act.field')}>
            <SeletorEntidade
              items={cat.campos.map((x) => ({ id: x.id, label: x.name }))}
              value={acao.field_id}
              onChange={(id, label) => onChange({ ...acao, field_id: id ?? '', field_label: label })}
            />
          </Campo>
          <Campo label={t('pages.automacoes.act.value')}>
            <Input value={acao.value} onChange={(e) => onChange({ ...acao, value: e.target.value })} />
          </Campo>
          <Caixa
            checked={acao.overwrite ?? false}
            onChange={(v) => onChange({ ...acao, overwrite: v })}
            label={t('pages.automacoes.act.overwrite')}
          />
        </div>
      )
    case ActionType.notificar_equipe:
      return (
        <div className="flex flex-col gap-2">
          <Campo label={t('pages.automacoes.act.message')}>
            <Input value={acao.message} onChange={(e) => onChange({ ...acao, message: e.target.value })} />
          </Campo>
          <Campo label={t('pages.automacoes.act.channel')}>
            <Select
              value={acao.channel}
              onValueChange={(v) => onChange({ ...acao, channel: v as NotificationChannel })}
            >
              <SelectTrigger>
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                {Object.values(NotificationChannel).map((ch) => (
                  <SelectItem key={ch} value={ch}>
                    {t(`pages.automacoes.channel.${ch}`)}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </Campo>
          {acao.channel === NotificationChannel.whatsapp ? (
            <Campo label={t('pages.automacoes.act.phone')}>
              <Input
                value={acao.phone ?? ''}
                onChange={(e) => onChange({ ...acao, phone: e.target.value })}
              />
            </Campo>
          ) : null}
          {acao.channel === NotificationChannel.email ? (
            <Campo label={t('pages.automacoes.act.email')}>
              <Input
                type="email"
                value={acao.email ?? ''}
                onChange={(e) => onChange({ ...acao, email: e.target.value })}
              />
            </Campo>
          ) : null}
          <Campo label={t('pages.automacoes.act.level')}>
            <Select
              value={acao.level ?? NotificationLevel.info}
              onValueChange={(v) => onChange({ ...acao, level: v as NotificationLevel })}
            >
              <SelectTrigger>
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                {Object.values(NotificationLevel).map((lv) => (
                  <SelectItem key={lv} value={lv}>
                    {t(`pages.automacoes.level.${lv}`)}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </Campo>
        </div>
      )
    case ActionType.toggle_agente:
      return (
        <Caixa
          checked={acao.enabled}
          onChange={(v) => onChange({ ...acao, enabled: v })}
          label={t('pages.automacoes.act.enabled')}
        />
      )
    case ActionType.chamar_webhook_externo:
      return (
        <div className="flex flex-col gap-2">
          <Campo label={t('pages.automacoes.act.url')}>
            <Input
              value={acao.url}
              onChange={(e) => onChange({ ...acao, url: e.target.value })}
              placeholder="https://"
            />
          </Campo>
          <Campo label={t('pages.automacoes.act.method')}>
            <Select
              value={acao.method ?? ActionChamarWebhookExternoMethod.POST}
              onValueChange={(v) =>
                onChange({ ...acao, method: v as ActionChamarWebhookExternoMethod })
              }
            >
              <SelectTrigger>
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                {Object.values(ActionChamarWebhookExternoMethod).map((m) => (
                  <SelectItem key={m} value={m}>
                    {m}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </Campo>
          <Caixa
            checked={acao.include_context ?? false}
            onChange={(v) => onChange({ ...acao, include_context: v })}
            label={t('pages.automacoes.act.includeContext')}
          />
        </div>
      )
    case ActionType.reavaliar_ficha:
    case ActionType.reavaliar_ficha_etapa:
      return null
  }
}

// ---------------------------------------------------------------- primitivas

function Campo({ label, children }: { label: string; children: React.ReactNode }) {
  return (
    <div className="flex flex-col gap-1.5">
      <Label className="text-caption text-muted-foreground">{label}</Label>
      {children}
    </div>
  )
}

function Caixa({
  checked,
  onChange,
  label,
}: {
  checked: boolean
  onChange: (v: boolean) => void
  label: string
}) {
  return (
    <label className="flex items-center gap-2 text-callout">
      <Switch checked={checked} onCheckedChange={onChange} />
      {label}
    </label>
  )
}

// SeletorMembro escolhe alguém da equipe da CASA — os membros da conta que
// recebem lead (admin e operator). É o irmão nativo do SeletorResponsavel: um
// guarda o id inteiro do usuário do Kommo, o outro o uuid do membro, e é o
// campo preenchido que diz ao servidor onde a atribuição acontece.
//
// Existe porque direcionar para uma pessoa era exclusividade de quem tem CRM:
// em conta sem Kommo dava para fazer rodízio, mas não para dizer "estes leads
// são da Karol".
function SeletorMembro({
  items,
  value,
  onChange,
}: {
  items: Assignee[]
  value?: string
  onChange: (id: string | undefined, label: string | undefined) => void
}) {
  const { t } = useTranslation()
  if (items.length === 0) {
    return <p className="text-sm text-muted-foreground">{t('pages.automacoes.noMembers')}</p>
  }
  return (
    <Select
      value={value === undefined || value === '' ? NENHUM : value}
      onValueChange={(v) => {
        if (v === NENHUM) return onChange(undefined, undefined)
        onChange(v, items.find((m) => m.user_id === v)?.name)
      }}
    >
      <SelectTrigger>
        <SelectValue placeholder={t('pages.automacoes.pickResponsible')} />
      </SelectTrigger>
      <SelectContent>
        {items.map((m) => (
          <SelectItem key={m.user_id} value={m.user_id}>
            {m.name}
          </SelectItem>
        ))}
      </SelectContent>
    </Select>
  )
}

// SeletorResponsavel escolhe alguém da equipe do Kommo. Guarda o ID e leva o
// nome junto só para exibir — renomear a pessoa no CRM não pode quebrar a regra.
//
// Lista vazia é caso real: conta sem CRM, ou token sem permissão de ler a
// equipe. Dizer isso é melhor do que mostrar um seletor vazio sem explicação.
function SeletorResponsavel({
  items,
  value,
  onChange,
}: {
  items: KommoUser[]
  value?: number
  onChange: (id: number | undefined, label: string | undefined) => void
}) {
  const { t } = useTranslation()
  if (items.length === 0) {
    return <p className="text-sm text-muted-foreground">{t('pages.automacoes.noResponsibles')}</p>
  }
  return (
    <Select
      value={value === undefined ? NENHUM : String(value)}
      onValueChange={(v) => {
        if (v === NENHUM) return onChange(undefined, undefined)
        const achado = items.find((u) => String(u.id) === v)
        onChange(Number(v), achado?.name)
      }}
    >
      <SelectTrigger>
        <SelectValue placeholder={t('pages.automacoes.pickResponsible')} />
      </SelectTrigger>
      <SelectContent>
        {items.map((u) => (
          <SelectItem key={u.id} value={String(u.id)}>
            {u.name}
          </SelectItem>
        ))}
      </SelectContent>
    </Select>
  )
}

// ValorDeLista é o valor de uma condição cujo conjunto é fechado — sentimento e
// auditoria. Lista fechada em vez de texto livre porque digitar "negativo" com
// acento errado não pode virar regra que nunca casa.
function ValorDeLista({
  cond,
  onChange,
  opcoes,
}: {
  cond: AutomationCondition
  onChange: (c: AutomationCondition) => void
  opcoes: { valor: string; rotulo: string }[]
}) {
  return (
    <Select
      value={cond.value ?? opcoes[0]?.valor}
      onValueChange={(v) => onChange({ ...cond, value: v })}
    >
      <SelectTrigger>
        <SelectValue />
      </SelectTrigger>
      <SelectContent>
        {opcoes.map((o) => (
          <SelectItem key={o.valor} value={o.valor}>
            {o.rotulo}
          </SelectItem>
        ))}
      </SelectContent>
    </Select>
  )
}

// ValorEmTempo é o valor de uma condição que mede tempo. O número vai para
// `value` como sempre foi; o que muda é a unidade em que ele é lido — sem ela,
// "lte 2" em `tarefa_vence_em_horas` só podia significar duas horas.
//
// Unidade ausente é hora, e é assim que as condições do acervo aparecem.
function ValorEmTempo({
  cond,
  onChange,
}: {
  cond: AutomationCondition
  onChange: (c: AutomationCondition) => void
}) {
  const valor = cond.value ? Number(cond.value) : 0
  return (
    <Prazo
      value={{ valor: Number.isFinite(valor) ? valor : 0, unidade: cond.unidade ?? 'hora' }}
      onChange={(d) => onChange({ ...cond, value: String(d.valor), unidade: d.unidade })}
    />
  )
}

// Prazo é o par valor + unidade. Existe para o operador escrever "3 dias" em vez
// de 4320 — e para reler o que escreveu na mesma unidade, que é a metade que
// faltava: um número solto em minutos não diz se alguém quis 30 dias ou 1 mês.
function Prazo({
  value,
  onChange,
  min,
  unidades = UNIDADES_PADRAO,
}: {
  value: Duracao
  onChange: (d: Duracao) => void
  min?: number
  unidades?: UnidadeTempo[]
}) {
  const { t } = useTranslation()
  return (
    <div className="flex items-center gap-2">
      <Input
        type="number"
        value={Number.isFinite(value.valor) ? value.valor : ''}
        min={min}
        onChange={(e) =>
          onChange({ ...value, valor: e.target.value === '' ? 0 : Number(e.target.value) })
        }
        className="w-28"
      />
      <Select
        value={value.unidade}
        onValueChange={(u) => onChange({ ...value, unidade: u as UnidadeTempo })}
      >
        <SelectTrigger className="w-40">
          <SelectValue />
        </SelectTrigger>
        <SelectContent>
          {unidades.map((u) => (
            <SelectItem key={u} value={u}>
              {t(`pages.automacoes.unidade.${u}`)}
            </SelectItem>
          ))}
        </SelectContent>
      </Select>
    </div>
  )
}

const UNIDADES_PADRAO: UnidadeTempo[] = ['minuto', 'hora', 'dia']


function SeletorEntidade({
  items,
  value,
  onChange,
  comQualquer,
  rotuloQualquer,
}: {
  items: Opcao[]
  value: string | undefined
  onChange: (id: string | undefined, label: string | undefined) => void
  comQualquer?: boolean
  rotuloQualquer?: string
}) {
  const { t } = useTranslation()
  return (
    <Select
      value={value ?? (comQualquer ? NENHUM : undefined)}
      onValueChange={(v) => {
        if (v === NENHUM) return onChange(undefined, undefined)
        onChange(v, items.find((i) => i.id === v)?.label)
      }}
    >
      <SelectTrigger>
        <SelectValue placeholder={t('pages.automacoes.selectEntity')} />
      </SelectTrigger>
      <SelectContent>
        {comQualquer ? (
          <SelectItem value={NENHUM}>{rotuloQualquer ?? t('pages.automacoes.anyOption')}</SelectItem>
        ) : null}
        {items.map((i) => (
          <SelectItem key={i.id} value={i.id}>
            {i.label}
          </SelectItem>
        ))}
      </SelectContent>
    </Select>
  )
}
