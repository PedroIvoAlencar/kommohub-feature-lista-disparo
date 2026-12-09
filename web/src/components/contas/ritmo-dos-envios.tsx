import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { Link } from '@tanstack/react-router'

import {
  getListOutboundPacingQueryKey,
  getListOutboundQueueQueryKey,
  resumeOutboundPacing,
  updateOutboundPacing,
  useListOutboundPacing,
  useListOutboundQueue,
} from '@/api/gen/endpoints/whatsapp/whatsapp'
import type { NumberPacing, OutboundItem, OutboundStatus, PacingSettings } from '@/api/gen/model'
import { mensagemDoErro } from '@/api/erros'
import { dados } from '@/api/unwrap'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card } from '@/components/ui/card'
import { CabecalhoDeSecao } from '@/components/ui/cabecalho-de-secao'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Segmented } from '@/components/ui/segmented'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { useToast } from '@/components/ui/toast'
import { formatarPrevisao } from '@/lib/date'
import { usePodeAjustarEnvios } from '@/lib/permissoes'

/**
 * O ritmo dos envios automáticos, número a número, e a fila.
 *
 * Cadência e automação não mandam na hora: cada número manda um de cada vez,
 * no ritmo dele. Sem esta tela a fila é uma caixa-preta — a cadência "parou" e
 * ninguém vê que o número espera a janela das 08h ou pausou depois de três
 * recusas do WhatsApp.
 */

const ATUALIZAR_A_CADA = 20_000

export function SecaoRitmoDosEnvios({ accountId }: { accountId: string | null }) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const { toast } = useToast()
  const podeAjustar = usePodeAjustarEnvios()
  const conta = accountId ?? ''

  // O estado muda sozinho (o intervalo passa, a janela abre): a tela relê.
  const lista = useListOutboundPacing(conta, {
    query: { enabled: accountId !== null, refetchInterval: ATUALIZAR_A_CADA },
  })
  const numeros = dados(lista.data) ?? []

  const recarregar = () => {
    void queryClient.invalidateQueries({ queryKey: getListOutboundPacingQueryKey(conta) })
    void queryClient.invalidateQueries({ queryKey: getListOutboundQueueQueryKey(conta) })
  }

  const retomar = useMutation({
    mutationFn: (fila: string) => resumeOutboundPacing(conta, fila),
    onSuccess: () => {
      recarregar()
      toast({ title: t('pages.ritmo.retomado'), tone: 'success' })
    },
    onError: (e) => toast({ title: mensagemDoErro(e) ?? t('pages.ritmo.erro'), tone: 'destructive' }),
  })

  return (
    <Card className="flex flex-col gap-4 p-5">
      <CabecalhoDeSecao titulo={t('pages.ritmo.titulo')} descricao={t('pages.ritmo.descricao')} />
      {/* O aviso é fixo e sem enfeite: espaçar não torna permitido o envio em
          massa pelo WhatsApp comum, e a tela não pode sugerir o contrário. */}
      <p className="rounded-md border border-border bg-muted/40 px-3 py-2 text-callout">{t('pages.ritmo.aviso')}</p>

      {lista.isError ? (
        <p role="alert" className="text-callout text-destructive">
          {mensagemDoErro(lista.error) ?? t('pages.ritmo.erroAoCarregar')}
        </p>
      ) : null}
      {!lista.isLoading && !lista.isError && numeros.length === 0 ? (
        <p className="text-callout text-muted-foreground">{t('pages.ritmo.semNumeros')}</p>
      ) : null}

      <div className="flex flex-col gap-2">
        {numeros.map((n) => (
          <LinhaDoRitmo
            key={n.lane}
            accountId={conta}
            numero={n}
            podeAjustar={podeAjustar}
            onSalvo={recarregar}
            onRetomar={() => retomar.mutate(n.lane)}
            retomando={retomar.isPending && retomar.variables === n.lane}
          />
        ))}
      </div>

      {numeros.length > 0 ? <FilaDeEnvios accountId={conta} numeros={numeros} /> : null}
    </Card>
  )
}

// ---------------------------------------------------------------- um número

const TOM: Record<NumberPacing['status'], 'success' | 'warning' | 'neutral'> = {
  idle: 'neutral',
  sending: 'success',
  scheduled: 'neutral',
  paused: 'warning',
}

/** "hoje às 14:32": as partes vêm de formatarPrevisao, a frase do catálogo. */
function usePrevisao() {
  const { t } = useTranslation()
  const partes = (iso: string | null | undefined) =>
    formatarPrevisao(iso, { hoje: t('pages.ritmo.hoje'), amanha: t('pages.ritmo.amanha'), ontem: t('pages.ritmo.ontem') })
  const quando = (iso: string | null | undefined) => {
    const p = partes(iso)
    return p ? t('pages.ritmo.quando', p) : ''
  }
  return { partes, quando }
}

function LinhaDoRitmo({
  accountId,
  numero,
  podeAjustar,
  onSalvo,
  onRetomar,
  retomando,
}: {
  accountId: string
  numero: NumberPacing
  podeAjustar: boolean
  onSalvo: () => void
  onRetomar: () => void
  retomando: boolean
}) {
  const { t } = useTranslation()
  const [aberto, setAberto] = useState(false)
  const idFormulario = `ritmo-${numero.lane}`
  const tomDoEstado =
    numero.status === 'scheduled' && numero.wait_reason === 'number_disconnected' ? 'warning' : TOM[numero.status]

  return (
    <div className="flex flex-col gap-2 rounded-md border p-3">
      <div className="flex flex-wrap items-start justify-between gap-2">
        <div className="flex flex-col">
          <span className="text-body font-medium">{numero.name}</span>
          {numero.phone ? <span className="text-caption text-muted-foreground">{numero.phone}</span> : null}
        </div>
        <Badge tone={tomDoEstado}>{t(`pages.ritmo.status.${numero.status}`)}</Badge>
      </div>

      <EstadoDoNumero numero={numero} />
      <p className="text-caption text-muted-foreground">
        {t('pages.ritmo.contagem', { hora: numero.sent_last_hour, dia: numero.sent_last_day })}
      </p>
      <ResumoDoRitmo ritmo={numero.settings} />

      <div className="flex flex-wrap items-center gap-2">
        {numero.status === 'paused' && podeAjustar ? (
          <Button size="sm" onClick={onRetomar} disabled={retomando}>
            {retomando ? t('common.saving') : t('pages.ritmo.retomar')}
          </Button>
        ) : null}
        <Button
          size="sm"
          variant="ghost"
          aria-expanded={aberto}
          aria-controls={idFormulario}
          onClick={() => setAberto((a) => !a)}
        >
          {podeAjustar ? t('pages.ritmo.ajustar') : t('pages.ritmo.ver')}
        </Button>
      </div>

      {aberto ? (
        <FormularioDoRitmo
          // Remonta quando o servidor devolve outro ritmo: o formulário nasce
          // do que está gravado, não do que foi digitado antes de salvar.
          key={JSON.stringify(numero.settings)}
          id={idFormulario}
          accountId={accountId}
          numero={numero}
          podeAjustar={podeAjustar}
          onSalvo={onSalvo}
        />
      ) : null}
    </div>
  )
}

function EstadoDoNumero({ numero }: { numero: NumberPacing }) {
  const { t } = useTranslation()
  const { quando: previsao } = usePrevisao()
  const fila = { count: numero.queued }
  let texto: string
  switch (numero.status) {
    case 'idle':
      texto = t('pages.ritmo.estado.idle')
      break
    case 'sending':
      texto = t('pages.ritmo.estado.sending', fila)
      break
    case 'paused':
      texto = numero.paused_until
        ? t('pages.ritmo.estado.pausadoAte', { motivo: numero.pause_reason ?? '', quando: previsao(numero.paused_until) })
        : t('pages.ritmo.estado.pausadoAteRetomar', { motivo: numero.pause_reason ?? '' })
      break
    default:
      texto = t(`pages.ritmo.estado.${numero.wait_reason ?? 'interval'}`, {
        ...fila,
        quando: previsao(numero.next_send_at),
      })
  }
  return <p className="text-callout">{texto}</p>
}

// O contrato numera os dias como o Go (0 = domingo); o catálogo os nomeia.
const DIAS = ['dom', 'seg', 'ter', 'qua', 'qui', 'sex', 'sab'] as const

function ResumoDoRitmo({ ritmo: r }: { ritmo: PacingSettings }) {
  const { t } = useTranslation()
  const dias =
    r.weekdays.length === 7
      ? t('pages.ritmo.todosOsDias')
      : DIAS.filter((_, d) => r.weekdays.includes(d))
          .map((nome) => t(`pages.ritmo.diaCurto.${nome}`))
          .join(', ')
  const texto = t('pages.ritmo.resumo', {
    min: r.interval_min_seconds,
    max: r.interval_max_seconds,
    hora: r.max_per_hour,
    dia: r.max_per_day,
    inicio: paraHorario(r.window_start_minute),
    fim: paraHorario(r.window_end_minute),
    dias,
  })
  return <p className="text-caption text-muted-foreground">{texto}</p>
}

// A janela vai de 0 a 1440 minutos. O campo de horário não conhece "24:00":
// o fim da janela em 00:00 quer dizer "até a meia-noite".
function paraHorario(minutos: number): string {
  const m = minutos % 1440
  return `${String(Math.floor(m / 60)).padStart(2, '0')}:${String(m % 60).padStart(2, '0')}`
}

function deHorario(valor: string, fim: boolean): number {
  const [h, m] = valor.split(':').map(Number)
  const minutos = (h || 0) * 60 + (m || 0)
  return fim && minutos === 0 ? 1440 : minutos
}

function FormularioDoRitmo({
  id,
  accountId,
  numero,
  podeAjustar,
  onSalvo,
}: {
  id: string
  accountId: string
  numero: NumberPacing
  podeAjustar: boolean
  onSalvo: () => void
}) {
  const { t } = useTranslation()
  const { toast } = useToast()
  const [v, setV] = useState<PacingSettings>(numero.settings)
  const alterado = JSON.stringify(v) !== JSON.stringify(numero.settings)

  const salvar = useMutation({
    mutationFn: () => updateOutboundPacing(accountId, numero.lane, { ...v, weekdays: [...v.weekdays].sort() }),
    onSuccess: () => {
      onSalvo()
      toast({ title: t('pages.ritmo.salvo'), tone: 'success' })
    },
  })

  const numeroDe = (campo: keyof Omit<PacingSettings, 'weekdays'>) => ({
    type: 'number' as const,
    inputMode: 'numeric' as const,
    min: 1,
    className: 'h-8 w-24',
    disabled: !podeAjustar,
    value: String(v[campo]),
    onChange: (e: React.ChangeEvent<HTMLInputElement>) => setV((a) => ({ ...a, [campo]: Number(e.target.value) })),
  })

  const alternarDia = (d: number) =>
    setV((a) => ({
      ...a,
      weekdays: a.weekdays.includes(d) ? a.weekdays.filter((x) => x !== d) : [...a.weekdays, d],
    }))

  return (
    <form
      id={id}
      className="flex flex-col gap-4 border-t pt-3"
      onSubmit={(e) => {
        e.preventDefault()
        salvar.mutate()
      }}
    >
      <fieldset className="flex flex-col gap-1.5">
        <legend className="text-callout font-medium">{t('pages.ritmo.form.intervalo')}</legend>
        <div className="flex flex-wrap items-center gap-2 text-callout">
          <span aria-hidden>{t('pages.ritmo.form.de')}</span>
          <Input aria-label={t('pages.ritmo.form.intervaloMin')} {...numeroDe('interval_min_seconds')} min={20} />
          <span aria-hidden>{t('pages.ritmo.form.a')}</span>
          <Input aria-label={t('pages.ritmo.form.intervaloMax')} {...numeroDe('interval_max_seconds')} min={20} />
          <span aria-hidden>{t('pages.ritmo.form.segundos')}</span>
        </div>
        <p className="text-caption text-muted-foreground">{t('pages.ritmo.form.intervaloDica')}</p>
      </fieldset>

      <fieldset className="flex flex-col gap-1.5">
        <legend className="text-callout font-medium">{t('pages.ritmo.form.tetos')}</legend>
        <div className="flex flex-wrap items-center gap-2 text-callout">
          <Label htmlFor={`${id}-hora`} className="sr-only">
            {t('pages.ritmo.form.tetoHora')}
          </Label>
          <Input id={`${id}-hora`} {...numeroDe('max_per_hour')} />
          <span aria-hidden>{t('pages.ritmo.form.porHora')}</span>
          <Label htmlFor={`${id}-dia`} className="sr-only">
            {t('pages.ritmo.form.tetoDia')}
          </Label>
          <Input id={`${id}-dia`} {...numeroDe('max_per_day')} />
          <span aria-hidden>{t('pages.ritmo.form.porDia')}</span>
        </div>
      </fieldset>

      <fieldset className="flex flex-col gap-1.5">
        <legend className="text-callout font-medium">{t('pages.ritmo.form.janela')}</legend>
        <div className="flex flex-wrap items-center gap-2 text-callout">
          <span aria-hidden>{t('pages.ritmo.form.das')}</span>
          <Input
            aria-label={t('pages.ritmo.form.inicio')}
            type="time"
            className="h-8 w-28"
            disabled={!podeAjustar}
            value={paraHorario(v.window_start_minute)}
            onChange={(e) => setV((a) => ({ ...a, window_start_minute: deHorario(e.target.value, false) }))}
          />
          <span aria-hidden>{t('pages.ritmo.form.as')}</span>
          <Input
            aria-label={t('pages.ritmo.form.fim')}
            type="time"
            className="h-8 w-28"
            disabled={!podeAjustar}
            value={paraHorario(v.window_end_minute)}
            onChange={(e) => setV((a) => ({ ...a, window_end_minute: deHorario(e.target.value, true) }))}
          />
        </div>
        <div className="flex flex-wrap gap-1" role="group" aria-label={t('pages.ritmo.form.dias')}>
          {DIAS.map((nome, d) => {
            const ligado = v.weekdays.includes(d)
            return (
              <Button
                key={nome}
                type="button"
                size="sm"
                variant={ligado ? 'default' : 'outline'}
                aria-pressed={ligado}
                aria-label={t(`pages.ritmo.diaLongo.${nome}`)}
                disabled={!podeAjustar}
                onClick={() => alternarDia(d)}
                className="min-w-11"
              >
                {t(`pages.ritmo.diaCurto.${nome}`)}
              </Button>
            )
          })}
        </div>
        <p className="text-caption text-muted-foreground">{t('pages.ritmo.form.janelaDica')}</p>
      </fieldset>

      {salvar.isError ? (
        <p role="alert" className="text-callout text-destructive">
          {mensagemDoErro(salvar.error) ?? t('pages.ritmo.erro')}
        </p>
      ) : null}
      {podeAjustar ? (
        <div>
          <Button type="submit" disabled={!alterado || salvar.isPending}>
            {salvar.isPending ? t('common.saving') : t('pages.ritmo.form.salvar')}
          </Button>
        </div>
      ) : null}
    </form>
  )
}

// ---------------------------------------------------------------- a fila

type Recorte = 'espera' | 'problemas' | 'concluidos'

const SITUACOES: Record<Recorte, OutboundStatus[]> = {
  espera: ['queued', 'sending'],
  problemas: ['failed', 'uncertain'],
  concluidos: ['sent', 'canceled'],
}

const TODOS = '__todos'
const POR_PAGINA = 20

function FilaDeEnvios({ accountId, numeros }: { accountId: string; numeros: NumberPacing[] }) {
  const { t } = useTranslation()
  const [recorte, setRecorte] = useState<Recorte>('espera')
  const [fila, setFila] = useState<string>(TODOS)
  const [pagina, setPagina] = useState(1)

  // O filtro vai para o servidor (lacuna 17): a fila pode ter milhares de itens.
  const params = {
    status: SITUACOES[recorte],
    page: pagina,
    per_page: POR_PAGINA,
    ...(fila === TODOS ? {} : { lane: fila }),
  }
  const consulta = useListOutboundQueue(accountId, params, {
    query: { enabled: accountId !== '', refetchInterval: ATUALIZAR_A_CADA },
  })
  const resposta = dados(consulta.data)
  const itens = resposta?.items ?? []
  const nomes = Object.fromEntries(numeros.map((n) => [n.lane, n.name]))

  return (
    <section className="flex flex-col gap-3 border-t pt-4" aria-labelledby="fila-de-envios">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h3 id="fila-de-envios" className="text-body font-medium">
          {t('pages.ritmo.fila.titulo')}
        </h3>
        <div className="flex flex-wrap items-center gap-2">
          {numeros.length > 1 ? (
            <Select
              value={fila}
              onValueChange={(v) => {
                setFila(v)
                setPagina(1)
              }}
            >
              <SelectTrigger className="h-8 w-48" aria-label={t('pages.ritmo.fila.numero')}>
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value={TODOS}>{t('pages.ritmo.fila.todosOsNumeros')}</SelectItem>
                {numeros.map((n) => (
                  <SelectItem key={n.lane} value={n.lane}>
                    {n.name}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          ) : null}
          <Segmented
            label={t('pages.ritmo.fila.recorte')}
            value={recorte}
            onChange={(r) => {
              setRecorte(r)
              setPagina(1)
            }}
            options={(['espera', 'problemas', 'concluidos'] as const).map((r) => ({
              value: r,
              label: t(`pages.ritmo.fila.recortes.${r}`),
            }))}
          />
        </div>
      </div>

      {consulta.isError ? (
        <p role="alert" className="text-callout text-destructive">
          {mensagemDoErro(consulta.error) ?? t('pages.ritmo.erroAoCarregar')}
        </p>
      ) : null}
      {!consulta.isLoading && !consulta.isError && itens.length === 0 ? (
        <p className="text-callout text-muted-foreground">{t(`pages.ritmo.fila.vazia.${recorte}`)}</p>
      ) : null}

      <ul className="flex flex-col divide-y rounded-md border">
        {itens.map((it) => (
          <ItemDaFila key={it.id} item={it} nomeDoNumero={numeros.length > 1 ? nomes[it.lane] : undefined} />
        ))}
      </ul>

      {pagina > 1 || resposta?.has_next ? (
        <div className="flex items-center justify-between gap-2">
          <Button size="sm" variant="outline" disabled={pagina === 1} onClick={() => setPagina((p) => p - 1)}>
            {t('pages.ritmo.fila.anterior')}
          </Button>
          <span className="text-caption text-muted-foreground">
            {t('pages.ritmo.fila.pagina', { pagina, total: resposta?.total ?? 0 })}
          </span>
          <Button size="sm" variant="outline" disabled={!resposta?.has_next} onClick={() => setPagina((p) => p + 1)}>
            {t('pages.ritmo.fila.proxima')}
          </Button>
        </div>
      ) : null}
    </section>
  )
}

function ItemDaFila({ item, nomeDoNumero }: { item: OutboundItem; nomeDoNumero?: string }) {
  const { t } = useTranslation()
  const { partes, quando } = usePrevisao()
  let situacao: string
  const saida = partes(item.estimated_at)
  switch (item.status) {
    case 'queued':
      situacao = saida ? t('pages.ritmo.fila.sai', saida) : t('pages.ritmo.fila.semPrevisao')
      break
    case 'sent':
      situacao = t('pages.ritmo.fila.enviado', { quando: quando(item.sent_at) })
      break
    default:
      situacao = t(`pages.ritmo.fila.status.${item.status}`)
  }
  return (
    <li className="flex flex-col gap-1 px-3 py-2">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <Link to="/conversas" search={{ conversa: item.conversation_id }} className="text-body font-medium hover:underline">
          {item.conversation_name || t('pages.ritmo.fila.semNome')}
        </Link>
        <span className="text-caption text-muted-foreground">{situacao}</span>
      </div>
      <p className="text-caption text-muted-foreground">
        {[t(`pages.ritmo.fila.tipo.${item.kind}`), t(`pages.ritmo.fila.origem.${item.origin}`), nomeDoNumero]
          .filter(Boolean)
          .join(' · ')}
      </p>
      <p className="line-clamp-2 text-callout">{item.text}</p>
      {item.reason && item.status !== 'queued' && item.status !== 'sent' ? (
        <p className="text-caption text-muted-foreground">{item.reason}</p>
      ) : null}
    </li>
  )
}
