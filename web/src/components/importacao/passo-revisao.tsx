import { useMutation } from '@tanstack/react-query'
import { AlertTriangle } from 'lucide-react'
import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { useListAssignees } from '@/api/gen/endpoints/conversations/conversations'
import { executeLeadImport } from '@/api/gen/endpoints/lead-imports/lead-imports'
import { useListAllStages, useListPipelines } from '@/api/gen/endpoints/pipelines/pipelines'
import { useListWhatsappNumbers } from '@/api/gen/endpoints/whatsapp/whatsapp'
import type {
  ImportOptions,
  ImportPreview,
  ImportPreviewRowAction,
  ImportValueMap,
  LeadImport,
} from '@/api/gen/model'
import { mensagemDoErro } from '@/api/erros'
import { dados } from '@/api/unwrap'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { ConfirmDialog } from '@/components/ui/confirm-dialog'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Segmented } from '@/components/ui/segmented'
import { Switch } from '@/components/ui/switch'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { useContaSolo } from '@/lib/use-conta-atual'

/** Sentinela do Select para "nenhum" — o Radix não aceita valor vazio. */
const NENHUM = '__nenhum__'

const TOM_DA_ACAO: Record<ImportPreviewRowAction, 'success' | 'neutral' | 'warning' | 'destructive'> = {
  new_lead: 'success',
  existing_lead: 'neutral',
  skipped: 'warning',
  invalid: 'destructive',
}

/**
 * Passo 3: o que vai acontecer, em números, antes de acontecer. Mudar uma
 * opção recalcula a prévia no servidor — importar só fica liberado com a
 * prévia em dia, porque é o `plan_hash` DELA que a execução confere.
 */
export function PassoRevisao({
  accountId,
  importacao,
  previa,
  recalculando,
  onRecalcular,
  onVoltar,
  onExecutada,
}: {
  accountId: string
  importacao: LeadImport
  previa: ImportPreview | undefined
  recalculando: boolean
  onRecalcular: (opcoes: ImportOptions) => void
  onVoltar: () => void
  onExecutada: (imp: LeadImport) => void
}) {
  const { t } = useTranslation()
  const solo = useContaSolo()
  const [opcoes, setOpcoes] = useState<ImportOptions>(importacao.options)
  const [confirmando, setConfirmando] = useState(false)
  const alterada = JSON.stringify(opcoes) !== JSON.stringify(importacao.options)

  const etapas = useOpcoesDeEtapa(accountId)
  const assigneesQuery = useListAssignees(accountId, { query: { enabled: true } })
  const membros = dados(assigneesQuery.data)?.items ?? []
  const numerosQuery = useListWhatsappNumbers(accountId, { query: { enabled: true } })
  const numeros = dados(numerosQuery.data) ?? []

  const executar = useMutation({
    mutationFn: async () => {
      const imp = dados(await executeLeadImport(accountId, importacao.id, { plan_hash: previa?.import.plan_hash ?? '' }))
      if (!imp) throw new Error('a API não devolveu a importação')
      return imp
    },
    onSuccess: (imp) => {
      setConfirmando(false)
      onExecutada(imp)
    },
    onError: () => setConfirmando(false),
  })

  if (!previa) {
    return <p className="text-callout text-muted-foreground">{t('pages.importacao.revisao.calculando')}</p>
  }

  const c = previa.counts
  const aImportar = c.to_create + c.to_update
  const desconhecidas = previa.unknown_values.filter((u) => u.kind !== 'pipeline')
  const funisDesconhecidos = previa.unknown_values.filter((u) => u.kind === 'pipeline')

  const mapaDe = (tipo: 'stage' | 'assignee') => (tipo === 'stage' ? opcoes.stage_values : opcoes.assignee_values) ?? []
  const escolherMapa = (tipo: 'stage' | 'assignee', valor: string, id: string | undefined) => {
    const resto = mapaDe(tipo).filter((m) => m.value !== valor)
    const novo: ImportValueMap[] = id ? [...resto, { value: valor, id }] : resto
    setOpcoes((o) => ({ ...o, [tipo === 'stage' ? 'stage_values' : 'assignee_values']: novo }))
  }

  return (
    <div className="flex flex-col gap-5">
      <section aria-label={t('pages.importacao.revisao.numeros')} className="grid grid-cols-2 gap-2 sm:grid-cols-3 lg:grid-cols-6">
        <Numero rotulo={t('pages.importacao.revisao.criar')} valor={c.to_create} destaque />
        <Numero rotulo={t('pages.importacao.revisao.atualizar')} valor={c.to_update} destaque />
        <Numero rotulo={t('pages.importacao.revisao.invalidas')} valor={c.invalid} />
        <Numero rotulo={t('pages.importacao.revisao.puladas')} valor={c.skipped} />
        <Numero rotulo={t('pages.importacao.revisao.repetidas')} valor={c.duplicates_in_file} />
        <Numero rotulo={t('pages.importacao.revisao.comCard')} valor={c.linked_to_kommo} />
      </section>

      <ul className="flex flex-col gap-1.5 rounded-lg bg-muted/50 p-3 text-callout text-muted-foreground">
        <li>{t('pages.importacao.revisao.avisoVazio')}</li>
        <li>{solo ? t('pages.importacao.revisao.avisoSolo') : t('pages.importacao.revisao.avisoKommo')}</li>
        {c.linked_to_kommo > 0 ? <li>{t('pages.importacao.revisao.avisoComCard', { count: c.linked_to_kommo })}</li> : null}
        <li>{t('pages.importacao.revisao.avisoInbox')}</li>
      </ul>

      <section className="grid gap-4 md:grid-cols-2">
        <div className="flex flex-col gap-1.5">
          <Label>{t('pages.importacao.revisao.etapaPadrao')}</Label>
          <Select
            value={opcoes.default_stage_id ?? NENHUM}
            onValueChange={(v) => setOpcoes((o) => ({ ...o, default_stage_id: v === NENHUM ? undefined : v }))}
          >
            <SelectTrigger aria-label={t('pages.importacao.revisao.etapaPadrao')}>
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value={NENHUM}>{t('pages.importacao.revisao.etapaEntrada')}</SelectItem>
              {etapas.map((e) => (
                <SelectItem key={e.id} value={e.id}>
                  {e.rotulo}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
          <p className="text-caption text-muted-foreground">{t('pages.importacao.revisao.etapaPadraoDica')}</p>
        </div>

        <div className="flex flex-col gap-1.5">
          <Label>{t('pages.importacao.revisao.aoResponder')}</Label>
          <Segmented
            value={opcoes.on_reply ?? 'ai'}
            onChange={(v) => setOpcoes((o) => ({ ...o, on_reply: v }))}
            label={t('pages.importacao.revisao.aoResponder')}
            options={(['ai', 'team'] as const).map((v) => ({ value: v, label: t(`pages.importacao.revisao.responde.${v}`) }))}
          />
        </div>

        {numeros.length > 1 ? (
          <div className="flex flex-col gap-1.5">
            <Label>{t('pages.importacao.revisao.numero')}</Label>
            <Select
              value={opcoes.whatsapp_number_id ?? NENHUM}
              onValueChange={(v) => setOpcoes((o) => ({ ...o, whatsapp_number_id: v === NENHUM ? undefined : v }))}
            >
              <SelectTrigger aria-label={t('pages.importacao.revisao.numero')}>
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value={NENHUM}>{t('pages.importacao.revisao.numeroQualquer')}</SelectItem>
                {numeros.map((n) => (
                  <SelectItem key={n.id} value={n.id}>
                    {n.phone ? `${n.name} · ${n.phone}` : n.name}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </div>
        ) : null}

        <div className="flex items-start gap-3 md:col-span-2">
          <Switch
            id="lista-autorizou"
            checked={opcoes.contacts_opted_in ?? false}
            onCheckedChange={(v) => setOpcoes((o) => ({ ...o, contacts_opted_in: v || undefined }))}
            className="mt-0.5"
          />
          <div className="flex flex-col gap-0.5">
            <Label htmlFor="lista-autorizou">{t('pages.importacao.revisao.listaAutorizou')}</Label>
            <p className="text-caption text-muted-foreground">{t('pages.importacao.revisao.listaAutorizouDica')}</p>
          </div>
        </div>

        <div className="flex flex-col gap-1.5">
          <Label htmlFor="ddd-padrao">{t('pages.importacao.revisao.ddd')}</Label>
          <Input
            id="ddd-padrao"
            inputMode="numeric"
            maxLength={2}
            className="w-20"
            value={opcoes.default_ddd ?? ''}
            onChange={(e) => {
              const ddd = e.target.value.replace(/\D/g, '').slice(0, 2)
              setOpcoes((o) => ({ ...o, default_ddd: ddd === '' ? undefined : ddd }))
            }}
          />
          <p className="text-caption text-muted-foreground">{t('pages.importacao.revisao.dddDica')}</p>
        </div>
      </section>

      {desconhecidas.length > 0 ? (
        <section className="flex flex-col gap-2">
          <h2 className="text-headline">{t('pages.importacao.revisao.desconhecidos')}</h2>
          <p className="text-callout text-muted-foreground">{t('pages.importacao.revisao.desconhecidosDica')}</p>
          <ul className="flex flex-col divide-y divide-border rounded-lg border border-border">
            {desconhecidas.map((u) => {
              const tipo = u.kind as 'stage' | 'assignee'
              const atual = mapaDe(tipo).find((m) => m.value === u.value)?.id
              return (
                <li key={`${u.kind}:${u.value}`} className="grid gap-2 p-3 sm:grid-cols-[minmax(0,1fr)_16rem] sm:items-center">
                  <span className="min-w-0">
                    <span className="font-medium">“{u.value}”</span>{' '}
                    <span className="text-callout text-muted-foreground">
                      {t(`pages.importacao.revisao.desconhecido.${tipo}`, { count: u.count })}
                    </span>
                  </span>
                  <Select value={atual ?? NENHUM} onValueChange={(v) => escolherMapa(tipo, u.value, v === NENHUM ? undefined : v)}>
                    <SelectTrigger aria-label={t('pages.importacao.revisao.mapearValor', { valor: u.value })}>
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      <SelectItem value={NENHUM}>
                        {t(tipo === 'stage' ? 'pages.importacao.revisao.deixarEtapa' : 'pages.importacao.revisao.deixarResponsavel')}
                      </SelectItem>
                      {tipo === 'stage'
                        ? etapas.map((e) => (
                            <SelectItem key={e.id} value={e.id}>
                              {e.rotulo}
                            </SelectItem>
                          ))
                        : membros.map((m) => (
                            <SelectItem key={m.user_id} value={m.user_id}>
                              {m.name}
                            </SelectItem>
                          ))}
                    </SelectContent>
                  </Select>
                </li>
              )
            })}
          </ul>
        </section>
      ) : null}

      {funisDesconhecidos.length > 0 || previa.field_issues.length > 0 ? (
        <section className="flex flex-col gap-1.5 rounded-lg border border-warning/40 p-3">
          <h2 className="flex items-center gap-1.5 text-headline">
            <AlertTriangle className="size-4 text-warning" aria-hidden />
            {t('pages.importacao.revisao.atencao')}
          </h2>
          <ul className="flex flex-col gap-1 text-callout">
            {funisDesconhecidos.map((u) => (
              <li key={u.value}>{t('pages.importacao.revisao.funilDesconhecido', { valor: u.value, count: u.count })}</li>
            ))}
            {previa.field_issues.map((f) => (
              <li key={f.field_id}>
                {t('pages.importacao.revisao.campoInvalido', {
                  campo: f.name,
                  count: f.invalid_count,
                  exemplos: f.examples.map((e) => `“${e}”`).join(', '),
                })}
              </li>
            ))}
          </ul>
        </section>
      ) : null}

      {previa.sample.length > 0 ? (
        <section className="flex flex-col gap-2">
          <h2 className="text-headline">{t('pages.importacao.revisao.amostra')}</h2>
          <ul className="flex flex-col divide-y divide-border rounded-lg border border-border">
            {previa.sample.slice(0, 15).map((l) => (
              <li key={l.line} className="flex flex-col gap-1 p-3">
                <span className="flex flex-wrap items-center gap-2">
                  <span className="text-caption tabular-nums text-muted-foreground">
                    {t('pages.importacao.linha', { n: l.line })}
                  </span>
                  <span className="font-medium">{l.name || l.phone || '—'}</span>
                  {l.name && l.phone ? <span className="text-callout text-muted-foreground">{l.phone}</span> : null}
                  <Badge tone={TOM_DA_ACAO[l.action]} className="text-caption">
                    {t(`pages.importacao.acao.${l.action}`)}
                  </Badge>
                </span>
                {l.problems.map((p, i) => (
                  <span key={i} className="text-callout text-muted-foreground">
                    {p.message}
                  </span>
                ))}
              </li>
            ))}
          </ul>
        </section>
      ) : null}

      {executar.isError ? (
        <p role="alert" className="text-callout text-destructive">
          {mensagemDoErro(executar.error) ?? t('pages.importacao.revisao.executarErro')}
        </p>
      ) : null}

      <div className="flex flex-wrap items-center justify-between gap-3">
        <Button variant="outline" onClick={onVoltar} disabled={executar.isPending}>
          {t('pages.importacao.revisao.voltar')}
        </Button>
        <div className="flex items-center gap-2">
          {alterada ? (
            <Button variant="outline" onClick={() => onRecalcular(opcoes)} disabled={recalculando}>
              {recalculando ? t('pages.importacao.colunas.calculando') : t('pages.importacao.revisao.recalcular')}
            </Button>
          ) : null}
          <Button onClick={() => setConfirmando(true)} disabled={alterada || recalculando || aImportar === 0}>
            {t('pages.importacao.revisao.importar', { count: aImportar })}
          </Button>
        </div>
      </div>

      <ConfirmDialog
        open={confirmando}
        onOpenChange={setConfirmando}
        danger={false}
        pending={executar.isPending}
        title={t('pages.importacao.revisao.confirmarTitulo', { count: aImportar })}
        description={t('pages.importacao.revisao.confirmarTexto', {
          criar: c.to_create,
          atualizar: c.to_update,
          fora: c.invalid + c.skipped,
        })}
        confirmLabel={t('pages.importacao.revisao.importar', { count: aImportar })}
        onConfirm={() => executar.mutate()}
      />
    </div>
  )
}

function Numero({ rotulo, valor, destaque = false }: { rotulo: string; valor: number; destaque?: boolean }) {
  return (
    <div className="flex flex-col gap-0.5 rounded-lg border border-border p-3">
      <span className={destaque ? 'text-title tabular-nums' : 'text-headline tabular-nums text-muted-foreground'}>
        {valor.toLocaleString('pt-BR')}
      </span>
      <span className="text-caption text-muted-foreground">{rotulo}</span>
    </div>
  )
}

/** Etapas como "Funil › Etapa": o mesmo nome de etapa se repete entre funis. */
function useOpcoesDeEtapa(accountId: string): Array<{ id: string; rotulo: string }> {
  const etapasQuery = useListAllStages(accountId, { query: { enabled: true } })
  const funisQuery = useListPipelines(accountId, { query: { enabled: true } })
  return useMemo(() => {
    const nomeDoFunil = new Map((dados(funisQuery.data) ?? []).map((f) => [f.id, f.name]))
    return (dados(etapasQuery.data) ?? []).map((e) => ({
      id: e.id,
      rotulo: `${nomeDoFunil.get(e.pipeline_id) ?? '—'} › ${e.name}`,
    }))
  }, [etapasQuery.data, funisQuery.data])
}
