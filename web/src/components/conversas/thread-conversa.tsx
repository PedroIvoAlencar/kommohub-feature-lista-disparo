import { useInfiniteQuery, useMutation, useQueryClient } from '@tanstack/react-query'
import { useVirtualizer } from '@tanstack/react-virtual'
import {
  ArrowLeft,
  FileText,
  MessageSquare,
  PanelRight,
  Sparkles,
  Pause,
  Play,
  Send,
  Undo2,
  UserCheck,
} from 'lucide-react'
import { useEffect, useMemo, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'

import {
  getGetConversationQueryKey,
  getListConversationsQueryKey,
  getListMessagesQueryKey,
  listMessages,
  pauseConversation,
  releaseConversation,
  resumeConversation,
  sendAttachments,
  sendMessage,
  takeoverConversation,
  useListConversationThreads,
} from '@/api/gen/endpoints/conversations/conversations'
import type {
  AttachmentSendResult,
  Conversation,
  ConversationThreadStatus,
  Message,
  MessageThread,
} from '@/api/gen/model'
import { mensagemDoErro, naoImplementado, tentarSalvoNaoImplementado } from '@/api/erros'
import { dados } from '@/api/unwrap'
import { BotaoAnexar, FichasDeAnexos } from '@/components/conversas/anexos-composer'
import { AnuncioCitado } from '@/components/conversas/anuncio-citado'
import { ComposerDeIntegracao } from '@/components/conversas/composer-integracao'
import {
  RotuloDeConducao,
  TrilhoDeConducao,
} from '@/components/conversas/conducao'
import { GravadorVoz } from '@/components/conversas/gravador-voz'
import { IndicadorDeJanela, SeloDoCanal } from '@/components/conversas/selo-do-canal'
import { Button } from '@/components/ui/button'
import { EmptyState } from '@/components/ui/empty-state'
import { Skeleton } from '@/components/ui/skeleton'
import { Textarea } from '@/components/ui/textarea'
import { useToast } from '@/components/ui/toast'
import {
  juntarAnexos,
  novaChaveDeEnvio,
  TETO_DA_LEGENDA,
  type RecusaDeAnexo,
} from '@/lib/anexos'
import { chaveDoFio, ehInstagram, ehIntegracao, identificacaoDoLead, painelPodeResponder } from '@/lib/canal'
import { MENSAGENS_POR_LOTE } from '@/lib/conversas'
import {
  chaveDoDia,
  formatarDuracao,
  formatarHora,
  rotuloDoDia,
} from '@/lib/date'
import { cn } from '@/lib/utils'

export interface ThreadConversaProps {
  accountId: string
  conversaId: string
  conversa: Conversation | undefined
  onVoltar: () => void
  /** Abaixo de 1100px a ficha vira gaveta; este é o botão que a abre. */
  onAbrirFicha?: () => void
  className?: string
}

/** Um separador de dia ou uma mensagem — a thread é a mistura dos dois. */
type ItemThread =
  | { tipo: 'dia'; chave: string; iso: string }
  | { tipo: 'mensagem'; chave: string; mensagem: Message }

/**
 * Coluna do meio do inbox.
 *
 * Duas decisões que valem explicação:
 *
 * **Virtualização.** São 27.562 mensagens no banco e threads de meses. Montar
 * o DOM inteiro trava o navegador na primeira conversa antiga que alguém abrir,
 * então só o que está na viewport vira nó.
 *
 * **Paginação por `before`, não por `page`.** O orval gera um
 * `useListMessagesInfinite` que anda com `page`, mas a thread abre no fim e
 * caminha para trás: `page=1` de uma conversa de 4 mil mensagens é o começo do
 * relacionamento, não o que o operador quer ver. O contrato prevê exatamente
 * isso — "`before` permite paginar para trás (scroll infinito)" — então usamos
 * a função gerada `listMessages` dentro de um `useInfiniteQuery` com `before`
 * como cursor. Continua sendo o cliente gerado; muda só quem é o cursor.
 */
export function ThreadConversa({
  accountId,
  conversaId,
  conversa,
  onVoltar,
  onAbrirFicha,
  className,
}: ThreadConversaProps) {
  const { t } = useTranslation()

  // Numa integração a conversa fala por fios (cada pergunta de anúncio): o
  // estado de cada um marca a pergunta na thread, e a escolhida vai para a
  // caixa de resposta.
  const integracao = ehIntegracao(conversa)
  const fiosQuery = useListConversationThreads(accountId, conversaId, {
    query: { enabled: integracao, retry: tentarSalvoNaoImplementado },
  })
  const fios = integracao ? dados(fiosQuery.data) : undefined
  const estadoDosFios = useMemo(
    () => new Map((fios?.items ?? []).map((f) => [chaveDoFio(f), f.status] as const)),
    [fios],
  )
  const [fioEscolhido, setFioEscolhido] = useState<MessageThread | undefined>()
  useEffect(() => setFioEscolhido(undefined), [conversaId])

  const mensagensQuery = useInfiniteQuery({
    queryKey: getListMessagesQueryKey(accountId, conversaId, {
      per_page: MENSAGENS_POR_LOTE,
    }),
    queryFn: ({ pageParam, signal }) =>
      listMessages(
        accountId,
        conversaId,
        {
          per_page: MENSAGENS_POR_LOTE,
          ...(pageParam ? { before: pageParam } : {}),
        },
        { signal },
      ),
    initialPageParam: undefined as string | undefined,
    getNextPageParam: (ultima) => {
      const pagina = dados(ultima)
      if (!pagina?.has_next) return undefined
      // O lote vem em ordem cronológica: a mais antiga é o cursor do próximo.
      return pagina.items[0]?.created_at
    },
    retry: tentarSalvoNaoImplementado,
    // Rede de segurança do tempo real: o SSE cobre o processo da API, mas as
    // mensagens criadas pelo TICK (cadência, reativação) nascem noutro processo
    // — sem Redis não há fanout entre eles. Um refetch por minuto fecha esse
    // buraco e qualquer queda de stream, barato o bastante para não doer.
    refetchInterval: 60_000,
  })

  const mensagens = useMemo(() => {
    const paginas = mensagensQuery.data?.pages ?? []
    const vistas = new Set<string>()
    const resultado: Message[] = []

    for (const pagina of paginas) {
      for (const mensagem of dados(pagina)?.items ?? []) {
        // Rede de segurança: se o servidor ignorar `before` e devolver o mesmo
        // lote, a thread não pode duplicar mensagens na tela.
        if (vistas.has(mensagem.id)) continue
        vistas.add(mensagem.id)
        resultado.push(mensagem)
      }
    }

    return resultado.sort((a, b) => a.created_at.localeCompare(b.created_at))
  }, [mensagensQuery.data])

  // A última fala do cliente em cada fio carregado: é como a caixa de resposta
  // distingue duas perguntas do mesmo anúncio, ou duas vendas.
  const perguntasCarregadas = useMemo(
    () =>
      new Map(
        mensagens
          .filter((m) => m.author === 'lead' && m.thread && m.body)
          .map((m) => [chaveDoFio(m.thread as MessageThread), m.body ?? ''] as const),
      ),
    [mensagens],
  )

  const itens = useMemo<ItemThread[]>(() => {
    const resultado: ItemThread[] = []
    let diaAnterior: string | null = null

    for (const mensagem of mensagens) {
      const dia = chaveDoDia(mensagem.created_at)
      if (dia !== diaAnterior) {
        resultado.push({
          tipo: 'dia',
          chave: `dia-${dia}`,
          iso: mensagem.created_at,
        })
        diaAnterior = dia
      }
      resultado.push({ tipo: 'mensagem', chave: mensagem.id, mensagem })
    }

    return resultado
  }, [mensagens])

  const areaRef = useRef<HTMLDivElement>(null)

  const virtualizador = useVirtualizer({
    count: itens.length,
    getScrollElement: () => areaRef.current,
    estimateSize: () => 84,
    overscan: 10,
    getItemKey: (indice) => itens[indice]?.chave ?? indice,
  })

  /*
   * Abrir uma conversa mostra o fim dela, como qualquer aplicativo de mensagem.
   * O ref guarda qual conversa já foi posicionada para que carregar mensagens
   * antigas (que muda `itens.length`) não jogue o operador de volta para baixo.
   */
  const jaPosicionada = useRef<string | null>(null)
  useEffect(() => {
    if (itens.length === 0) return
    if (jaPosicionada.current === conversaId) return
    jaPosicionada.current = conversaId
    virtualizador.scrollToIndex(itens.length - 1, { align: 'end' })
  }, [conversaId, itens.length, virtualizador])

  /*
   * Tempo real: mensagem nova com o operador GRUDADO no fim acompanha — como
   * qualquer aplicativo de mensagem. Se ele subiu para ler o histórico, a
   * thread não puxa o scroll (e "carregar mais antigas" muda itens.length com
   * o operador no TOPO, que é exatamente o caso em que não podemos mexer).
   */
  const totalAnterior = useRef(0)
  useEffect(() => {
    const el = areaRef.current
    const cresceu = itens.length > totalAnterior.current
    totalAnterior.current = itens.length
    if (!cresceu || !el || jaPosicionada.current !== conversaId) return
    const grudado = el.scrollHeight - el.scrollTop - el.clientHeight < 120
    if (grudado) virtualizador.scrollToIndex(itens.length - 1, { align: 'end' })
  }, [conversaId, itens.length, virtualizador])

  const indisponivel = naoImplementado(mensagensQuery.error)

  return (
    <section
      aria-label={t('pages.conversas.thread')}
      className={cn('flex min-h-0 flex-col', className)}
    >
      <header className="relative flex items-center gap-2 border-b border-border py-2.5 pl-4 pr-3">
        {conversa ? <TrilhoDeConducao status={conversa.status} /> : null}

        <Button
          size="icon"
          variant="ghost"
          className="h-8 w-8 md:hidden"
          onClick={onVoltar}
        >
          <ArrowLeft aria-hidden />
          <span className="sr-only">{t('pages.conversas.backToList')}</span>
        </Button>

        <div className="flex min-w-0 flex-1 flex-col">
          <span className="truncate text-sm font-semibold">
            {conversa?.name ?? t('common.loading')}
          </span>
          <span className="flex min-w-0 items-center gap-2">
            {conversa ? (
              <RotuloDeConducao
                status={conversa.status}
                nomeDoResponsavel={conversa.assignee_name?.split(' ')[0]}
                longo
              />
            ) : null}
            {/* A conversa de integração nasce com o apelido como nome: repetir
                ao lado seria ruído. */}
            {conversa && identificacaoDoLead(conversa) && identificacaoDoLead(conversa) !== conversa.name ? (
              <span className="flex min-w-0 items-center gap-2 text-caption tabular-nums text-muted-foreground">
                <span aria-hidden>·</span>
                <span className="truncate">{identificacaoDoLead(conversa)}</span>
              </span>
            ) : null}
            {conversa ? <SeloDoCanal conversa={conversa} /> : null}
          </span>
        </div>

        {conversa ? (
          <AcoesConversa accountId={accountId} conversaId={conversaId} conversa={conversa} />
        ) : null}

        {/* Abaixo de 1100px a ficha vira gaveta — é aqui que ela abre. */}
        {onAbrirFicha ? (
          <Button
            size="sm"
            variant="outline"
            className="min-[1100px]:hidden"
            onClick={onAbrirFicha}
          >
            <PanelRight aria-hidden />
            <span className="sr-only sm:not-sr-only">
              {t('pages.conversas.abrirFicha')}
            </span>
          </Button>
        ) : null}
      </header>

      {/* `log` avisa o leitor de tela que mensagens novas chegam aqui embaixo. */}
      <div
        ref={areaRef}
        role="log"
        className="min-h-0 flex-1 overflow-y-auto scrollbar-thin px-3 py-4"
      >
        {mensagensQuery.isPending ? (
          <div className="flex flex-col gap-3">
            {Array.from({ length: 5 }, (_, indice) => (
              <Skeleton key={indice} className="h-16 w-2/3" />
            ))}
          </div>
        ) : null}

        {indisponivel ? (
          <EmptyState
            className="border-warning/40"
            title={t('pages.conversas.unavailableTitle')}
            description={t('pages.conversas.unavailableBody')}
          />
        ) : null}

        {mensagensQuery.isError && !indisponivel ? (
          <EmptyState
            title={t('pages.conversas.errorThreadTitle')}
            description={t('pages.conversas.errorThreadBody')}
            action={
              <Button size="sm" onClick={() => void mensagensQuery.refetch()}>
                {t('common.retry')}
              </Button>
            }
          />
        ) : null}

        {mensagensQuery.isSuccess && itens.length === 0 ? (
          <EmptyState
            icon={MessageSquare}
            title={t('pages.conversas.emptyThreadTitle')}
            description={t('pages.conversas.emptyThreadBody')}
          />
        ) : null}

        {mensagensQuery.hasNextPage ? (
          <div className="mb-3 flex justify-center">
            <Button
              size="sm"
              variant="outline"
              disabled={mensagensQuery.isFetchingNextPage}
              onClick={() => void mensagensQuery.fetchNextPage()}
            >
              {mensagensQuery.isFetchingNextPage
                ? t('pages.conversas.loadingOlder')
                : t('pages.conversas.loadOlder')}
            </Button>
          </div>
        ) : null}

        {itens.length > 0 ? (
          <div
            className="relative w-full"
            style={{ height: `${virtualizador.getTotalSize()}px` }}
          >
            {virtualizador.getVirtualItems().map((virtual) => {
              const item = itens[virtual.index]
              if (!item) return null

              return (
                <div
                  key={virtual.key}
                  data-index={virtual.index}
                  ref={virtualizador.measureElement}
                  className="absolute left-0 top-0 w-full"
                  style={{ transform: `translateY(${virtual.start}px)` }}
                >
                  {item.tipo === 'dia' ? (
                    <SeparadorDia iso={item.iso} />
                  ) : (
                    <BolhaMensagem
                      mensagem={item.mensagem}
                      estadoDoFio={
                        item.mensagem.type === 'question' && item.mensagem.thread
                          ? estadoDosFios.get(chaveDoFio(item.mensagem.thread))
                          : undefined
                      }
                      onResponder={setFioEscolhido}
                    />
                  )}
                </div>
              )
            })}
          </div>
        ) : null}
      </div>

      {integracao ? (
        <ComposerDeIntegracao
          accountId={accountId}
          conversaId={conversaId}
          conversa={conversa}
          fios={fios}
          escolhido={fioEscolhido}
          onEscolher={setFioEscolhido}
          perguntas={perguntasCarregadas}
        />
      ) : (
        <ComposerConversa accountId={accountId} conversaId={conversaId} conversa={conversa} />
      )}
    </section>
  )
}

/**
 * A lacuna 1 do plano, fechada: responder o lead pelo painel. O envio grava a
 * mensagem (autor humano) e dispara o gatilho de mensagem enviada no servidor;
 * Enter envia, Shift+Enter quebra linha, e a chave de idempotência protege o
 * clique duplo.
 */
function ComposerConversa({
  accountId,
  conversaId,
  conversa,
}: {
  accountId: string
  conversaId: string
  conversa: Conversation | undefined
}) {
  const { t } = useTranslation()
  const { toast } = useToast()
  const queryClient = useQueryClient()
  const [texto, setTexto] = useState('')
  const [anexos, setAnexos] = useState<File[]>([])
  const [recusas, setRecusas] = useState<RecusaDeAnexo[]>([])
  const [arrastando, setArrastando] = useState(false)
  // Uma chave por rascunho: o clique repetido depois de uma resposta perdida
  // reenvia com a mesma chave, e o servidor devolve o que já saiu em vez de
  // mandar de novo. Mudou o rascunho, muda a chave.
  const [chave, setChave] = useState(novaChaveDeEnvio)
  const instagram = ehInstagram(conversa)

  const atualizarThread = () => {
    void queryClient.invalidateQueries({
      queryKey: getListMessagesQueryKey(accountId, conversaId),
    })
    void queryClient.invalidateQueries({
      queryKey: getListConversationsQueryKey(accountId),
    })
  }

  const enviar = useMutation({
    mutationFn: (corpo: string) =>
      sendMessage(accountId, conversaId, {
        body: corpo,
        idempotency_key: crypto.randomUUID().slice(0, 32),
      }),
    onSuccess: () => {
      setTexto('')
      atualizarThread()
    },
    // A recusa do servidor diz o que fazer (a janela do Instagram, o número
    // desconectado); o texto genérico é só para quando ela não vem.
    onError: (e) => toast({ title: mensagemDoErro(e) ?? t('pages.conversas.sendError'), tone: 'destructive' }),
  })

  const enviarAnexos = useMutation({
    mutationFn: () =>
      sendAttachments(
        accountId,
        conversaId,
        { files: anexos, ...(texto.trim() ? { caption: texto.trim() } : {}) },
        { idempotency_key: chave },
      ),
    onSuccess: (resposta) => {
      const r = dados(resposta) as AttachmentSendResult | undefined
      const falhas = r?.failed ?? []
      atualizarThread()
      setChave(novaChaveDeEnvio())
      if (falhas.length === 0) {
        setTexto('')
        setAnexos([])
        return
      }
      // O que saiu, saiu: some do rascunho, e a legenda também, se foi junto.
      // Ficam só os arquivos que não saíram, para a equipe tentar de novo.
      if ((r?.messages.length ?? 0) > 0) setTexto('')
      setAnexos((atuais) => falhas.map((f) => atuais[f.index]).filter((a): a is File => a !== undefined))
      toast({
        title: t('pages.conversas.anexosFalharam', { nomes: falhas.map((f) => f.file_name).join(', ') }),
        description: `${falhas[0]?.error ?? ''} ${t('pages.conversas.anexosFalharamDica')}`.trim(),
        tone: 'destructive',
      })
    },
    onError: (e) => toast({ title: mensagemDoErro(e) ?? t('pages.conversas.sendError'), tone: 'destructive' }),
  })

  const podeResponder = painelPodeResponder(conversa)
  const enviando = enviar.isPending || enviarAnexos.isPending
  const legendaLonga = anexos.length > 0 && texto.trim().length > TETO_DA_LEGENDA
  const pronto =
    (texto.trim() !== '' || anexos.length > 0) && !enviando && !legendaLonga && conversa !== undefined
  const submeter = () => {
    if (!pronto) return
    if (anexos.length > 0) enviarAnexos.mutate()
    else enviar.mutate(texto.trim())
  }
  const anexar = (arquivos: File[]) => {
    if (arquivos.length === 0) return
    const r = juntarAnexos(anexos, arquivos, instagram)
    setAnexos(r.anexos)
    setRecusas(r.recusas)
    setChave(novaChaveDeEnvio())
  }
  const remover = (i: number) => {
    setAnexos((atuais) => atuais.filter((_, k) => k !== i))
    setRecusas([])
    setChave(novaChaveDeEnvio())
  }
  const aceitaSoltar = podeResponder && !enviando

  return (
    <footer
      className={
        arrastando
          ? 'border-t border-border p-3 outline-2 -outline-offset-2 outline-dashed outline-primary'
          : 'border-t border-border p-3'
      }
      onDragOver={(e) => {
        if (!aceitaSoltar || !e.dataTransfer.types.includes('Files')) return
        e.preventDefault()
        setArrastando(true)
      }}
      onDragLeave={() => setArrastando(false)}
      onDrop={(e) => {
        if (!aceitaSoltar) return
        e.preventDefault()
        setArrastando(false)
        anexar(Array.from(e.dataTransfer.files))
      }}
    >
      {conversa ? <IndicadorDeJanela conversa={conversa} /> : null}
      {arrastando ? (
        <p className="mb-2 text-caption text-primary">{t('pages.conversas.anexosSoltar')}</p>
      ) : null}
      <FichasDeAnexos anexos={anexos} desabilitado={enviando} onRemover={remover} />
      {recusas.length > 0 || legendaLonga ? (
        <ul role="alert" className="mb-2 space-y-0.5 text-caption text-destructive">
          {recusas.map((r) => (
            <li key={`${r.motivo}-${r.nome}`}>{t(`pages.conversas.anexoRecusa.${r.motivo}`, { nome: r.nome })}</li>
          ))}
          {legendaLonga ? <li>{t('pages.conversas.anexosLegendaLonga')}</li> : null}
        </ul>
      ) : null}
      <div className="flex items-end gap-2">
        <BotaoAnexar instagram={instagram} desabilitado={!podeResponder || enviando} onEscolher={anexar} />
        <Textarea
          rows={2}
          value={texto}
          onChange={(e) => {
            setTexto(e.target.value)
            if (anexos.length > 0) setChave(novaChaveDeEnvio())
          }}
          onKeyDown={(e) => {
            if (e.key === 'Enter' && !e.shiftKey) {
              e.preventDefault()
              submeter()
            }
          }}
          onPaste={(e) => {
            // Print colado vira anexo; texto colado segue sendo texto.
            const arquivos = Array.from(e.clipboardData.files)
            if (arquivos.length > 0 && podeResponder) {
              e.preventDefault()
              anexar(arquivos)
            }
          }}
          placeholder={
            podeResponder || !conversa
              ? t('pages.conversas.composerPlaceholder')
              : instagram
                ? t('pages.conversas.janela.fechadaPlaceholder')
                : t('pages.conversas.composerNoPhone')
          }
          disabled={!podeResponder || enviando}
          aria-label={t('pages.conversas.composerPlaceholder')}
          className="max-h-40 min-h-0 flex-1 resize-none"
        />
        {/* O áudio do painel ainda não vai pelo Direct: a gravação do
            navegador sai num formato que o Instagram não aceita. Com arquivos
            no rascunho, o microfone some — são dois envios diferentes. */}
        {instagram || anexos.length > 0 ? null : (
          <GravadorVoz
            accountId={accountId}
            conversaId={conversaId}
            desabilitado={!podeResponder || enviando}
          />
        )}
        <Button
          size="icon"
          disabled={!pronto || !podeResponder}
          onClick={submeter}
          aria-label={t('pages.conversas.send')}
        >
          <Send aria-hidden />
        </Button>
      </div>
      {conversa && conversa.status === 'ai' ? (
        <p className="mt-1 text-caption text-muted-foreground">
          {t('pages.conversas.composerAiHint')}
        </p>
      ) : null}
    </footer>
  )
}

/**
 * Pausar/retomar a IA e assumir/devolver a conversa — as quatro ações que a
 * lacuna do inbox somente-leitura deixava de fora.
 */
function AcoesConversa({
  accountId,
  conversaId,
  conversa,
}: {
  accountId: string
  conversaId: string
  conversa: Conversation
}) {
  const { t } = useTranslation()
  const { toast } = useToast()
  const queryClient = useQueryClient()

  const invalidar = () => {
    void queryClient.invalidateQueries({ queryKey: getListConversationsQueryKey(accountId) })
    void queryClient.invalidateQueries({
      queryKey: getListMessagesQueryKey(accountId, conversaId),
    })
    // A conversa aberta sai da lista quando existe filtro de situação — e aí a
    // tela cai no detalhe. Sem invalidar este também, pausar não mudava nada na
    // tela justamente no caso em que o operador está filtrando.
    void queryClient.invalidateQueries({
      queryKey: getGetConversationQueryKey(accountId, conversaId),
    })
  }

  const agir = useMutation({
    mutationFn: (acao: 'pausar' | 'retomar' | 'assumir' | 'devolver') => {
      switch (acao) {
        case 'pausar':
          return pauseConversation(accountId, conversaId)
        case 'retomar':
          return resumeConversation(accountId, conversaId)
        case 'assumir':
          return takeoverConversation(accountId, conversaId)
        default:
          return releaseConversation(accountId, conversaId)
      }
    },
    onSuccess: (_r, acao) => {
      invalidar()
      toast({ title: t(`pages.conversas.action.${acao}Done`), tone: 'success' })
    },
    onError: () => toast({ title: t('pages.conversas.actionError'), tone: 'destructive' }),
  })

  const humana = conversa.status === 'human'
  const pausada = conversa.paused || conversa.status === 'paused'

  return (
    <div className="flex items-center gap-1">
      <Button
        size="sm"
        variant="outline"
        disabled={agir.isPending}
        onClick={() => agir.mutate(pausada ? 'retomar' : 'pausar')}
      >
        {pausada ? <Play aria-hidden /> : <Pause aria-hidden />}
        <span className="hidden lg:inline">
          {pausada ? t('pages.conversas.action.retomar') : t('pages.conversas.action.pausar')}
        </span>
      </Button>
      <Button
        size="sm"
        variant={humana ? 'outline' : 'default'}
        disabled={agir.isPending}
        onClick={() => agir.mutate(humana ? 'devolver' : 'assumir')}
      >
        {humana ? <Undo2 aria-hidden /> : <UserCheck aria-hidden />}
        <span className="hidden lg:inline">
          {humana ? t('pages.conversas.action.devolver') : t('pages.conversas.action.assumir')}
        </span>
      </Button>
    </div>
  )
}

/** Lacuna 09: a thread da v1 não separava os dias. */
function SeparadorDia({ iso }: { iso: string }) {
  const { t } = useTranslation()

  return (
    <div className="flex items-center gap-3 py-3">
      <span aria-hidden className="h-px flex-1 bg-border" />
      <span className="text-caption font-medium text-muted-foreground">
        {rotuloDoDia(iso, {
          hoje: t('pages.conversas.today'),
          ontem: t('pages.conversas.yesterday'),
        })}
      </span>
      <span aria-hidden className="h-px flex-1 bg-border" />
    </div>
  )
}

function BolhaMensagem({
  mensagem,
  estadoDoFio,
  onResponder,
}: {
  mensagem: Message
  /** O estado da pergunta (integração): esperando, respondida, encerrada. */
  estadoDoFio?: ConversationThreadStatus
  onResponder?: (fio: MessageThread) => void
}) {
  const { t } = useTranslation()

  const hora = formatarHora(mensagem.created_at)

  /*
   * Evento do sistema (handoff, pausa, troca de etapa) não é fala de ninguém:
   * vira pílula no centro, para não competir com a conversa de verdade.
   */
  if (mensagem.type === 'event' || mensagem.author === 'system') {
    return (
      <div className="flex justify-center py-1.5">
        <span className="rounded-full bg-muted px-3 py-1 text-caption text-muted-foreground">
          {mensagem.body ?? t('pages.conversas.authorSystem')}
          {hora ? ` · ${hora}` : ''}
        </span>
      </div>
    )
  }

  const doLead = mensagem.author === 'lead'
  const daIa = mensagem.author === 'ai'

  return (
    <div
      className={cn(
        'flex w-full py-1.5',
        doLead ? 'justify-start' : 'justify-end',
      )}
    >
      <div className="flex max-w-[85%] flex-col gap-1 sm:max-w-[min(75%,68ch)]">
        <div
          className={cn(
            'flex flex-col gap-1.5 rounded-lg border px-3 py-2 text-body leading-relaxed',
            doLead && 'rounded-tl-sm border-border bg-muted',
            daIa && 'rounded-tr-sm border-ai/25 bg-ai-subtle',
            !doLead &&
              !daIa &&
              'rounded-tr-sm border-equipe/25 bg-equipe-subtle',
          )}
        >
          <CorpoMensagem mensagem={mensagem} />
        </div>

        <span
          className={cn(
            'flex items-center gap-1.5 text-caption text-muted-foreground',
            doLead ? 'justify-start' : 'justify-end',
          )}
        >
          <span className="inline-flex items-center gap-1">
            {daIa ? <Sparkles aria-hidden className="h-3 w-3 text-ai" /> : null}
            {doLead
              ? t('pages.conversas.authorLead')
              : daIa
                ? t('pages.conversas.authorAi')
                : t('pages.conversas.authorHuman')}
          </span>
          {hora ? <span>{hora}</span> : null}
          {estadoDoFio ? (
            <span className={estadoDoFio === 'open' ? 'font-medium text-warning' : undefined}>
              · {t(`pages.conversas.pergunta.status.${estadoDoFio}`)}
            </span>
          ) : null}
          {estadoDoFio === 'open' && mensagem.thread && onResponder ? (
            <Button
              size="sm"
              variant="link"
              className="h-auto px-0 text-caption"
              onClick={() => mensagem.thread && onResponder(mensagem.thread)}
            >
              {t('pages.conversas.pergunta.responder')}
            </Button>
          ) : null}
        </span>
      </div>
    </div>
  )
}

export function CorpoMensagem({ mensagem }: { mensagem: Message }) {
  const { t } = useTranslation()

  if (mensagem.type === 'audio') {
    const duracao = formatarDuracao(mensagem.media_duration_seconds)

    return (
      <>
        <span className="flex items-center gap-2 text-caption font-semibold">
          {t('pages.conversas.audio')}
          {duracao ? (
            <span className="font-normal tabular-nums opacity-70">
              {duracao}
            </span>
          ) : null}
        </span>

        {mensagem.media_url ? (
          <audio
            controls
            preload="none"
            src={mensagem.media_url}
            className="w-full max-w-64"
          />
        ) : null}

        {/* Lacuna 09 — a transcrição da IA já existe no modelo; a v1 não a mostrava. */}
        {mensagem.transcription ? (
          <span className="flex flex-col gap-0.5 rounded-md bg-background/70 p-2">
            <span className="text-caption font-medium opacity-80">
              {t('pages.conversas.transcription')}
            </span>
            <span>{mensagem.transcription}</span>
          </span>
        ) : null}
      </>
    )
  }

  if (mensagem.type === 'image') {
    return (
      <>
        {mensagem.media_url ? (
          <img
            src={mensagem.media_url}
            alt={mensagem.body ?? t('pages.conversas.image')}
            loading="lazy"
            className="max-h-64 w-full rounded-md object-contain"
          />
        ) : (
          <span className="text-caption opacity-70">
            {t('pages.conversas.noPreview')}
          </span>
        )}
        {mensagem.body ? <span>{mensagem.body}</span> : null}
      </>
    )
  }

  // Pergunta num anúncio (Mercado Livre): pública, e sobre um produto — a
  // bolha mostra qual, com o preço de quando ela chegou.
  if (mensagem.type === 'question') {
    return (
      <>
        <span className="text-caption font-semibold">{t('pages.conversas.pergunta.titulo')}</span>
        {mensagem.context ? <AnuncioCitado contexto={mensagem.context} /> : null}
        <span className="whitespace-pre-wrap break-words">{mensagem.body}</span>
      </>
    )
  }

  // Comentário num post do Instagram: é público e não abre a conversa — a
  // bolha diz isso, e leva até a publicação.
  if (mensagem.type === 'comment') {
    return (
      <>
        <span className="text-caption font-semibold">{t('pages.conversas.comentario')}</span>
        <span className="whitespace-pre-wrap break-words">{mensagem.body}</span>
        {mensagem.media_url ? (
          <a
            href={mensagem.media_url}
            target="_blank"
            rel="noreferrer"
            className="text-caption text-primary underline underline-offset-2"
          >
            {t('pages.conversas.verPublicacao')}
          </a>
        ) : null}
      </>
    )
  }

  if (mensagem.type === 'video') {
    return (
      <>
        {mensagem.media_url ? (
          <video controls preload="none" src={mensagem.media_url} className="max-h-64 w-full rounded-md" />
        ) : (
          <span className="text-caption opacity-70">{t('pages.conversas.noPreview')}</span>
        )}
        {mensagem.body ? <span>{mensagem.body}</span> : null}
      </>
    )
  }

  if (mensagem.type === 'document') {
    // O nome do arquivo é o rótulo; a legenda, quando há, vem embaixo. Antes
    // do nome existir, o corpo fazia as duas vezes.
    const rotulo = mensagem.media_name ?? mensagem.body ?? t('pages.conversas.openMedia')
    const legenda = mensagem.media_name ? mensagem.body : undefined
    return (
      <>
        <span className="flex items-center gap-1.5">
          <FileText className="size-4 shrink-0" aria-hidden />
          {mensagem.media_url ? (
            <a
              href={mensagem.media_url}
              target="_blank"
              rel="noreferrer"
              className="break-all text-primary underline underline-offset-2"
            >
              {rotulo}
            </a>
          ) : (
            <span className="break-all">{mensagem.media_name ?? mensagem.body ?? t('pages.conversas.noPreview')}</span>
          )}
        </span>
        {legenda ? <span className="whitespace-pre-wrap break-words">{legenda}</span> : null}
      </>
    )
  }

  return (
    <span className="whitespace-pre-wrap break-words">{mensagem.body}</span>
  )
}
