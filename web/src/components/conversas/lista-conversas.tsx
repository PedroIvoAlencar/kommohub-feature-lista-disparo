import {
  ChevronLeft,
  ChevronRight,
  Inbox,
  SlidersHorizontal,
  X,
} from 'lucide-react'
import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'

import type { Conversation, ConversationChannel } from '@/api/gen/model'
import {
  PontoDeConducao,
  RotuloDeConducao,
  TrilhoDeConducao,
} from '@/components/conversas/conducao'
import { Button } from '@/components/ui/button'
import { EmptyState } from '@/components/ui/empty-state'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import {
  Popover,
  PopoverContent,
  PopoverTrigger,
} from '@/components/ui/popover'
import { Segmented } from '@/components/ui/segmented'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Skeleton } from '@/components/ui/skeleton'
import { SeloDoCanal } from '@/components/conversas/selo-do-canal'
import { CANAIS, identificacaoDoLead } from '@/lib/canal'
import { formatarRelativo } from '@/lib/date'
import { cn, initials } from '@/lib/utils'
import { CONVERSAS_POR_PAGINA } from '@/lib/conversas'
import {
  PERIODS,
  type ConversaStatusFiltro,
  type Period,
} from '@/routes/search'

const ROTULO_PERIODO: Record<
  Period,
  'period.today' | 'period.days7' | 'period.days30' | 'period.days90'
> = {
  hoje: 'period.today',
  '7d': 'period.days7',
  '30d': 'period.days30',
  '90d': 'period.days90',
}

/** Espera antes de mandar a busca para o servidor. */
const DEBOUNCE_MS = 350

/** O período que a URL assume quando ninguém filtrou. */
const PERIODO_PADRAO: Period = '7d'

/**
 * O Radix não aceita value="", então "todos" e "sem dono" viajam como
 * sentinelas — o mesmo recurso que o seletor de responsável da ficha usa.
 * Elas nunca chegam ao servidor: viram ausência de filtro ou unassigned=true.
 */
export const CARTEIRA_TODOS = '__todos__'
export const CARTEIRA_SEM_DONO = '__sem_dono__'
const ETAPA_TODAS = '__todas__'
/** O Select do Radix não aceita valor vazio: "todos os canais" é esta sentinela. */
const CANAL_TODOS = '__todos__'

/**
 * Os quatro escopos do controle segmentado. `sem_resposta` e `encerrada`
 * moram no popover de filtros: são recortes, não estados de condução.
 */
const ESCOPOS = ['todas', 'handoff', 'ia_ativa', 'com_humano'] as const

export interface EtapaOpcao {
  id: string
  nome: string
}

export interface ListaConversasProps {
  itens: Conversation[]
  total: number
  unreadTotal: number | undefined
  page: number
  temProxima: boolean
  carregando: boolean
  erro: boolean
  indisponivel: boolean
  onTentarNovamente: () => void
  busca: string | undefined
  onBuscar: (texto: string) => void
  status: ConversaStatusFiltro
  onStatus: (status: ConversaStatusFiltro) => void
  periodo: Period
  onPeriodo: (periodo: Period) => void
  /** Carteira em foco: um id de membro, TODOS ou SEM_DONO. */
  responsavel: string
  onResponsavel: (valor: string) => void
  /** Etapa do funil — o filtro que agia invisível pela URL. */
  etapa: string | undefined
  onEtapa: (etapaId: string | undefined) => void
  etapas: EtapaOpcao[]
  /** Só os importados que ainda não escreveram (o padrão os esconde). */
  importados: boolean
  onImportados: (importados: boolean) => void
  /** Só um canal; ausente, todos. */
  canal: ConversationChannel | undefined
  onCanal: (canal: ConversationChannel | undefined) => void
  /** Quem está logado, para o atalho "meus leads". */
  usuarioAtual: string | undefined
  membros: Array<{ user_id: string; name: string }>
  selecionada: string | undefined
  onSelecionar: (conversaId: string) => void
  onPagina: (page: number) => void
  className?: string
}

/**
 * Coluna da esquerda do inbox.
 *
 * Nenhum filtro daqui mexe em estado local: todos empurram para a URL, e é a
 * URL que vira query do servidor. É o que faz `/conversas?status=handoff&page=3`
 * abrir exatamente essa tela (lacuna 28) e o que garante que a busca seja um
 * `WHERE`, não um `.filter()` sobre 1.700 registros (lacuna 17).
 */
export function ListaConversas({
  itens,
  total,
  unreadTotal,
  page,
  temProxima,
  carregando,
  erro,
  indisponivel,
  onTentarNovamente,
  busca,
  onBuscar,
  status,
  onStatus,
  periodo,
  onPeriodo,
  responsavel,
  onResponsavel,
  etapa,
  onEtapa,
  etapas,
  importados,
  onImportados,
  canal,
  onCanal,
  usuarioAtual,
  membros,
  selecionada,
  onSelecionar,
  onPagina,
  className,
}: ListaConversasProps) {
  const { t } = useTranslation()

  /*
   * O campo tem estado próprio só para não disparar uma consulta por tecla; a
   * URL continua sendo a fonte da verdade.
   *
   * A reconciliação abaixo é o ajuste-de-estado-na-renderização documentado
   * pelo React, e não um efeito: a URL muda por fora (voltar no navegador, link
   * colado, "limpar filtros") e o campo precisa acompanhar sem uma renderização
   * intermediária mostrando o texto antigo.
   */
  const [texto, setTexto] = useState(busca ?? '')
  const [buscaNaUrl, setBuscaNaUrl] = useState(busca)

  if (busca !== buscaNaUrl) {
    setBuscaNaUrl(busca)
    setTexto(busca ?? '')
  }

  useEffect(() => {
    const atual = busca ?? ''
    if (texto.trim() === atual) return
    const timer = setTimeout(() => onBuscar(texto.trim()), DEBOUNCE_MS)
    return () => clearTimeout(timer)
  }, [texto, busca, onBuscar])

  const totalPaginas = Math.max(1, Math.ceil(total / CONVERSAS_POR_PAGINA))

  const nomeDoResponsavel =
    responsavel === CARTEIRA_SEM_DONO
      ? t('pages.conversas.assigneeNone')
      : responsavel === usuarioAtual
        ? t('pages.conversas.assigneeMine')
        : membros.find((m) => m.user_id === responsavel)?.name
  const nomeDaEtapa = etapas.find((e) => e.id === etapa)?.nome

  /*
   * As fichas removíveis embaixo do popover: cada filtro fora do padrão vira
   * uma, para nada filtrar invisível — a etapa fazia exatamente isso.
   */
  const fichas: Array<{ chave: string; rotulo: string; remover: () => void }> =
    []
  if (periodo !== PERIODO_PADRAO) {
    fichas.push({
      chave: 'periodo',
      rotulo: t(ROTULO_PERIODO[periodo]),
      remover: () => onPeriodo(PERIODO_PADRAO),
    })
  }
  if (responsavel !== CARTEIRA_TODOS && nomeDoResponsavel) {
    fichas.push({
      chave: 'responsavel',
      rotulo: nomeDoResponsavel,
      remover: () => onResponsavel(CARTEIRA_TODOS),
    })
  }
  if (etapa && nomeDaEtapa) {
    fichas.push({
      chave: 'etapa',
      rotulo: nomeDaEtapa,
      remover: () => onEtapa(undefined),
    })
  }
  if (status === 'sem_resposta' || status === 'encerrada') {
    fichas.push({
      chave: 'status',
      rotulo: t(
        status === 'sem_resposta'
          ? 'pages.conversas.statusNoReply'
          : 'pages.conversas.statusClosed',
      ),
      remover: () => onStatus('todas'),
    })
  }
  if (importados) {
    fichas.push({
      chave: 'importados',
      rotulo: t('pages.conversas.filtroImportados'),
      remover: () => onImportados(false),
    })
  }
  if (canal) {
    fichas.push({
      chave: 'canal',
      rotulo: t(`pages.conversas.canal.${canal}`),
      remover: () => onCanal(undefined),
    })
  }

  return (
    <div className={cn('flex min-h-0 flex-col border-border', className)}>
      <div className="flex flex-col gap-2.5 border-b border-border p-3">
        <div className="flex items-center gap-2">
          <Input
            value={texto}
            placeholder={t('pages.conversas.searchPlaceholder')}
            aria-label={t('pages.conversas.searchLabel')}
            onChange={(evento) => setTexto(evento.target.value)}
          />
          <Popover>
            <PopoverTrigger asChild>
              <Button
                variant="outline"
                size="sm"
                aria-label={t('pages.conversas.filtros')}
              >
                <SlidersHorizontal aria-hidden />
                {fichas.length > 0
                  ? t('pages.conversas.filtrosAtivos', {
                      count: fichas.length,
                    })
                  : t('pages.conversas.filtros')}
              </Button>
            </PopoverTrigger>
            <PopoverContent className="flex w-72 flex-col gap-3">
              <div className="flex flex-col gap-1.5">
                <Label>{t('period.label')}</Label>
                <Select
                  value={periodo}
                  onValueChange={(valor) => onPeriodo(valor as Period)}
                >
                  <SelectTrigger className="h-8">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    {PERIODS.map((valor) => (
                      <SelectItem key={valor} value={valor}>
                        {t(ROTULO_PERIODO[valor])}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </div>

              <div className="flex flex-col gap-1.5">
                <Label>{t('pages.conversas.assigneeLabel')}</Label>
                <Select value={responsavel} onValueChange={onResponsavel}>
                  <SelectTrigger className="h-8">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectItem value={CARTEIRA_TODOS}>
                      {t('pages.conversas.assigneeAll')}
                    </SelectItem>
                    {usuarioAtual ? (
                      <SelectItem value={usuarioAtual}>
                        {t('pages.conversas.assigneeMine')}
                      </SelectItem>
                    ) : null}
                    <SelectItem value={CARTEIRA_SEM_DONO}>
                      {t('pages.conversas.assigneeNone')}
                    </SelectItem>
                    {membros
                      // O próprio usuário já está acima como "meus leads";
                      // repetir o nome dele duplicaria a carteira.
                      .filter((m) => m.user_id !== usuarioAtual)
                      .map((m) => (
                        <SelectItem key={m.user_id} value={m.user_id}>
                          {m.name}
                        </SelectItem>
                      ))}
                  </SelectContent>
                </Select>
              </div>

              <div className="flex flex-col gap-1.5">
                <Label>{t('pages.conversas.filtroCanal')}</Label>
                <Select
                  value={canal ?? CANAL_TODOS}
                  onValueChange={(valor) =>
                    onCanal(CANAIS.find((c) => c === valor))
                  }
                >
                  <SelectTrigger className="h-8">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectItem value={CANAL_TODOS}>
                      {t('pages.conversas.filtroCanalTodos')}
                    </SelectItem>
                    {CANAIS.map((c) => (
                      <SelectItem key={c} value={c}>
                        {t(`pages.conversas.canal.${c}`)}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </div>

              {etapas.length > 0 ? (
                <div className="flex flex-col gap-1.5">
                  <Label>{t('pages.conversas.filtroEtapa')}</Label>
                  <Select
                    value={etapa ?? ETAPA_TODAS}
                    onValueChange={(valor) =>
                      onEtapa(valor === ETAPA_TODAS ? undefined : valor)
                    }
                  >
                    <SelectTrigger className="h-8">
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      <SelectItem value={ETAPA_TODAS}>
                        {t('pages.conversas.filtroEtapaTodas')}
                      </SelectItem>
                      {etapas.map((opcao) => (
                        <SelectItem key={opcao.id} value={opcao.id}>
                          {opcao.nome}
                        </SelectItem>
                      ))}
                    </SelectContent>
                  </Select>
                </div>
              ) : null}

              <div className="flex flex-col gap-1.5">
                <Label>{t('pages.conversas.filtroMostrar')}</Label>
                <div className="flex flex-wrap gap-1.5">
                  <Button
                    size="sm"
                    variant={status === 'sem_resposta' ? 'default' : 'outline'}
                    aria-pressed={status === 'sem_resposta'}
                    onClick={() =>
                      onStatus(status === 'sem_resposta' ? 'todas' : 'sem_resposta')
                    }
                  >
                    {t('pages.conversas.statusNoReply')}
                    {unreadTotal
                      ? ` (${unreadTotal.toLocaleString('pt-BR')})`
                      : ''}
                  </Button>
                  <Button
                    size="sm"
                    variant={status === 'encerrada' ? 'default' : 'outline'}
                    aria-pressed={status === 'encerrada'}
                    onClick={() =>
                      onStatus(status === 'encerrada' ? 'todas' : 'encerrada')
                    }
                  >
                    {t('pages.conversas.statusClosed')}
                  </Button>
                  <Button
                    size="sm"
                    variant={importados ? 'default' : 'outline'}
                    aria-pressed={importados}
                    onClick={() => onImportados(!importados)}
                  >
                    {t('pages.conversas.filtroImportados')}
                  </Button>
                </div>
                <p className="text-caption text-muted-foreground">
                  {t('pages.conversas.filtroImportadosDica')}
                </p>
              </div>
            </PopoverContent>
          </Popover>
        </div>

        <Segmented
          value={status}
          onChange={onStatus}
          label={t('pages.conversas.filterStatus')}
          options={ESCOPOS.map((valor) => ({
            value: valor,
            label: (
              <>
                {valor === 'todas' ? null : (
                  <PontoDeConducao
                    status={
                      valor === 'handoff'
                        ? 'handoff'
                        : valor === 'ia_ativa'
                          ? 'ai'
                          : 'human'
                    }
                  />
                )}
                {/* Rótulos curtos: a coluna tem 320px e o ponto colorido
                    já diz de quem é cada escopo. */}
                {t(
                  valor === 'todas'
                    ? 'pages.conversas.statusAll'
                    : valor === 'handoff'
                      ? 'pages.conversas.escopoAguardando'
                      : valor === 'ia_ativa'
                        ? 'pages.conversas.escopoIa'
                        : 'pages.conversas.escopoEquipe',
                )}
              </>
            ),
          }))}
        />

        {fichas.length > 0 ? (
          <div className="flex flex-wrap gap-1.5">
            {fichas.map((ficha) => (
              <button
                key={ficha.chave}
                type="button"
                onClick={ficha.remover}
                aria-label={t('pages.conversas.removerFiltro', {
                  name: ficha.rotulo,
                })}
                className="inline-flex items-center gap-1 rounded-full bg-muted px-2 py-0.5 text-caption font-medium text-foreground transition-colors hover:bg-muted/70"
              >
                {ficha.rotulo}
                <X aria-hidden className="h-3 w-3" />
              </button>
            ))}
          </div>
        ) : null}
      </div>

      <div className="min-h-0 flex-1 overflow-y-auto scrollbar-thin">
        {carregando ? (
          <div className="flex flex-col gap-2 p-3">
            {Array.from({ length: 6 }, (_, indice) => (
              <Skeleton key={indice} className="h-14 w-full" />
            ))}
          </div>
        ) : null}

        {indisponivel ? (
          <EmptyState
            className="m-3 border-warning/40"
            title={t('pages.conversas.unavailableTitle')}
            description={t('pages.conversas.unavailableBody')}
          />
        ) : null}

        {erro && !indisponivel ? (
          <EmptyState
            className="m-3"
            title={t('pages.conversas.errorListTitle')}
            description={t('pages.conversas.errorListBody')}
            action={
              <Button size="sm" onClick={onTentarNovamente}>
                {t('common.retry')}
              </Button>
            }
          />
        ) : null}

        {!carregando && !erro && itens.length === 0 ? (
          <EmptyState
            className="m-3"
            icon={Inbox}
            title={t('pages.conversas.emptyListTitle')}
            description={t('pages.conversas.emptyListBody')}
          />
        ) : null}

        {itens.length > 0 ? (
          <ul className="flex flex-col">
            {itens.map((conversa) => (
              <li key={conversa.id}>
                <LinhaConversa
                  conversa={conversa}
                  selecionada={conversa.id === selecionada}
                  onSelecionar={() => onSelecionar(conversa.id)}
                />
              </li>
            ))}
          </ul>
        ) : null}
      </div>

      {itens.length > 0 ? (
        <div className="flex items-center justify-between gap-2 border-t border-border p-2.5">
          <span className="truncate text-caption tabular-nums text-muted-foreground">
            {t('common.pageOf', { page, total: totalPaginas })}
          </span>
          <div className="flex gap-1">
            <Button
              size="icon"
              variant="outline"
              className="h-7 w-7"
              disabled={page <= 1}
              onClick={() => onPagina(page - 1)}
            >
              <ChevronLeft aria-hidden />
              <span className="sr-only">{t('common.previousPage')}</span>
            </Button>
            <Button
              size="icon"
              variant="outline"
              className="h-7 w-7"
              disabled={!temProxima}
              onClick={() => onPagina(page + 1)}
            >
              <ChevronRight aria-hidden />
              <span className="sr-only">{t('common.nextPage')}</span>
            </Button>
          </div>
        </div>
      ) : null}
    </div>
  )
}

interface LinhaConversaProps {
  conversa: Conversation
  selecionada: boolean
  onSelecionar: () => void
}

function LinhaConversa({
  conversa,
  selecionada,
  onSelecionar,
}: LinhaConversaProps) {
  const { t } = useTranslation()
  const quando = formatarRelativo(conversa.last_message_at)
  const naoLida = conversa.unread > 0

  return (
    <button
      type="button"
      onClick={onSelecionar}
      aria-current={selecionada ? 'true' : undefined}
      className={cn(
        'relative flex w-full items-start gap-2.5 border-b border-border px-3 py-2.5 text-left transition-colors',
        'hover:bg-muted/60',
        selecionada && 'bg-muted hover:bg-muted',
      )}
    >
      <TrilhoDeConducao status={conversa.status} />

      <span
        aria-hidden
        className="mt-0.5 flex h-8 w-8 shrink-0 items-center justify-center rounded-full bg-muted text-caption font-bold text-muted-foreground"
      >
        {initials(conversa.name)}
      </span>

      <span className="flex min-w-0 flex-1 flex-col gap-0.5">
        <span className="flex items-baseline gap-2">
          <span
            className={cn(
              'min-w-0 flex-1 truncate text-callout',
              naoLida ? 'font-bold' : 'font-semibold',
            )}
          >
            {conversa.name}
          </span>
          <SeloDoCanal conversa={conversa} />
          {quando ? (
            <span className="shrink-0 text-caption tabular-nums text-muted-foreground">
              {quando}
            </span>
          ) : null}
        </span>

        <span className="flex items-center gap-1.5">
          <span
            className={cn(
              'line-clamp-1 min-w-0 flex-1 text-callout',
              naoLida
                ? 'font-medium text-foreground'
                : 'text-muted-foreground',
            )}
          >
            {conversa.waiting_first_contact
              ? conversa.origin === 'manual'
                ? t('pages.conversas.cadastradoAguardando')
                : t('pages.conversas.importadoAguardando')
              : (conversa.last_message_preview ?? identificacaoDoLead(conversa))}
          </span>
          {naoLida ? (
            // O ponto de tinta é o sinal de não lida; o número acompanha em
            // texto neutro, sem virar mais uma pílula colorida.
            <span className="flex shrink-0 items-center gap-1">
              <span
                aria-hidden
                className="h-2 w-2 rounded-full bg-primary"
              />
              <span className="text-caption tabular-nums text-muted-foreground">
                {conversa.unread}
              </span>
            </span>
          ) : null}
        </span>

        <span className="flex min-w-0 items-center gap-2">
          <RotuloDeConducao
            status={conversa.status}
            nomeDoResponsavel={conversa.assignee_name?.split(' ')[0]}
          />
          {conversa.stage_label ? (
            <span className="min-w-0 truncate text-caption text-muted-foreground">
              · {conversa.stage_label}
            </span>
          ) : null}
        </span>
      </span>
    </button>
  )
}
