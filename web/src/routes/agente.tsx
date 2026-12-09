import { useMutation, useQueryClient } from '@tanstack/react-query'
import { createRoute, useNavigate } from '@tanstack/react-router'
import { Plus, RotateCcw, Send } from 'lucide-react'
import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'

import {
  createAgentVersion,
  getGetAgentQueryKey,
  getListAgentToolsQueryKey,
  getListAgentVersionsQueryKey,
  restoreAgentVersion,
  runAgentPlayground,
  updateAgent,
  updateAgentTool,
  useGetAgent,
  useListAgentModels,
  useListAgentTools,
  useListAgentVersions,
} from '@/api/gen/endpoints/agent/agent'
import {
  useListPipelines,
  useListStages,
} from '@/api/gen/endpoints/pipelines/pipelines'
import { useGetSettings } from '@/api/gen/endpoints/settings/settings'
import type {
  Agent,
  AgentModel,
  AgentTool,
  AgentVersion,
  Pipeline,
  PlaygroundResponse,
} from '@/api/gen/model'
import { mensagemDoErro, tentarSalvoNaoImplementado } from '@/api/erros'
import { dados } from '@/api/unwrap'
import { PorQueNaoResponde } from '@/components/agente/por-que-nao-responde'
import { SecaoMcpProdutos } from '@/components/contas/mcp-produtos'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card } from '@/components/ui/card'
import { ConfirmDialog } from '@/components/ui/confirm-dialog'
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { EmptyState } from '@/components/ui/empty-state'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectLabel,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Skeleton } from '@/components/ui/skeleton'
import { Switch } from '@/components/ui/switch'
import { Tabs, TabsList, TabsTrigger } from '@/components/ui/tabs'
import {
  createProduct,
  deleteProduct,
  getListProductsQueryKey,
  updateProduct,
  uploadProductMedia,
  useListProducts,
} from '@/api/gen/endpoints/agent/agent'
import type {
  AgentRitmoResposta,
  Product,
  ProductInput,
  ProductMediaType,
} from '@/api/gen/model'
import { Textarea } from '@/components/ui/textarea'
import { useToast } from '@/components/ui/toast'
import { formatarRelativo } from '@/lib/date'
import { useResolvedAccountId } from '@/lib/use-account-id'
import { useContaSolo } from '@/lib/use-conta-atual'
import { panelRoute } from '@/routes/panel'
import { agenteSearchSchema, type AgenteTab } from '@/routes/search'

/** §2.5 — prompt versionado, comportamento, ferramentas e playground. */
export const agenteRoute = createRoute({
  getParentRoute: () => panelRoute,
  path: '/agente',
  validateSearch: agenteSearchSchema,
  component: AgentePage,
})

const TABS = [
  { value: 'prompt', labelKey: 'pages.agente.tabPrompt' },
  { value: 'comportamento', labelKey: 'pages.agente.tabBehavior' },
  { value: 'ferramentas', labelKey: 'pages.agente.tabTools' },
  { value: 'produtos', labelKey: 'pages.agente.tabProducts' },
  { value: 'playground', labelKey: 'pages.agente.tabPlayground' },
] as const satisfies ReadonlyArray<{ value: AgenteTab; labelKey: string }>

function AgentePage() {
  const { t } = useTranslation()
  const search = agenteRoute.useSearch()
  const navigate = useNavigate({ from: agenteRoute.fullPath })
  const accountId = useResolvedAccountId()

  const agentQuery = useGetAgent(accountId ?? '', {
    query: { enabled: accountId !== null, retry: tentarSalvoNaoImplementado },
  })
  const agent = dados(agentQuery.data)

  return (
    <div className="flex flex-col">
      {/*
        Título e abas ficam PRESOS no topo da área rolável (main, no shell do
        painel — ver panel.tsx). Antes os dois rolavam junto com o conteúdo:
        numa aba comprida (Comportamento com dezenas de etapas, Prompt com o
        histórico de versões) o usuário perdia a barra de abas de vista e
        precisava rolar até o topo só para trocar de aba. O fundo é o mesmo
        bg-canvas do main — não é um cartão flutuante, é o próprio topo da
        página que para de rolar.

        O fundo é bg-canvas, o mesmo do main: os dois são opacos, então o
        conteúdo que rola some atrás do cabeçalho em vez de atravessá-lo.
      */}
      <div className="sticky top-0 z-10 flex flex-col gap-4 border-b border-border bg-canvas px-4 pb-3 pt-4 md:px-6 md:pt-6">
        <div>
          <h1 className="text-xl font-semibold tracking-tight">
            {t('pages.agente.title')}
          </h1>
          <p className="text-callout text-muted-foreground">
            {t('pages.agente.subtitle')}
          </p>
        </div>

        <Tabs
          value={search.tab}
          onValueChange={(value) =>
            void navigate({
              search: (prev) => ({ ...prev, tab: value as AgenteTab }),
              replace: true,
            })
          }
        >
          <TabsList>
            {TABS.map((tab) => (
              <TabsTrigger key={tab.value} value={tab.value}>
                {t(tab.labelKey)}
              </TabsTrigger>
            ))}
          </TabsList>
        </Tabs>
      </div>

      <div className="flex flex-col gap-6 p-4 md:p-6">
        {agentQuery.isPending && accountId !== null ? (
          <Skeleton className="h-64 w-full" />
        ) : !agent ? (
          <EmptyState
            title={t('pages.agente.errorTitle')}
            description={t('pages.agente.errorBody')}
          />
        ) : (
          <>
            {/* Fora das abas de propósito: o motivo de a IA estar muda precisa
                aparecer em qualquer uma delas, não só na que causou. */}
            <PorQueNaoResponde accountId={accountId} agent={agent} />
            {search.tab === 'produtos' && <AbaProdutos accountId={accountId} />}
            {search.tab === 'prompt' && (
              <AbaPrompt accountId={accountId} agent={agent} />
            )}
            {search.tab === 'comportamento' && (
              <AbaComportamento accountId={accountId} agent={agent} />
            )}
            {search.tab === 'ferramentas' && (
              <AbaFerramentas accountId={accountId} />
            )}
            {search.tab === 'playground' && (
              <AbaPlayground accountId={accountId} />
            )}
          </>
        )}
      </div>
    </div>
  )
}

/* ── Prompt + versões ───────────────────────────────────────────────────── */

function AbaPrompt({
  accountId,
  agent,
}: {
  accountId: string | null
  agent: Agent
}) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const { toast } = useToast()
  const [prompt, setPrompt] = useState(agent.system_prompt)
  const [nota, setNota] = useState('')

  const versoesQuery = useListAgentVersions(accountId ?? '', undefined, {
    query: { enabled: accountId !== null, retry: tentarSalvoNaoImplementado },
  })
  const versoes = useMemo(
    () => dados(versoesQuery.data)?.items ?? [],
    [versoesQuery.data],
  )

  const invalidar = () => {
    void queryClient.invalidateQueries({
      queryKey: getGetAgentQueryKey(accountId ?? ''),
    })
    void queryClient.invalidateQueries({
      queryKey: getListAgentVersionsQueryKey(accountId ?? ''),
    })
  }

  const salvarVersao = useMutation({
    mutationFn: () =>
      createAgentVersion(accountId ?? '', {
        body: prompt,
        note: nota || undefined,
      }),
    onSuccess: () => {
      invalidar()
      setNota('')
      toast({ title: t('pages.agente.versionSaved'), tone: 'success' })
    },
    onError: () =>
      toast({ title: t('pages.agente.saveError'), tone: 'destructive' }),
  })

  // Restaurar sobrescreve o que está no editor — o clique só escolhe a versão
  // e a troca espera a confirmação (lacuna 15).
  const [versaoParaRestaurar, setVersaoParaRestaurar] =
    useState<AgentVersion | null>(null)
  const restaurar = useMutation({
    mutationFn: (versionId: string) =>
      restoreAgentVersion(accountId ?? '', versionId),
    onSuccess: (resp) => {
      invalidar()
      const a = dados(resp)
      if (a) setPrompt(a.system_prompt)
      setVersaoParaRestaurar(null)
      toast({ title: t('pages.agente.versionRestored'), tone: 'success' })
    },
    onError: () =>
      toast({ title: t('pages.agente.saveError'), tone: 'destructive' }),
  })

  return (
    <div className="grid gap-4 lg:grid-cols-[1fr_minmax(0,20rem)]">
      <Card className="flex flex-col gap-3 p-4">
        <Label htmlFor="prompt">{t('pages.agente.systemPrompt')}</Label>
        <Textarea
          id="prompt"
          value={prompt}
          onChange={(e) => setPrompt(e.target.value)}
          rows={16}
          className="font-mono text-callout"
        />
        <div className="flex flex-wrap items-end gap-2">
          <div className="flex flex-1 flex-col gap-1.5">
            <Label htmlFor="nota">{t('pages.agente.versionNote')}</Label>
            <Input
              id="nota"
              value={nota}
              onChange={(e) => setNota(e.target.value)}
              placeholder={t('pages.agente.versionNotePlaceholder')}
            />
          </div>
          <Button
            disabled={salvarVersao.isPending || prompt.trim() === ''}
            onClick={() => salvarVersao.mutate()}
          >
            {salvarVersao.isPending
              ? t('common.saving')
              : t('pages.agente.saveVersion')}
          </Button>
        </div>
      </Card>

      <Card className="flex flex-col">
        <div className="border-b px-4 py-3 text-body font-semibold">
          {t('pages.agente.history')}
        </div>
        {versoes.length === 0 ? (
          <p className="px-4 py-6 text-callout text-muted-foreground">
            {t('pages.agente.noVersions')}
          </p>
        ) : (
          <ul className="divide-y">
            {versoes.map((v) => (
              <li key={v.id} className="flex items-start gap-2 px-4 py-3">
                <div className="min-w-0 flex-1">
                  <div className="flex items-center gap-2">
                    <span className="text-callout font-medium">
                      v{v.version}
                    </span>
                    {v.is_current ? (
                      <Badge tone="primary">{t('pages.agente.current')}</Badge>
                    ) : null}
                  </div>
                  {v.note ? (
                    <div className="truncate text-caption text-muted-foreground">
                      {v.note}
                    </div>
                  ) : null}
                  <div className="text-caption text-muted-foreground">
                    {[v.author_name, formatarRelativo(v.created_at)]
                      .filter(Boolean)
                      .join(' · ')}
                  </div>
                </div>
                {!v.is_current ? (
                  <Button
                    size="sm"
                    variant="ghost"
                    disabled={restaurar.isPending}
                    onClick={() => setVersaoParaRestaurar(v)}
                  >
                    <RotateCcw className="size-3.5" />
                    {t('pages.agente.restore')}
                  </Button>
                ) : null}
              </li>
            ))}
          </ul>
        )}
      </Card>

      <ConfirmDialog
        open={versaoParaRestaurar !== null}
        onOpenChange={(aberto) => {
          if (!aberto) setVersaoParaRestaurar(null)
        }}
        title={t('pages.agente.restoreTitle', {
          versao: versaoParaRestaurar?.version ?? 0,
        })}
        description={t('pages.agente.restoreBody', {
          versao: versaoParaRestaurar?.version ?? 0,
        })}
        confirmLabel={t('pages.agente.restore')}
        pending={restaurar.isPending}
        onConfirm={() => {
          if (versaoParaRestaurar) restaurar.mutate(versaoParaRestaurar.id)
        }}
      />
    </div>
  )
}

/* ── Comportamento ──────────────────────────────────────────────────────── */

function AbaComportamento({
  accountId,
  agent,
}: {
  accountId: string | null
  agent: Agent
}) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const { toast } = useToast()

  const modelosQuery = useListAgentModels(accountId ?? '', {
    query: { enabled: accountId !== null, retry: tentarSalvoNaoImplementado },
  })
  const modelos = dados(modelosQuery.data)?.models ?? []
  const settings = dados(
    useGetSettings(accountId ?? '', {
      query: { enabled: accountId !== null, retry: tentarSalvoNaoImplementado },
    }).data,
  )

  const inicial = useMemo(
    () => ({
      active: agent.active,
      model: agent.model,
      temperature: agent.temperature,
      debounce_seconds: agent.debounce_seconds,
      max_tool_calls: agent.max_tool_calls,
      business_start: agent.business_start ?? '08:00',
      business_end: agent.business_end ?? '19:00',
      opt_out_words: agent.opt_out_words.join(', '),
      responder_fora_do_horario: agent.responder_fora_do_horario ?? false,
      ignorar_fala_automatica: agent.ignorar_fala_automatica ?? false,
      ritmo_resposta: (agent.ritmo_resposta ??
        'instantaneo') as AgentRitmoResposta,
      max_tokens_resposta: agent.max_tokens_resposta ?? 0,
    }),
    [agent],
  )
  const [form, setForm] = useState(inicial)

  /*
   * As etapas atendidas moravam num bloco com o PRÓPRIO botão de salvar, no
   * meio do cartão — dois "Salvar" na mesma aba, e quem mudava as duas coisas
   * salvava uma e perdia a outra. Agora é um estado só e um botão só.
   */
  const etapasIniciais = useMemo(
    () => [...(agent.allowed_stages ?? [])].sort().join(','),
    [agent.allowed_stages],
  )
  const [etapas, setEtapas] = useState<Set<string>>(
    () => new Set(agent.allowed_stages ?? []),
  )
  const mudouEtapas = [...etapas].sort().join(',') !== etapasIniciais
  const mudouForm = (Object.keys(inicial) as Array<keyof typeof inicial>).some(
    (k) => form[k] !== inicial[k],
  )
  const temMudanca = mudouForm || mudouEtapas

  const salvar = useMutation({
    mutationFn: () =>
      updateAgent(accountId ?? '', {
        allowed_stages: Array.from(etapas),
        active: form.active,
        model: form.model,
        temperature: form.temperature,
        debounce_seconds: form.debounce_seconds,
        max_tool_calls: form.max_tool_calls,
        business_start: form.business_start,
        business_end: form.business_end,
        opt_out_words: form.opt_out_words
          .split(',')
          .map((s) => s.trim())
          .filter(Boolean),
        responder_fora_do_horario: form.responder_fora_do_horario,
        ignorar_fala_automatica: form.ignorar_fala_automatica,
        ritmo_resposta: form.ritmo_resposta,
        max_tokens_resposta: form.max_tokens_resposta,
      }),
    onSuccess: () => {
      void queryClient.invalidateQueries({
        queryKey: getGetAgentQueryKey(accountId ?? ''),
      })
      toast({ title: t('pages.agente.saved'), tone: 'success' })
    },
    // O 409 de trocar para a DeepSeek sem chave diz o que fazer — mostrá-lo é
    // melhor que o "não salvou" genérico.
    onError: (erro) =>
      toast({
        title: mensagemDoErro(erro) ?? t('pages.agente.saveError'),
        tone: 'destructive',
      }),
  })

  const opcoesModelo: AgentModel[] =
    modelos.length > 0 ? modelos : [{ id: agent.model, label: agent.model }]
  // Sem provedor (o modelo gravado quando a lista não veio) é OpenAI: é o que
  // ele era antes de existirem os outros.
  const doProvedor = (p: 'openai' | 'deepseek' | 'hermes') =>
    opcoesModelo.filter((m) => (m.provider ?? 'openai') === p)
  const naDeepseek = form.model.startsWith('deepseek-')
  const noHermes = form.model.startsWith('hermes/')
  const deepseekLiberada = settings?.deepseek_configured ?? false

  return (
    <div className="flex max-w-2xl flex-col gap-6">
      <Card className="flex flex-col gap-5 p-5">
        <label className="flex items-center gap-2 text-callout">
          <Switch
            checked={form.active}
            onCheckedChange={(v) => setForm({ ...form, active: v })}
          />
          {t('pages.agente.active')}
        </label>

        <div className="flex flex-col gap-1.5">
          <Label>{t('pages.agente.model')}</Label>
          <Select
            value={form.model}
            onValueChange={(v) => setForm({ ...form, model: v })}
          >
            <SelectTrigger className="max-w-xs">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectGroup>
                <SelectLabel>OpenAI</SelectLabel>
                {doProvedor('openai').map((m) => (
                  <SelectItem key={m.id} value={m.id}>
                    {m.label ?? m.id}
                  </SelectItem>
                ))}
              </SelectGroup>
              {doProvedor('deepseek').length > 0 ? (
                <SelectGroup>
                  <SelectLabel>
                    {deepseekLiberada
                      ? 'DeepSeek'
                      : `DeepSeek — ${t('pages.agente.deepseekPrecisaChave')}`}
                  </SelectLabel>
                  {doProvedor('deepseek').map((m) => (
                    <SelectItem
                      key={m.id}
                      value={m.id}
                      // Sem chave o servidor recusa a troca; o modelo que a
                      // conta JÁ usa fica selecionável para não sumir da tela.
                      disabled={!deepseekLiberada && m.id !== agent.model}
                    >
                      {m.label ?? m.id}
                    </SelectItem>
                  ))}
                </SelectGroup>
              ) : null}
              {/* O servidor só manda os do Hermes com a integração ligada. */}
              {doProvedor('hermes').length > 0 ? (
                <SelectGroup>
                  <SelectLabel>{t('pages.agente.hermesGrupo')}</SelectLabel>
                  {doProvedor('hermes').map((m) => (
                    <SelectItem key={m.id} value={m.id}>
                      {m.label ?? m.id}
                    </SelectItem>
                  ))}
                </SelectGroup>
              ) : null}
            </SelectContent>
          </Select>
          {noHermes ? (
            <p role="note" className="max-w-xl rounded-md border border-border p-2.5 text-caption text-muted-foreground">
              {t('pages.agente.hermesAviso')}
            </p>
          ) : null}
          {naDeepseek ? (
            <p
              role="note"
              className="max-w-xl rounded-md border border-warning/40 bg-warning-subtle p-2.5 text-caption text-warning"
            >
              {t('pages.agente.deepseekAviso')}
            </p>
          ) : null}
        </div>

        <div className="grid gap-4 sm:grid-cols-2">
          <div className="flex flex-col gap-1.5">
            <Label htmlFor="temp">
              {t('pages.agente.temperature')}: {form.temperature.toFixed(1)}
            </Label>
            <input
              id="temp"
              type="range"
              min={0}
              max={2}
              step={0.1}
              value={form.temperature}
              onChange={(e) =>
                setForm({ ...form, temperature: Number(e.target.value) })
              }
            />
          </div>
          <div className="flex flex-col gap-1.5">
            <Label htmlFor="debounce">{t('pages.agente.debounce')}</Label>
            <Input
              id="debounce"
              type="number"
              min={0}
              value={form.debounce_seconds}
              onChange={(e) =>
                setForm({ ...form, debounce_seconds: Number(e.target.value) })
              }
            />
          </div>
          <div className="flex flex-col gap-1.5">
            <Label htmlFor="maxtools">{t('pages.agente.maxToolCalls')}</Label>
            <Input
              id="maxtools"
              type="number"
              min={0}
              value={form.max_tool_calls}
              onChange={(e) =>
                setForm({ ...form, max_tool_calls: Number(e.target.value) })
              }
            />
          </div>
          <div className="flex gap-3">
            <div className="flex flex-col gap-1.5">
              <Label htmlFor="bstart">{t('pages.agente.businessStart')}</Label>
              <Input
                id="bstart"
                type="time"
                value={form.business_start}
                onChange={(e) =>
                  setForm({ ...form, business_start: e.target.value })
                }
              />
            </div>
            <div className="flex flex-col gap-1.5">
              <Label htmlFor="bend">{t('pages.agente.businessEnd')}</Label>
              <Input
                id="bend"
                type="time"
                value={form.business_end}
                onChange={(e) =>
                  setForm({ ...form, business_end: e.target.value })
                }
              />
            </div>
          </div>
        </div>

        {/* Fora do horário: a resposta não é jogada fora, fica para a
            abertura seguinte. Desligado por padrão. */}
        <div className="flex items-start justify-between gap-3 rounded-md border p-3">
          <div className="flex flex-col gap-0.5">
            <Label htmlFor="fora-horario">
              {t('pages.agente.outsideHours')}
            </Label>
            <p className="text-caption text-muted-foreground">
              {t('pages.agente.outsideHoursHint')}
            </p>
          </div>
          <Switch
            id="fora-horario"
            checked={form.responder_fora_do_horario}
            onCheckedChange={(v) =>
              setForm({ ...form, responder_fora_do_horario: v })
            }
          />
        </div>

        {/* Fala da equipe pausa a IA. Esta exceção é só para a conta que tem
            robô no mesmo número (o Salesbot do Kommo): ligada, fala repetida
            em várias conversas não pausa — e resposta pronta da equipe
            também não. Desligada por padrão. */}
        <div className="flex items-start justify-between gap-3 rounded-md border p-3">
          <div className="flex flex-col gap-0.5">
            <Label htmlFor="fala-automatica">
              {t('pages.agente.ignoreChannelBot')}
            </Label>
            <p className="text-caption text-muted-foreground">
              {t('pages.agente.ignoreChannelBotHint')}
            </p>
          </div>
          <Switch
            id="fala-automatica"
            checked={form.ignorar_fala_automatica}
            onCheckedChange={(v) =>
              setForm({ ...form, ignorar_fala_automatica: v })
            }
          />
        </div>

        <div className="flex flex-col gap-1.5">
          <Label htmlFor="ritmo">{t('pages.agente.pace')}</Label>
          <Select
            value={form.ritmo_resposta}
            onValueChange={(v) =>
              setForm({ ...form, ritmo_resposta: v as AgentRitmoResposta })
            }
          >
            <SelectTrigger id="ritmo" className="w-56">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="instantaneo">
                {t('pages.agente.paceInstant')}
              </SelectItem>
              <SelectItem value="natural">
                {t('pages.agente.paceNatural')}
              </SelectItem>
              <SelectItem value="calmo">
                {t('pages.agente.paceCalm')}
              </SelectItem>
            </SelectContent>
          </Select>
          <p className="text-caption text-muted-foreground">
            {t('pages.agente.paceHint')}
          </p>
        </div>

        <div className="flex flex-col gap-1.5">
          <Label htmlFor="maxtokens">{t('pages.agente.maxTokens')}</Label>
          <Input
            id="maxtokens"
            type="number"
            min={0}
            max={4000}
            className="w-56"
            value={form.max_tokens_resposta}
            onChange={(e) =>
              setForm({ ...form, max_tokens_resposta: Number(e.target.value) })
            }
          />
          <p className="text-caption text-muted-foreground">
            {t('pages.agente.maxTokensHint')}
          </p>
        </div>

        <div className="flex flex-col gap-1.5">
          <Label htmlFor="optout">{t('pages.agente.optOutWords')}</Label>
          <Input
            id="optout"
            value={form.opt_out_words}
            onChange={(e) =>
              setForm({ ...form, opt_out_words: e.target.value })
            }
            placeholder="parar, sair, cancelar"
          />
          <p className="text-caption text-muted-foreground">
            {t('pages.agente.optOutHint')}
          </p>
        </div>

        <EtapasDoAgente
          accountId={accountId}
          sel={etapas}
          onToggle={(id, on) =>
            setEtapas((atual) => {
              const proximo = new Set(atual)
              if (on) proximo.add(id)
              else proximo.delete(id)
              return proximo
            })
          }
          onLimpar={() => setEtapas(new Set())}
        />

        <div className="flex items-center gap-3 border-t border-border pt-4">
          <Button
            disabled={!temMudanca || salvar.isPending}
            onClick={() => salvar.mutate()}
          >
            {salvar.isPending ? t('common.saving') : t('pages.agente.saveChanges')}
          </Button>
          {temMudanca && !salvar.isPending ? (
            <span className="text-caption text-muted-foreground">
              {t('pages.agente.unsavedChanges')}
            </span>
          ) : null}
        </div>
      </Card>
    </div>
  )
}

/**
 * Em quais etapas a IA responde. Mesmo desenho visual de EtapasMover (o
 * seletor de etapas do mover_card), mas controlado pela aba: allowed_stages é
 * campo do Agent e sai no mesmo "Salvar alterações" — e sem nota por etapa: aqui é só
 * "responde" ou "não responde", não um critério a escrever.
 *
 * Vazio é o estado inicial de toda conta e SIGNIFICA "sem restrição" — o
 * oposto do mover_card, onde vazio desliga a ferramenta. Por isso o botão de
 * limpar é "Remover restrição", não "desmarcar tudo": é a ação que devolve o
 * agente ao comportamento de sempre.
 */
function EtapasDoAgente({
  accountId,
  sel,
  onToggle,
  onLimpar,
}: {
  accountId: string | null
  sel: Set<string>
  onToggle: (id: string, on: boolean) => void
  onLimpar: () => void
}) {
  const { t } = useTranslation()

  const funisQuery = useListPipelines(accountId ?? '', {
    query: { enabled: accountId !== null, retry: tentarSalvoNaoImplementado },
  })
  const funis = useMemo(() => dados(funisQuery.data) ?? [], [funisQuery.data])

  return (
    <div className="rounded-md border border-border bg-canvas p-3">
      <div className="flex items-center justify-between gap-2">
        <p className="text-caption font-medium">
          {t('pages.agente.stagesTitle')}
        </p>
        {sel.size > 0 ? (
          <Button size="sm" variant="ghost" onClick={onLimpar}>
            {t('pages.agente.stagesClear')}
          </Button>
        ) : null}
      </div>
      <p className="mt-0.5 text-caption text-muted-foreground">
        {t('pages.agente.stagesHint')}
      </p>
      {sel.size === 0 ? (
        <p className="mt-2 text-caption font-medium text-muted-foreground">
          {t('pages.agente.stagesNone')}
        </p>
      ) : null}
      <div className="mt-2 flex flex-col gap-3">
        {funis.map((f) => (
          <FunilEtapasSimples
            key={f.id}
            accountId={accountId}
            funil={f}
            sel={sel}
            onToggle={onToggle}
          />
        ))}
      </div>
    </div>
  )
}

function FunilEtapasSimples({
  accountId,
  funil,
  sel,
  onToggle,
}: {
  accountId: string | null
  funil: Pipeline
  sel: Set<string>
  onToggle: (id: string, on: boolean) => void
}) {
  const query = useListStages(accountId ?? '', funil.id, {
    query: { enabled: accountId !== null, retry: tentarSalvoNaoImplementado },
  })
  const etapas = useMemo(() => dados(query.data) ?? [], [query.data])
  if (etapas.length === 0) return null

  return (
    <div>
      <p className="text-caption font-semibold text-muted-foreground">
        {funil.name}
      </p>
      <ul className="mt-1 flex flex-col gap-1.5">
        {etapas.map((e) => (
          <li key={e.id}>
            <label className="flex items-center gap-2 text-callout">
              <input
                type="checkbox"
                checked={sel.has(e.id)}
                onChange={(ev) => onToggle(e.id, ev.target.checked)}
                className="size-4 accent-primary"
              />
              <span>{e.name}</span>
            </label>
          </li>
        ))}
      </ul>
    </div>
  )
}

/* ── Ferramentas ────────────────────────────────────────────────────────── */

function AbaFerramentas({ accountId }: { accountId: string | null }) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const { toast } = useToast()
  const solo = useContaSolo()

  const query = useListAgentTools(accountId ?? '', {
    query: { enabled: accountId !== null, retry: tentarSalvoNaoImplementado },
  })
  const ferramentas = useMemo(() => dados(query.data) ?? [], [query.data])

  // Editor de descrição: uma ferramenta por vez, com o rascunho local.
  const [editando, setEditando] = useState<string | null>(null)
  const [rascunho, setRascunho] = useState('')

  const salvar = useMutation({
    mutationFn: (v: {
      name: string
      body: { enabled?: boolean; description?: string }
    }) => updateAgentTool(accountId ?? '', v.name, v.body),
    onSuccess: (_resp, v) => {
      void queryClient.invalidateQueries({
        queryKey: getListAgentToolsQueryKey(accountId ?? ''),
      })
      if (v.body.description !== undefined) {
        setEditando(null)
        toast({
          title:
            v.body.description === ''
              ? t('pages.agente.toolRestored')
              : t('pages.agente.toolSaved'),
        })
      }
    },
    onError: () =>
      toast({ title: t('pages.agente.toolError'), tone: 'destructive' }),
  })

  if (query.isPending && accountId !== null) {
    return <Skeleton className="h-64 w-full" />
  }

  return (
    <div className="flex flex-col gap-3">
      <p className="text-caption text-muted-foreground">
        {t('pages.agente.toolsHint')}
      </p>
      <Card>
        <ul className="divide-y">
          {ferramentas.map((f: AgentTool) => {
            const semKommo = solo && f.writes
            const emEdicao = editando === f.name
            return (
              <li key={f.name} className="flex items-start gap-3 px-4 py-3">
                <Switch
                  checked={f.enabled}
                  disabled={salvar.isPending || semKommo}
                  onCheckedChange={(v) =>
                    salvar.mutate({ name: f.name, body: { enabled: v } })
                  }
                />
                <div className="min-w-0 flex-1">
                  <div className="flex flex-wrap items-center gap-2">
                    <span className="text-callout font-medium">{f.label}</span>
                    {f.writes ? (
                      <Badge tone="warning">{t('pages.agente.writes')}</Badge>
                    ) : null}
                    {semKommo ? (
                      <Badge tone="neutral">
                        {t('pages.agente.toolNeedsKommo')}
                      </Badge>
                    ) : null}
                    {/* Ligada e mesmo assim não oferecida ao modelo. Sem este
                        aviso a chave verde mentia: o operador esperava a IA usar
                        a ferramenta e nada acontecia, sem nenhum sinal. */}
                    {f.enabled && f.offered === false && !semKommo ? (
                      <Badge tone="warning">
                        {t('pages.agente.toolNotOffered')}
                      </Badge>
                    ) : null}
                  </div>
                  {f.enabled && f.offered === false && f.unavailable_reason ? (
                    <p className="mt-1 text-caption text-warning">
                      {f.unavailable_reason}
                    </p>
                  ) : null}

                  {emEdicao ? (
                    <div className="mt-2 flex flex-col gap-2">
                      <Textarea
                        rows={3}
                        value={rascunho}
                        onChange={(e) => setRascunho(e.target.value)}
                        placeholder={f.default_description}
                        aria-label={t('pages.agente.toolDescription')}
                      />
                      <div className="flex flex-wrap items-center gap-2">
                        <Button
                          size="sm"
                          disabled={salvar.isPending || rascunho.trim() === ''}
                          onClick={() =>
                            salvar.mutate({
                              name: f.name,
                              body: { description: rascunho },
                            })
                          }
                        >
                          {t('pages.agente.toolSave')}
                        </Button>
                        <Button
                          size="sm"
                          variant="ghost"
                          onClick={() => setEditando(null)}
                        >
                          {t('common.cancel')}
                        </Button>
                      </div>
                    </div>
                  ) : (
                    <>
                      <p className="text-caption text-muted-foreground">
                        {f.description}
                      </p>
                      <div className="mt-1 flex flex-wrap items-center gap-3">
                        <button
                          type="button"
                          className="text-caption font-medium text-primary hover:underline"
                          onClick={() => {
                            setEditando(f.name)
                            setRascunho(f.description)
                          }}
                        >
                          {t('pages.agente.toolEdit')}
                        </button>
                        {f.description !== f.default_description ? (
                          <button
                            type="button"
                            className="text-caption text-muted-foreground hover:underline"
                            disabled={salvar.isPending}
                            onClick={() =>
                              salvar.mutate({
                                name: f.name,
                                body: { description: '' },
                              })
                            }
                          >
                            {t('pages.agente.toolRestore')}
                          </button>
                        ) : null}
                      </div>
                    </>
                  )}

                  {f.name === 'mover_card' && f.enabled && !semKommo ? (
                    <EtapasMover accountId={accountId} tool={f} />
                  ) : null}
                </div>
              </li>
            )
          })}
        </ul>
      </Card>
    </div>
  )
}

/**
 * Seletor das etapas para as quais a IA pode mover o card, cada uma com uma
 * observação (o critério que o modelo lê). Vazio = a IA não move — é o freio do
 * "bagunçando o CRM". Vale para a tool na conversa E para a reavaliação de ficha.
 */
function EtapasMover({
  accountId,
  tool,
}: {
  accountId: string | null
  tool: AgentTool
}) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const { toast } = useToast()

  // stage_id → observação, iniciado do que já está salvo.
  const [sel, setSel] = useState<Record<string, string>>(() =>
    Object.fromEntries(
      (tool.allowed_stages ?? []).map((e) => [e.stage_id, e.note ?? '']),
    ),
  )
  const [sujo, setSujo] = useState(false)

  const funisQuery = useListPipelines(accountId ?? '', {
    query: { enabled: accountId !== null, retry: tentarSalvoNaoImplementado },
  })
  const funis = useMemo(() => dados(funisQuery.data) ?? [], [funisQuery.data])

  const salvar = useMutation({
    mutationFn: () =>
      updateAgentTool(accountId ?? '', 'mover_card', {
        allowed_stages: Object.entries(sel).map(([stage_id, note]) => ({
          stage_id,
          note,
        })),
      }),
    onSuccess: () => {
      setSujo(false)
      void queryClient.invalidateQueries({
        queryKey: getListAgentToolsQueryKey(accountId ?? ''),
      })
      toast({ title: t('pages.agente.moverSaved') })
    },
    onError: () =>
      toast({ title: t('pages.agente.toolError'), tone: 'destructive' }),
  })

  const alternar = (id: string, on: boolean) => {
    setSel((s) => {
      const n = { ...s }
      if (on) n[id] = n[id] ?? ''
      else delete n[id]
      return n
    })
    setSujo(true)
  }
  const anotar = (id: string, nota: string) => {
    setSel((s) => ({ ...s, [id]: nota }))
    setSujo(true)
  }

  return (
    <div className="mt-3 rounded-md border border-border bg-canvas p-3">
      <div className="flex items-center justify-between gap-2">
        <p className="text-caption font-medium">
          {t('pages.agente.moverTitle')}
        </p>
        <Button
          size="sm"
          disabled={!sujo || salvar.isPending}
          onClick={() => salvar.mutate()}
        >
          {t('pages.agente.toolSave')}
        </Button>
      </div>
      <p className="mt-0.5 text-caption text-muted-foreground">
        {t('pages.agente.moverHint')}
      </p>
      {Object.keys(sel).length === 0 ? (
        <p className="mt-2 text-caption font-medium text-warning">
          {t('pages.agente.moverEmpty')}
        </p>
      ) : null}
      <div className="mt-2 flex flex-col gap-3">
        {funis.map((f) => (
          <FunilEtapas
            key={f.id}
            accountId={accountId}
            funil={f}
            sel={sel}
            onToggle={alternar}
            onNota={anotar}
          />
        ))}
      </div>
    </div>
  )
}

function FunilEtapas({
  accountId,
  funil,
  sel,
  onToggle,
  onNota,
}: {
  accountId: string | null
  funil: Pipeline
  sel: Record<string, string>
  onToggle: (id: string, on: boolean) => void
  onNota: (id: string, nota: string) => void
}) {
  const { t } = useTranslation()
  const query = useListStages(accountId ?? '', funil.id, {
    query: { enabled: accountId !== null, retry: tentarSalvoNaoImplementado },
  })
  const etapas = useMemo(() => dados(query.data) ?? [], [query.data])
  if (etapas.length === 0) return null

  return (
    <div>
      <p className="text-caption font-semibold text-muted-foreground">
        {funil.name}
      </p>
      <ul className="mt-1 flex flex-col gap-1.5">
        {etapas.map((e) => {
          const on = e.id in sel
          return (
            <li key={e.id} className="flex flex-col gap-1">
              <label className="flex items-center gap-2 text-callout">
                <input
                  type="checkbox"
                  checked={on}
                  onChange={(ev) => onToggle(e.id, ev.target.checked)}
                  className="size-4 accent-primary"
                />
                <span>{e.name}</span>
              </label>
              {on ? (
                <Input
                  value={sel[e.id] ?? ''}
                  onChange={(ev) => onNota(e.id, ev.target.value)}
                  placeholder={t('pages.agente.moverNotePlaceholder')}
                  className="ml-6 h-8 text-caption"
                  maxLength={500}
                  aria-label={t('pages.agente.moverNoteLabel', {
                    stage: e.name,
                  })}
                />
              ) : null}
            </li>
          )
        })}
      </ul>
    </div>
  )
}

/* ── Playground ─────────────────────────────────────────────────────────── */

function AbaPlayground({ accountId }: { accountId: string | null }) {
  const { t } = useTranslation()
  const [mensagem, setMensagem] = useState('')
  const [resposta, setResposta] = useState<PlaygroundResponse | null>(null)

  const rodar = useMutation({
    mutationFn: () =>
      runAgentPlayground(accountId ?? '', {
        messages: [{ role: 'user', content: mensagem }],
      }),
    onSuccess: (resp) => {
      const r = dados(resp)
      if (r) setResposta(r)
    },
  })

  return (
    <div className="flex max-w-2xl flex-col gap-4">
      <Card className="flex flex-col gap-3 p-4">
        <Label htmlFor="msg">{t('pages.agente.playgroundMessage')}</Label>
        <Textarea
          id="msg"
          value={mensagem}
          onChange={(e) => setMensagem(e.target.value)}
          rows={3}
          placeholder={t('pages.agente.playgroundPlaceholder')}
        />
        <div>
          <Button
            disabled={rodar.isPending || mensagem.trim() === ''}
            onClick={() => rodar.mutate()}
          >
            <Send className="size-4" />
            {rodar.isPending
              ? t('pages.agente.running')
              : t('pages.agente.run')}
          </Button>
        </div>
      </Card>

      {rodar.error ? (
        <Card className="p-4 text-callout text-destructive">
          {t('pages.agente.runError')}
        </Card>
      ) : resposta ? (
        <Card className="flex flex-col gap-2 p-4">
          <div className="text-caption font-medium text-muted-foreground">
            {t('pages.agente.reply')}
          </div>
          <p className="whitespace-pre-wrap text-callout">{resposta.reply}</p>
          <div className="flex flex-wrap gap-3 border-t pt-2 text-caption text-muted-foreground">
            {resposta.model ? <span>{resposta.model}</span> : null}
            {resposta.tokens_in != null ? (
              <span>
                {t('pages.agente.tokensIn', { count: resposta.tokens_in })}
              </span>
            ) : null}
            {resposta.tokens_out != null ? (
              <span>
                {t('pages.agente.tokensOut', { count: resposta.tokens_out })}
              </span>
            ) : null}
          </div>
        </Card>
      ) : null}
    </div>
  )
}

/* ── Produtos ───────────────────────────────────────────────────────────── */

/**
 * Catálogo do que a IA pode MOSTRAR ao lead.
 *
 * A descrição não é rótulo: é o texto que o modelo lê para decidir quando
 * enviar, do mesmo jeito que a descrição de uma ferramenta. A tela diz isso,
 * porque um catálogo com descrições como "foto 1" faz a IA nunca acertar a hora.
 */
function AbaProdutos({ accountId }: { accountId: string | null }) {
  const { t } = useTranslation()
  const { toast } = useToast()
  const queryClient = useQueryClient()
  const [editando, setEditando] = useState<
    (ProductInput & { id?: string }) | null
  >(null)
  const [excluindo, setExcluindo] = useState<Product | null>(null)
  const [enviando, setEnviando] = useState(false)

  // O upload é uma chamada à parte: guarda o arquivo e devolve a chave, que
  // segue com o produto no salvar. Assim um arquivo trocado e não salvo não
  // altera o produto que está no ar.
  const subirArquivo = async (arquivo: File) => {
    if (!accountId || !editando) return
    setEnviando(true)
    try {
      const r = await uploadProductMedia(accountId, { file: arquivo })
      const dado = dados(r)
      if (dado) {
        setEditando({
          ...editando,
          media_key: dado.media_key,
          media_name: dado.media_name,
          media_url: undefined,
        })
      }
    } catch {
      toast({
        title: t('pages.agente.productUploadError'),
        tone: 'destructive',
      })
    } finally {
      setEnviando(false)
    }
  }

  const query = useListProducts(accountId ?? '', {
    query: { enabled: accountId !== null, retry: tentarSalvoNaoImplementado },
  })
  const produtos = useMemo(() => dados(query.data)?.items ?? [], [query.data])

  const invalidar = () =>
    void queryClient.invalidateQueries({
      queryKey: getListProductsQueryKey(accountId ?? ''),
    })

  const salvar = useMutation({
    mutationFn: async (p: ProductInput & { id?: string }) => {
      if (p.id) {
        await updateProduct(accountId ?? '', p.id, p)
        return
      }
      await createProduct(accountId ?? '', p)
    },
    onSuccess: () => {
      invalidar()
      setEditando(null)
    },
    onError: () =>
      toast({ title: t('pages.agente.productSaveError'), tone: 'destructive' }),
  })

  const excluir = useMutation({
    mutationFn: (id: string) => deleteProduct(accountId ?? '', id),
    onSuccess: () => {
      invalidar()
      setExcluindo(null)
    },
    onError: () =>
      toast({ title: t('pages.agente.productSaveError'), tone: 'destructive' }),
  })

  const novo = (): ProductInput => ({
    name: '',
    description: '',
    media_type: 'image',
    media_url: '',
    active: true,
  })

  return (
    <div className="flex flex-col gap-3">
      <SecaoMcpProdutos accountId={accountId} />

      <p className="text-caption text-muted-foreground">
        {t('pages.agente.productsHint')}
      </p>

      {query.isPending && accountId !== null ? (
        <Skeleton className="h-32 w-full" />
      ) : produtos.length === 0 ? (
        <EmptyState
          title={t('pages.agente.productsEmptyTitle')}
          description={t('pages.agente.productsEmptyBody')}
        />
      ) : (
        <Card>
          <ul className="divide-y">
            {produtos.map((p: Product) => (
              <li key={p.id} className="flex items-start gap-3 px-4 py-3">
                <div className="min-w-0 flex-1">
                  <div className="flex flex-wrap items-center gap-2">
                    <span className="text-callout font-medium">{p.name}</span>
                    <Badge tone="neutral">
                      {t(`pages.agente.media.${p.media_type}`)}
                    </Badge>
                    {!p.active ? (
                      <Badge tone="warning">{t('common.inactive')}</Badge>
                    ) : null}
                  </div>
                  <p className="mt-1 text-caption text-muted-foreground">
                    {p.description}
                  </p>
                  {/* Arquivo guardado por nós não tem URL: o que identifica é o
                      nome. Mostrar media_url aqui deixava a linha VAZIA para todo
                      produto enviado pelo painel — e sem como saber qual arquivo
                      está preso a qual produto. */}
                  <p className="mt-1 truncate text-caption text-muted-foreground">
                    {p.media_name ||
                      p.media_url ||
                      t('pages.agente.productNoFile')}
                  </p>
                </div>
                <div className="flex gap-2">
                  <Button
                    size="sm"
                    variant="ghost"
                    onClick={() =>
                      setEditando({
                        id: p.id,
                        name: p.name,
                        description: p.description,
                        media_type: p.media_type,
                        media_url: p.media_url,
                        media_name: p.media_name,
                        caption: p.caption,
                        file_name: p.file_name,
                        active: p.active,
                      })
                    }
                  >
                    {t('common.edit')}
                  </Button>
                  <Button
                    size="sm"
                    variant="ghost"
                    onClick={() => setExcluindo(p)}
                  >
                    {t('common.delete')}
                  </Button>
                </div>
              </li>
            ))}
          </ul>
        </Card>
      )}

      <Button
        size="sm"
        variant="outline"
        className="self-start"
        onClick={() => setEditando(novo())}
      >
        <Plus className="size-4" />
        {t('pages.agente.productAdd')}
      </Button>

      {editando ? (
        <DialogoProduto
          rascunho={editando}
          enviando={enviando}
          pendente={salvar.isPending}
          onMudar={setEditando}
          onArquivo={subirArquivo}
          onCancelar={() => setEditando(null)}
          onSalvar={() => salvar.mutate(editando)}
        />
      ) : null}

      {/* Excluir apagava com um clique. Com catálogo grande, o botão de excluir
          fica a poucos pixels do de editar — lacuna 15. */}
      <ConfirmDialog
        open={excluindo !== null}
        onOpenChange={(o) => !o && setExcluindo(null)}
        title={t('pages.agente.productDeleteTitle')}
        description={`${excluindo?.name ?? ''} — ${t('pages.agente.productDeleteBody')}`}
        confirmLabel={t('common.delete')}
        pending={excluir.isPending}
        onConfirm={() => excluindo && excluir.mutate(excluindo.id)}
      />
    </div>
  )
}

/**
 * O produto num diálogo, e não num formulário no fim da página.
 *
 * Com catálogo grande — a primeira conta a usar isto tem 21 produtos — clicar
 * em "Editar" na décima linha abria o formulário abaixo da lista inteira, fora
 * da tela. Quem clicava não via nada acontecer.
 */
function DialogoProduto({
  rascunho,
  enviando,
  pendente,
  onMudar,
  onArquivo,
  onCancelar,
  onSalvar,
}: {
  rascunho: ProductInput & { id?: string }
  enviando: boolean
  pendente: boolean
  onMudar: (p: ProductInput & { id?: string }) => void
  onArquivo: (a: File) => void
  onCancelar: () => void
  onSalvar: () => void
}) {
  const { t } = useTranslation()
  const podeSalvar = rascunho.name.trim() !== '' && !enviando

  return (
    <Dialog open onOpenChange={(o) => !o && onCancelar()}>
      <DialogContent className="max-w-xl">
        <DialogHeader>
          <DialogTitle>
            {rascunho.id
              ? t('pages.agente.productEditTitle')
              : t('pages.agente.productNewTitle')}
          </DialogTitle>
        </DialogHeader>

        <form
          className="flex flex-col gap-4"
          onSubmit={(e) => {
            e.preventDefault()
            if (podeSalvar) onSalvar()
          }}
        >
          <div className="flex flex-col gap-1.5">
            <Label htmlFor="produto-nome">
              {t('pages.agente.productName')}
            </Label>
            <Input
              id="produto-nome"
              autoFocus
              value={rascunho.name}
              onChange={(e) => onMudar({ ...rascunho, name: e.target.value })}
            />
          </div>

          <div className="flex flex-col gap-1.5">
            <Label htmlFor="produto-quando">
              {t('pages.agente.productDescription')}
            </Label>
            <Textarea
              id="produto-quando"
              rows={3}
              value={rascunho.description}
              onChange={(e) =>
                onMudar({ ...rascunho, description: e.target.value })
              }
              placeholder={t('pages.agente.productDescriptionPlaceholder')}
            />
            <p className="text-caption text-muted-foreground">
              {t('pages.agente.productDescriptionHelp')}
            </p>
          </div>

          <div className="flex flex-wrap items-end gap-3">
            <div className="flex flex-col gap-1.5">
              <Label>{t('pages.agente.productType')}</Label>
              <Select
                value={rascunho.media_type}
                onValueChange={(v) =>
                  onMudar({ ...rascunho, media_type: v as ProductMediaType })
                }
              >
                <SelectTrigger className="w-40">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  {(['image', 'video', 'document'] as const).map((m) => (
                    <SelectItem key={m} value={m}>
                      {t(`pages.agente.media.${m}`)}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </div>
            <label className="flex items-center gap-2 pb-2 text-callout">
              <Switch
                checked={rascunho.active ?? true}
                onCheckedChange={(v) => onMudar({ ...rascunho, active: v })}
              />
              {t('common.active')}
            </label>
          </div>

          <div className="flex flex-col gap-1.5">
            <Label htmlFor="produto-arquivo">
              {t('pages.agente.productFile')}
            </Label>
            {/* Só o arquivo aparece. A chave que o servidor devolve é opaca e não
                tem por que estar na tela; e o endereço de um arquivo guardado não
                existe de forma permanente — é assinado na hora do envio. */}
            <div className="flex flex-wrap items-center gap-2">
              <Input
                id="produto-arquivo"
                type="file"
                accept="image/jpeg,image/png,image/webp,video/mp4,video/quicktime,application/pdf"
                disabled={enviando}
                onChange={(e) => {
                  const arquivo = e.target.files?.[0]
                  if (arquivo) onArquivo(arquivo)
                  e.target.value = ''
                }}
                className="max-w-[320px]"
              />
              {enviando ? (
                <span className="text-caption text-muted-foreground">
                  {t('pages.agente.productUploading')}
                </span>
              ) : rascunho.media_name ? (
                <span className="text-caption">{rascunho.media_name}</span>
              ) : rascunho.media_url ? (
                <span className="truncate text-caption text-muted-foreground">
                  {rascunho.media_url}
                </span>
              ) : (
                <span className="text-caption text-muted-foreground">
                  {t('pages.agente.productNoFile')}
                </span>
              )}
            </div>
            <p className="text-caption text-muted-foreground">
              {t('pages.agente.productFileHelp')}
            </p>
          </div>

          {rascunho.media_type === 'document' ? (
            <div className="flex flex-col gap-1.5">
              <Label htmlFor="produto-arquivo-nome">
                {t('pages.agente.productFileName')}
              </Label>
              <Input
                id="produto-arquivo-nome"
                value={rascunho.file_name ?? ''}
                onChange={(e) =>
                  onMudar({ ...rascunho, file_name: e.target.value })
                }
                placeholder="tabela-de-precos.pdf"
              />
            </div>
          ) : (
            <div className="flex flex-col gap-1.5">
              <Label htmlFor="produto-legenda">
                {t('pages.agente.productCaption')}
              </Label>
              <Input
                id="produto-legenda"
                value={rascunho.caption ?? ''}
                onChange={(e) =>
                  onMudar({ ...rascunho, caption: e.target.value })
                }
              />
            </div>
          )}

          <DialogFooter>
            <Button
              type="button"
              size="sm"
              variant="outline"
              onClick={onCancelar}
            >
              {t('common.cancel')}
            </Button>
            <Button type="submit" size="sm" disabled={pendente || !podeSalvar}>
              {pendente ? t('common.saving') : t('common.save')}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}
