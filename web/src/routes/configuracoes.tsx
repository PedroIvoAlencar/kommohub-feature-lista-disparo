import { useMutation, useQueryClient } from '@tanstack/react-query'
import { createRoute, useNavigate } from '@tanstack/react-router'
import { CheckCircle2, KeyRound, Trash2, XCircle } from 'lucide-react'
import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'

import {
  replicateConfig,
  useListAccounts,
} from '@/api/gen/endpoints/accounts/accounts'
import { useGetMyPermissions } from '@/api/gen/endpoints/auth/auth'
import {
  addMember,
  getListMembersQueryKey,
  removeMember,
  resetMemberPassword,
  updateMember,
  useListMembers,
} from '@/api/gen/endpoints/members/members'
import {
  setAssignmentConfig,
  useGetAssignmentConfig,
  useListAssignees,
} from '@/api/gen/endpoints/conversations/conversations'
import {
  applySyncChanges,
  getGetSyncDiffQueryKey,
  runSyncImport,
  useGetSyncDiff,
} from '@/api/gen/endpoints/kommo-sync/kommo-sync'
import {
  getGetSettingsQueryKey,
  setKommoToken,
  setOpenaiKey,
  setRetention,
  setUazapiSettings,
  testOpenaiKey,
  testUazapiConnection,
  useGetRetention,
  useGetSettings,
} from '@/api/gen/endpoints/settings/settings'
import { useGetWhatsappStatus } from '@/api/gen/endpoints/whatsapp/whatsapp'
import {
  ReplicatePart,
  type AccountMember,
  type AccountSettings,
  type AssignmentConfigUpdate,
  type KommoStatus,
  type ReplicateResult,
  type Role,
  type SyncChange,
  type WhatsappStatus,
} from '@/api/gen/model'
import { mensagemDoErro, tentarSalvoNaoImplementado } from '@/api/erros'
import { dados } from '@/api/unwrap'
import { CampoCopiavel } from '@/components/contas/campo-copiavel'
import { SecaoChavesApi } from '@/components/contas/chaves-api'
import { SecaoDeepseek } from '@/components/contas/deepseek'
import { SecaoInstagram } from '@/components/contas/instagram'
import { SecaoElevenlabs } from '@/components/contas/elevenlabs'
import { SecaoNumeros } from '@/components/contas/numeros'
import { SecaoRitmoDosEnvios } from '@/components/contas/ritmo-dos-envios'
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
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Switch } from '@/components/ui/switch'
import { useToast } from '@/components/ui/toast'
import { CabecalhoDeSecao } from '@/components/ui/cabecalho-de-secao'
import { useResolvedAccountId } from '@/lib/use-account-id'
import { useContaSolo } from '@/lib/use-conta-atual'
import { cn } from '@/lib/utils'
import { panelRoute } from '@/routes/panel'
import { configuracoesSearchSchema } from '@/routes/search'

type Secao =
  | 'kommo'
  | 'ia'
  | 'whatsapp'
  | 'instagram'
  | 'sync'
  | 'webhooks'
  | 'retencao'
  | 'distribuicao'
  | 'replicacao'
  | 'acessos'
  | 'chaves'

/** §2.11 — credenciais, webhooks, retenção LGPD e replicação entre contas. */
export const configuracoesRoute = createRoute({
  getParentRoute: () => panelRoute,
  path: '/configuracoes',
  validateSearch: configuracoesSearchSchema,
  component: ConfiguracoesPage,
})

const SECOES = [
  { value: 'kommo', labelKey: 'pages.configuracoes.sectionKommo' },
  { value: 'ia', labelKey: 'pages.configuracoes.sectionIa' },
  { value: 'whatsapp', labelKey: 'pages.configuracoes.sectionWhatsapp' },
  { value: 'instagram', labelKey: 'pages.configuracoes.sectionInstagram' },
  { value: 'sync', labelKey: 'pages.configuracoes.sectionSync' },
  { value: 'retencao', labelKey: 'pages.configuracoes.sectionRetention' },
  { value: 'distribuicao', labelKey: 'pages.configuracoes.sectionAssignment' },
  { value: 'webhooks', labelKey: 'pages.configuracoes.sectionWebhooks' },
  { value: 'replicacao', labelKey: 'pages.configuracoes.sectionReplication' },
  { value: 'acessos', labelKey: 'pages.configuracoes.sectionAccess' },
  { value: 'chaves', labelKey: 'pages.configuracoes.sectionApiKeys' },
] as const satisfies ReadonlyArray<{ value: Secao; labelKey: string }>

function ConfiguracoesPage() {
  const { t } = useTranslation()
  const search = configuracoesRoute.useSearch()
  const navigate = useNavigate({ from: configuracoesRoute.fullPath })
  const accountId = useResolvedAccountId()

  const settingsQuery = useGetSettings(accountId ?? '', {
    query: { enabled: accountId !== null, retry: tentarSalvoNaoImplementado },
  })
  const settings = dados(settingsQuery.data)

  // Conta solo (só WhatsApp) não tem o que configurar de Kommo nem de sync —
  // mostrar essas seções seria oferecer um formulário que só devolve
  // "not_configured". Um deep link antigo para elas cai na seção de WhatsApp.
  const soloSemKommo = useContaSolo()
  // Gestão de acessos: a agência (super admin) em qualquer conta, ou o admin da
  // própria conta. A aba nem aparece para os demais — e um deep link para ela
  // cai na primeira seção visível.
  const permissoes = dados(useGetMyPermissions().data)
  const podeGerenciarAcessos =
    (permissoes?.is_super_admin ?? false) ||
    permissoes?.accounts?.some(
      (a) => a.account_id === accountId && a.role === 'admin',
    ) === true
  // Chaves de API: só o admin MEMBRO da conta. A chave age em nome de quem a
  // criou, e um super admin de fora da conta criaria uma chave que não passa.
  const ehAdminDaConta =
    permissoes?.accounts?.some(
      (a) => a.account_id === accountId && a.role === 'admin',
    ) === true
  const secoes = useMemo(
    () =>
      SECOES.filter((s) => {
        if (s.value === 'acessos') return podeGerenciarAcessos
        if (s.value === 'chaves') return ehAdminDaConta
        if (soloSemKommo && (s.value === 'kommo' || s.value === 'sync'))
          return false
        return true
      }),
    [soloSemKommo, podeGerenciarAcessos, ehAdminDaConta],
  )
  const secao: Secao =
    (search.secao === 'acessos' && !podeGerenciarAcessos) ||
    (search.secao === 'chaves' && !ehAdminDaConta) ||
    (soloSemKommo && (search.secao === 'kommo' || search.secao === 'sync'))
      ? 'whatsapp'
      : search.secao

  return (
    <div className="flex flex-col gap-6 p-4 md:p-6">
      <div>
        <h1 className="text-xl font-semibold tracking-tight">
          {t('pages.configuracoes.title')}
        </h1>
        <p className="text-callout text-muted-foreground">
          {t('pages.configuracoes.subtitle')}
        </p>
      </div>

      <div className="grid gap-4 lg:grid-cols-[minmax(0,14rem)_1fr]">
        <nav className="flex flex-row flex-wrap gap-1 lg:flex-col">
          {secoes.map((s) => (
            <button
              key={s.value}
              type="button"
              onClick={() =>
                void navigate({
                  search: (prev) => ({ ...prev, secao: s.value }),
                  replace: true,
                })
              }
              className={
                secao === s.value
                  ? 'rounded-md bg-muted px-3 py-2 text-left text-callout font-medium'
                  : 'rounded-md px-3 py-2 text-left text-callout text-muted-foreground hover:bg-muted/50'
              }
            >
              {t(s.labelKey)}
            </button>
          ))}
        </nav>

        <div className="min-w-0">
          {secao === 'kommo' && (
            <SecaoKommo accountId={accountId} settings={settings} />
          )}
          {/* Toda chave de IA da conta num lugar só. A da DeepSeek e a da
              voz moravam no Agente, e quem procurava "a chave da IA" achava
              só a da OpenAI aqui. A ESCOLHA do modelo segue no Agente: é
              comportamento dele, não credencial. */}
          {secao === 'ia' && (
            <div className="flex flex-col gap-4">
              <SecaoOpenai accountId={accountId} settings={settings} />
              <SecaoDeepseek accountId={accountId} />
              <SecaoElevenlabs accountId={accountId} />
            </div>
          )}
          {secao === 'whatsapp' && (
            <>
              <SecaoWhatsapp accountId={accountId} settings={settings} />
              <SecaoNumeros accountId={accountId} />
              <SecaoRitmoDosEnvios accountId={accountId} />
            </>
          )}
          {secao === 'instagram' && (
            <SecaoInstagram
              accountId={accountId}
              voltaDaMeta={{ conectado: search.instagram === 'conectado', erro: search.instagram_erro }}
            />
          )}
          {secao === 'sync' && <SecaoSync accountId={accountId} />}
          {/* key remonta na troca de conta: a seção agora guarda a escolha
              ainda não salva, que não pode vazar para outra conta. */}
          {secao === 'retencao' && (
            <SecaoRetencao key={accountId ?? ''} accountId={accountId} />
          )}
          {secao === 'distribuicao' && (
            <SecaoDistribuicao accountId={accountId} />
          )}
          {secao === 'replicacao' && <SecaoReplicacao accountId={accountId} />}
          {secao === 'webhooks' && (
            <SecaoWebhooks settings={settings} soloSemKommo={soloSemKommo} />
          )}
          {secao === 'acessos' && podeGerenciarAcessos && (
            <SecaoAcessos accountId={accountId} />
          )}
          {secao === 'chaves' && ehAdminDaConta && (
            <SecaoChavesApi accountId={accountId} />
          )}
        </div>
      </div>
    </div>
  )
}

/* ── Webhooks ───────────────────────────────────────────────────────────── */

/**
 * As URLs de entrada que os provedores chamam. Não é configuração editável — é
 * o que já existia na v1, exibido para conferência e cópia (o endereço não
 * mudou no corte, então continua valendo). A conta solo não tem CRM, então só
 * a URL do WhatsApp aparece.
 */
function SecaoWebhooks({
  settings,
  soloSemKommo,
}: {
  settings?: AccountSettings
  soloSemKommo: boolean
}) {
  const { t } = useTranslation()

  const whatsapp = settings?.uazapi_webhook_url
  const kommo = soloSemKommo ? undefined : settings?.kommo_webhook_url

  if (!whatsapp && !kommo) {
    return (
      <Card className="flex flex-col gap-4 p-5">
        <SecaoCabecalho titulo={t('pages.configuracoes.sectionWebhooks')} />
        <EmptyState title={t('pages.configuracoes.webhooksNoUrl')} />
      </Card>
    )
  }

  return (
    <Card className="flex flex-col gap-5 p-5">
      <SecaoCabecalho titulo={t('pages.configuracoes.sectionWebhooks')} />
      <p className="text-callout text-muted-foreground">
        {t('pages.configuracoes.webhooksHelp')}
      </p>

      {whatsapp ? (
        <CampoCopiavel
          titulo={t('pages.configuracoes.webhookWhatsapp')}
          ajuda={t('pages.configuracoes.webhookWhatsappHelp')}
          valor={whatsapp}
        />
      ) : null}

      {kommo ? (
        <CampoCopiavel
          titulo={t('pages.configuracoes.webhookKommo')}
          ajuda={t('pages.configuracoes.webhookKommoHelp')}
          valor={kommo}
        />
      ) : null}
    </Card>
  )
}

/* ── Acessos (só super admin) ───────────────────────────────────────────── */

const PAPEIS: Role[] = ['admin', 'operator', 'viewer']

/**
 * Gestão de acessos ao painel: quem entra na conta e com que papel. Só o super
 * admin (a agência) usa — a aba nem aparece para os demais. O acesso nasce com
 * senha definida aqui, que o admin repassa ao usuário. Senha nunca volta do
 * servidor (só é enviada).
 */
function SecaoAcessos({ accountId }: { accountId: string | null }) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const { toast } = useToast()

  const query = useListMembers(accountId ?? '', {
    query: { enabled: accountId !== null, retry: tentarSalvoNaoImplementado },
  })
  const membros = useMemo<AccountMember[]>(
    () => dados(query.data) ?? [],
    [query.data],
  )

  const invalidar = () =>
    queryClient.invalidateQueries({
      queryKey: getListMembersQueryKey(accountId ?? ''),
    })
  // Recebe a mensagem-padrão JÁ traduzida (o t() tipado não aceita string solta).
  const erro = (e: unknown, padrao: string) =>
    toast({ title: mensagemDoErro(e) ?? padrao, tone: 'destructive' })

  const [form, setForm] = useState<{
    email: string
    name: string
    password: string
    role: Role
  }>({
    email: '',
    name: '',
    password: '',
    role: 'operator',
  })
  const criar = useMutation({
    mutationFn: () =>
      addMember(accountId ?? '', {
        email: form.email.trim(),
        name: form.name.trim() || undefined,
        password: form.password || undefined,
        role: form.role,
      }),
    onSuccess: () => {
      setForm({ email: '', name: '', password: '', role: 'operator' })
      void invalidar()
      toast({ title: t('pages.configuracoes.acessos.criado') })
    },
    onError: (e) => erro(e, t('pages.configuracoes.acessos.erroCriar')),
  })

  const mudarPapel = useMutation({
    mutationFn: (v: { userId: string; role: Role }) =>
      updateMember(accountId ?? '', v.userId, { role: v.role }),
    onSuccess: () => void invalidar(),
    onError: (e) => erro(e, t('pages.configuracoes.acessos.erroPapel')),
  })

  const [removendo, setRemovendo] = useState<AccountMember | null>(null)
  const revogar = useMutation({
    mutationFn: (userId: string) => removeMember(accountId ?? '', userId),
    onSuccess: () => {
      setRemovendo(null)
      void invalidar()
      toast({ title: t('pages.configuracoes.acessos.revogado') })
    },
    onError: (e) => erro(e, t('pages.configuracoes.acessos.erroRevogar')),
  })

  const [resetando, setResetando] = useState<AccountMember | null>(null)
  const [novaSenha, setNovaSenha] = useState('')
  const resetar = useMutation({
    mutationFn: (v: { userId: string; password: string }) =>
      resetMemberPassword(accountId ?? '', v.userId, { password: v.password }),
    onSuccess: () => {
      setResetando(null)
      setNovaSenha('')
      toast({ title: t('pages.configuracoes.acessos.senhaRedefinida') })
    },
    onError: (e) => erro(e, t('pages.configuracoes.acessos.erroSenha')),
  })

  const emailOk = form.email.trim().length > 3 && form.email.includes('@')
  const senhaOk = form.password.length === 0 || form.password.length >= 8

  return (
    <Card className="flex flex-col gap-5 p-5">
      <SecaoCabecalho titulo={t('pages.configuracoes.sectionAccess')} />
      <p className="text-callout text-muted-foreground">
        {t('pages.configuracoes.acessos.hint')}
      </p>

      {/* Novo acesso */}
      <div className="flex flex-col gap-3 rounded-lg border border-border p-4">
        <p className="text-callout font-medium">
          {t('pages.configuracoes.acessos.novoTitulo')}
        </p>
        <div className="grid gap-3 sm:grid-cols-2">
          <div className="flex flex-col gap-1.5">
            <Label htmlFor="acesso-email">
              {t('pages.configuracoes.acessos.email')}
            </Label>
            <Input
              id="acesso-email"
              type="email"
              value={form.email}
              onChange={(e) =>
                setForm((f) => ({ ...f, email: e.target.value }))
              }
              placeholder="pessoa@empresa.com"
            />
          </div>
          <div className="flex flex-col gap-1.5">
            <Label htmlFor="acesso-nome">
              {t('pages.configuracoes.acessos.nome')}
            </Label>
            <Input
              id="acesso-nome"
              value={form.name}
              onChange={(e) => setForm((f) => ({ ...f, name: e.target.value }))}
              placeholder={t('pages.configuracoes.acessos.nomePlaceholder')}
            />
          </div>
          <div className="flex flex-col gap-1.5">
            <Label htmlFor="acesso-senha">
              {t('pages.configuracoes.acessos.senha')}
            </Label>
            <Input
              id="acesso-senha"
              type="password"
              value={form.password}
              onChange={(e) =>
                setForm((f) => ({ ...f, password: e.target.value }))
              }
              placeholder={t('pages.configuracoes.acessos.senhaPlaceholder')}
            />
            {!senhaOk ? (
              <p className="text-caption text-destructive">
                {t('pages.configuracoes.acessos.senhaCurta')}
              </p>
            ) : null}
          </div>
          <div className="flex flex-col gap-1.5">
            <Label>{t('pages.configuracoes.acessos.papel')}</Label>
            <Select
              value={form.role}
              onValueChange={(v) => setForm((f) => ({ ...f, role: v as Role }))}
            >
              <SelectTrigger>
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                {PAPEIS.map((p) => (
                  <SelectItem key={p} value={p}>
                    {t(`pages.configuracoes.acessos.papeis.${p}`)}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </div>
        </div>
        <div className="flex items-center gap-3">
          <Button
            size="sm"
            disabled={!emailOk || !senhaOk || criar.isPending}
            onClick={() => criar.mutate()}
          >
            {t('pages.configuracoes.acessos.criar')}
          </Button>
          <p className="text-caption text-muted-foreground">
            {t('pages.configuracoes.acessos.novoAjuda')}
          </p>
        </div>
      </div>

      {/* Lista */}
      {membros.length === 0 ? (
        <EmptyState title={t('pages.configuracoes.acessos.vazio')} />
      ) : (
        <ul className="flex flex-col divide-y divide-border rounded-lg border border-border">
          {membros.map((m) => (
            <li
              key={m.user_id}
              className="flex flex-wrap items-center gap-3 px-4 py-3"
            >
              <div className="min-w-0 flex-1">
                <div className="flex flex-wrap items-center gap-2">
                  <span className="text-callout font-medium">{m.name}</span>
                  {m.is_super_admin ? (
                    <Badge tone="warning">
                      {t('pages.configuracoes.acessos.superAdmin')}
                    </Badge>
                  ) : null}
                </div>
                <p className="truncate text-caption text-muted-foreground">
                  {m.email}
                </p>
              </div>

              <Select
                value={m.role}
                disabled={m.is_super_admin || mudarPapel.isPending}
                onValueChange={(v) =>
                  mudarPapel.mutate({ userId: m.user_id, role: v as Role })
                }
              >
                <SelectTrigger className="w-36">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  {PAPEIS.map((p) => (
                    <SelectItem key={p} value={p}>
                      {t(`pages.configuracoes.acessos.papeis.${p}`)}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>

              <Button
                variant="outline"
                size="icon"
                aria-label={t('pages.configuracoes.acessos.resetSenha')}
                onClick={() => {
                  setResetando(m)
                  setNovaSenha('')
                }}
              >
                <KeyRound className="size-4" />
              </Button>
              <Button
                variant="outline"
                size="icon"
                disabled={m.is_super_admin}
                aria-label={t('pages.configuracoes.acessos.revogar')}
                onClick={() => setRemovendo(m)}
              >
                <Trash2 className="size-4" />
              </Button>
            </li>
          ))}
        </ul>
      )}

      <ConfirmDialog
        open={removendo !== null}
        onOpenChange={(aberto) => {
          if (!aberto) setRemovendo(null)
        }}
        title={t('pages.configuracoes.acessos.revogarTitulo', {
          nome: removendo?.name ?? '',
        })}
        description={t('pages.configuracoes.acessos.revogarCorpo')}
        confirmLabel={t('pages.configuracoes.acessos.revogar')}
        pending={revogar.isPending}
        onConfirm={() => {
          if (removendo) revogar.mutate(removendo.user_id)
        }}
      />

      <Dialog
        open={resetando !== null}
        onOpenChange={(aberto) => {
          if (!aberto) {
            setResetando(null)
            setNovaSenha('')
          }
        }}
      >
        <DialogContent>
          <DialogHeader>
            <DialogTitle>
              {t('pages.configuracoes.acessos.resetTitulo', {
                nome: resetando?.name ?? '',
              })}
            </DialogTitle>
          </DialogHeader>
          <div className="flex flex-col gap-1.5">
            <Label htmlFor="reset-senha">
              {t('pages.configuracoes.acessos.novaSenha')}
            </Label>
            <Input
              id="reset-senha"
              type="password"
              value={novaSenha}
              onChange={(e) => setNovaSenha(e.target.value)}
              placeholder={t('pages.configuracoes.acessos.senhaPlaceholder')}
            />
            <p className="text-caption text-muted-foreground">
              {t('pages.configuracoes.acessos.resetAjuda')}
            </p>
          </div>
          <DialogFooter>
            <Button
              variant="outline"
              disabled={resetar.isPending}
              onClick={() => {
                setResetando(null)
                setNovaSenha('')
              }}
            >
              {t('common.cancel')}
            </Button>
            <Button
              disabled={novaSenha.length < 8 || resetar.isPending}
              onClick={() => {
                if (resetando)
                  resetar.mutate({
                    userId: resetando.user_id,
                    password: novaSenha,
                  })
              }}
            >
              {t('pages.configuracoes.acessos.resetSenha')}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </Card>
  )
}

/* ── Kommo ──────────────────────────────────────────────────────────────── */

const TOM_KOMMO: Record<
  KommoStatus,
  'success' | 'destructive' | 'warning' | 'neutral'
> = {
  ok: 'success',
  invalid: 'destructive',
  unreachable: 'warning',
  not_configured: 'neutral',
}

function SecaoKommo({
  accountId,
  settings,
}: {
  accountId: string | null
  settings?: AccountSettings
}) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const { toast } = useToast()
  const [token, setToken] = useState('')

  const salvar = useMutation({
    mutationFn: () => setKommoToken(accountId ?? '', { token }),
    onSuccess: (resp) => {
      void queryClient.invalidateQueries({
        queryKey: getGetSettingsQueryKey(accountId ?? ''),
      })
      if (dados(resp)?.kommo_status === 'invalid') {
        toast({
          title: t('pages.configuracoes.kommoInvalid'),
          tone: 'destructive',
        })
      } else {
        setToken('')
        toast({ title: t('pages.configuracoes.saved'), tone: 'success' })
      }
    },
    onError: () =>
      toast({ title: t('pages.configuracoes.saveError'), tone: 'destructive' }),
  })

  return (
    <Card className="flex flex-col gap-4 p-5">
      <SecaoCabecalho titulo={t('pages.configuracoes.sectionKommo')}>
        {settings ? (
          <Badge tone={TOM_KOMMO[settings.kommo_status]}>
            {t(`pages.configuracoes.kommoStatus.${settings.kommo_status}`)}
          </Badge>
        ) : null}
      </SecaoCabecalho>

      {settings?.kommo_account_name ? (
        <p className="text-callout text-muted-foreground">
          {t('pages.configuracoes.kommoAccount', {
            name: settings.kommo_account_name,
          })}
        </p>
      ) : null}
      {settings?.kommo_hint ? (
        <p className="text-callout text-muted-foreground">
          {t('pages.configuracoes.currentToken', { hint: settings.kommo_hint })}
        </p>
      ) : null}

      <div className="flex flex-col gap-1.5">
        <Label htmlFor="kommo-token">
          {t('pages.configuracoes.kommoToken')}
        </Label>
        <Input
          id="kommo-token"
          type="password"
          value={token}
          onChange={(e) => setToken(e.target.value)}
          placeholder={t('pages.configuracoes.kommoTokenPlaceholder')}
          autoComplete="off"
        />
        <p className="text-caption text-muted-foreground">
          {t('pages.configuracoes.kommoTokenHint')}
        </p>
      </div>

      <div>
        <Button
          disabled={salvar.isPending || token.trim() === ''}
          onClick={() => salvar.mutate()}
        >
          {salvar.isPending
            ? t('common.saving')
            : t('pages.configuracoes.validateSave')}
        </Button>
      </div>
    </Card>
  )
}

/* ── OpenAI ─────────────────────────────────────────────────────────────── */

function SecaoOpenai({
  accountId,
  settings,
}: {
  accountId: string | null
  settings?: AccountSettings
}) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const { toast } = useToast()
  const [key, setKey] = useState('')
  const [teste, setTeste] = useState<{ ok: boolean; texto: string } | null>(
    null,
  )

  const salvar = useMutation({
    mutationFn: (k: string) => setOpenaiKey(accountId ?? '', { key: k }),
    onSuccess: () => {
      void queryClient.invalidateQueries({
        queryKey: getGetSettingsQueryKey(accountId ?? ''),
      })
      setKey('')
      toast({ title: t('pages.configuracoes.saved'), tone: 'success' })
    },
    onError: () =>
      toast({ title: t('pages.configuracoes.saveError'), tone: 'destructive' }),
  })

  const testar = useMutation({
    mutationFn: () =>
      testOpenaiKey(
        accountId ?? '',
        key.trim() ? { key: key.trim() } : undefined,
      ),
    onSuccess: (resp) => {
      const r = dados(resp)
      setTeste(
        r?.ok
          ? {
              ok: true,
              texto: t('pages.configuracoes.openaiOk', {
                count: r.models_available ?? 0,
              }),
            }
          : { ok: false, texto: r?.error ?? t('pages.configuracoes.testFail') },
      )
    },
    onError: () =>
      setTeste({ ok: false, texto: t('pages.configuracoes.testFail') }),
  })

  return (
    <Card className="flex flex-col gap-4 p-5">
      <SecaoCabecalho titulo={t('pages.configuracoes.sectionOpenai')}>
        {settings ? (
          <Badge tone={settings.openai_configured ? 'success' : 'neutral'}>
            {settings.openai_configured
              ? t(`pages.configuracoes.source.${settings.openai_source}`)
              : t('pages.configuracoes.notConfigured')}
          </Badge>
        ) : null}
      </SecaoCabecalho>

      {settings?.openai_hint ? (
        <p className="text-callout text-muted-foreground">
          {t('pages.configuracoes.currentKey', { hint: settings.openai_hint })}
        </p>
      ) : null}

      <div className="flex flex-col gap-1.5">
        <Label htmlFor="openai-key">{t('pages.configuracoes.openaiKey')}</Label>
        <Input
          id="openai-key"
          type="password"
          value={key}
          onChange={(e) => setKey(e.target.value)}
          placeholder="sk-…"
          autoComplete="off"
        />
        <p className="text-caption text-muted-foreground">
          {t('pages.configuracoes.openaiKeyHint')}
        </p>
      </div>

      <ResultadoTeste teste={teste} />

      <div className="flex flex-wrap gap-2">
        <Button disabled={salvar.isPending} onClick={() => salvar.mutate(key)}>
          {salvar.isPending ? t('common.saving') : t('common.save')}
        </Button>
        <Button
          variant="outline"
          disabled={testar.isPending}
          onClick={() => testar.mutate()}
        >
          {testar.isPending
            ? t('pages.configuracoes.testing')
            : t('pages.configuracoes.test')}
        </Button>
      </div>
    </Card>
  )
}

/* ── WhatsApp ───────────────────────────────────────────────────────────── */

const TOM_WA: Record<WhatsappStatus, 'success' | 'warning' | 'neutral'> = {
  connected: 'success',
  waiting: 'warning',
  disconnected: 'neutral',
}

function SecaoWhatsapp({
  accountId,
  settings,
}: {
  accountId: string | null
  settings?: AccountSettings
}) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const { toast } = useToast()
  const [url, setUrl] = useState('')
  const [adminToken, setAdminToken] = useState('')
  const [instanceToken, setInstanceToken] = useState('')
  const [teste, setTeste] = useState<{ ok: boolean; texto: string } | null>(
    null,
  )

  const statusQuery = useGetWhatsappStatus(accountId ?? '', {
    query: { enabled: accountId !== null, retry: tentarSalvoNaoImplementado },
  })
  const status = dados(statusQuery.data)

  const salvar = useMutation({
    mutationFn: () =>
      setUazapiSettings(accountId ?? '', {
        url: url.trim(),
        admin_token: adminToken.trim(),
        ...(instanceToken.trim()
          ? { instance_token: instanceToken.trim() }
          : {}),
      }),
    onSuccess: () => {
      void queryClient.invalidateQueries({
        queryKey: getGetSettingsQueryKey(accountId ?? ''),
      })
      setAdminToken('')
      setInstanceToken('')
      toast({ title: t('pages.configuracoes.saved'), tone: 'success' })
    },
    onError: () =>
      toast({ title: t('pages.configuracoes.saveError'), tone: 'destructive' }),
  })

  const testar = useMutation({
    mutationFn: () =>
      testUazapiConnection(
        accountId ?? '',
        url.trim() || adminToken.trim()
          ? {
              url: url.trim() || undefined,
              admin_token: adminToken.trim() || undefined,
            }
          : undefined,
      ),
    onSuccess: (resp) => {
      const r = dados(resp)
      setTeste(
        r?.ok
          ? {
              ok: true,
              texto: t('pages.configuracoes.uazapiOk', {
                count: r.instances ?? 0,
              }),
            }
          : { ok: false, texto: r?.error ?? t('pages.configuracoes.testFail') },
      )
    },
    onError: () =>
      setTeste({ ok: false, texto: t('pages.configuracoes.testFail') }),
  })

  return (
    <Card className="flex flex-col gap-4 p-5">
      <SecaoCabecalho titulo={t('pages.configuracoes.sectionWhatsapp')}>
        {status ? (
          <Badge tone={TOM_WA[status.status]}>
            {t(`pages.configuracoes.waStatus.${status.status}`)}
          </Badge>
        ) : null}
      </SecaoCabecalho>

      {status?.phone ? (
        <p className="text-callout text-muted-foreground">
          {t('pages.configuracoes.waPhone', { phone: status.phone })}
        </p>
      ) : null}

      <div className="flex flex-col gap-1.5">
        <Label htmlFor="uazapi-url">{t('pages.configuracoes.uazapiUrl')}</Label>
        <Input
          id="uazapi-url"
          value={url}
          onChange={(e) => setUrl(e.target.value)}
          placeholder={settings?.uazapi_url ?? 'https://…uazapi.com'}
        />
      </div>
      <div className="flex flex-col gap-1.5">
        <Label htmlFor="uazapi-admin">
          {t('pages.configuracoes.uazapiAdmin')}
        </Label>
        <Input
          id="uazapi-admin"
          type="password"
          value={adminToken}
          onChange={(e) => setAdminToken(e.target.value)}
          autoComplete="off"
        />
      </div>
      <div className="flex flex-col gap-1.5">
        <Label htmlFor="uazapi-instance">
          {t('pages.configuracoes.uazapiInstance')}
        </Label>
        <Input
          id="uazapi-instance"
          type="password"
          value={instanceToken}
          onChange={(e) => setInstanceToken(e.target.value)}
          placeholder={
            settings?.uazapi_instance_set
              ? t('pages.configuracoes.alreadySet')
              : undefined
          }
          autoComplete="off"
        />
      </div>

      <ResultadoTeste teste={teste} />

      <div className="flex flex-wrap gap-2">
        <Button
          disabled={
            salvar.isPending || url.trim() === '' || adminToken.trim() === ''
          }
          onClick={() => salvar.mutate()}
        >
          {salvar.isPending ? t('common.saving') : t('common.save')}
        </Button>
        <Button
          variant="outline"
          disabled={testar.isPending}
          onClick={() => testar.mutate()}
        >
          {testar.isPending
            ? t('pages.configuracoes.testing')
            : t('pages.configuracoes.test')}
        </Button>
      </div>
    </Card>
  )
}

/* ── Retenção ───────────────────────────────────────────────────────────── */

const OPCOES_RETENCAO = ['forever', '90', '180', '365'] as const
type OpcaoRetencao = (typeof OPCOES_RETENCAO)[number]

function SecaoRetencao({ accountId }: { accountId: string | null }) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const { toast } = useToast()

  const query = useGetRetention(accountId ?? '', {
    query: { enabled: accountId !== null, retry: tentarSalvoNaoImplementado },
  })
  const retention = dados(query.data)
  const atual: OpcaoRetencao = retention?.retention_days
    ? (String(retention.retention_days) as OpcaoRetencao)
    : 'forever'

  // O select só mexe no estado local. Encurtar o prazo apaga conversas de vez,
  // e isso acontecia no próprio onValueChange — um clique de seleção era a
  // exclusão (lacuna 15). Agora só o Salvar, confirmado, chama a mutação.
  const [escolha, setEscolha] = useState<OpcaoRetencao | null>(null)
  const [confirmando, setConfirmando] = useState(false)
  const selecionado = escolha ?? atual
  const alterado = escolha !== null && escolha !== atual

  const salvar = useMutation({
    mutationFn: (valor: string) =>
      setRetention(accountId ?? '', {
        retention_days:
          valor === 'forever' ? undefined : (Number(valor) as 90 | 180 | 365),
      }),
    onSuccess: () => {
      void queryClient.invalidateQueries({
        queryKey: getGetSettingsQueryKey(accountId ?? ''),
      })
      void query.refetch()
      setEscolha(null)
      setConfirmando(false)
      toast({ title: t('pages.configuracoes.saved'), tone: 'success' })
    },
    onError: () =>
      toast({ title: t('pages.configuracoes.saveError'), tone: 'destructive' }),
  })

  const paraSempre = selecionado === 'forever'

  return (
    <Card className="flex flex-col gap-4 p-5">
      <SecaoCabecalho titulo={t('pages.configuracoes.sectionRetention')} />
      <p className="text-callout text-muted-foreground">
        {t('pages.configuracoes.retentionHelp')}
      </p>

      <div className="flex flex-col gap-1.5">
        <Label>{t('pages.configuracoes.retentionPeriod')}</Label>
        <Select
          value={selecionado}
          onValueChange={(v) => setEscolha(v as OpcaoRetencao)}
        >
          <SelectTrigger className="w-full max-w-xs">
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            {OPCOES_RETENCAO.map((o) => (
              <SelectItem key={o} value={o}>
                {t(`pages.configuracoes.retention.${o}`)}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
      </div>

      <div>
        <Button
          disabled={!alterado || salvar.isPending}
          onClick={() => setConfirmando(true)}
        >
          {salvar.isPending ? t('common.saving') : t('common.save')}
        </Button>
      </div>

      <ConfirmDialog
        open={confirmando}
        onOpenChange={setConfirmando}
        title={
          paraSempre
            ? t('pages.configuracoes.retentionForeverTitle')
            : t('pages.configuracoes.retentionSaveTitle', {
                prazo: t(`pages.configuracoes.retention.${selecionado}`),
              })
        }
        description={
          paraSempre
            ? t('pages.configuracoes.retentionForeverBody')
            : t('pages.configuracoes.retentionSaveBody')
        }
        confirmLabel={
          paraSempre
            ? t('common.save')
            : t('pages.configuracoes.retentionSaveConfirm')
        }
        danger={!paraSempre}
        pending={salvar.isPending}
        onConfirm={() => salvar.mutate(selecionado)}
      />
    </Card>
  )
}

/* ── Distribuição de leads ──────────────────────────────────────────────── */

/**
 * O rodízio: quem da equipe recebe o próximo lead. A fila é a dos membros que
 * atendem (admin e operator) e o cursor fica no banco, então a volta acontece
 * mesmo com o painel fechado e entre instâncias.
 *
 * A carga aberta de cada um aparece aqui de propósito. Quem liga a distribuição
 * precisa ver o desequilíbrio que está corrigindo — e, depois de ligada, que o
 * rodízio de fato nivelou.
 */
function SecaoDistribuicao({ accountId }: { accountId: string | null }) {
  const { t } = useTranslation()
  const { toast } = useToast()

  const query = useGetAssignmentConfig(accountId ?? '', {
    query: { enabled: accountId !== null, retry: tentarSalvoNaoImplementado },
  })
  const config = dados(query.data)
  const elegiveis = useListAssignees(accountId ?? '', {
    query: { enabled: accountId !== null, retry: tentarSalvoNaoImplementado },
  })
  const pessoas = dados(elegiveis.data)?.items ?? []

  const salvar = useMutation({
    mutationFn: ({
      participants,
      ...mudanca
    }: Omit<Partial<AssignmentConfigUpdate>, 'participants'> & {
      /** null = todos que recebem lead; ausente = mantém a lista atual. */
      participants?: string[] | null
    }) => {
      // A lista atual vai junto: ligar/desligar um momento não pode devolver
      // o rodízio a "todo mundo" sem ninguém ter pedido.
      const lista =
        participants === undefined ? config?.participants : participants
      return setAssignmentConfig(accountId ?? '', {
        enabled: config?.enabled ?? false,
        on_create: config?.on_create ?? true,
        on_handoff: config?.on_handoff ?? true,
        ...mudanca,
        ...(lista ? { participants: lista } : {}),
      })
    },
    onSuccess: () => {
      void query.refetch()
      toast({ title: t('pages.configuracoes.saved'), tone: 'success' })
    },
    // O 409 diz o que fazer (lista vazia, leitor na lista) — mostrá-lo.
    onError: (erro) =>
      toast({
        title: mensagemDoErro(erro) ?? t('pages.configuracoes.saveError'),
        tone: 'destructive',
      }),
  })

  const ligada = config?.enabled ?? false

  /*
   * Sem lista salva, todo mundo que recebe lead está no rodízio — inclusive
   * quem entrar na conta depois. Marcar todos de novo volta a esse modo (manda
   * sem a lista), para o próximo operador contratado não ficar de fora.
   */
  const noRodizio = (id: string) =>
    !config?.participants || config.participants.includes(id)
  const participantesAtuais = pessoas
    .map((p) => p.user_id)
    .filter((id) => noRodizio(id))
  const alternarNoRodizio = (id: string, entra: boolean) => {
    const proxima = entra
      ? pessoas.map((p) => p.user_id).filter((pid) => pid === id || noRodizio(pid))
      : participantesAtuais.filter((pid) => pid !== id)
    const todos = proxima.length === pessoas.length
    salvar.mutate({ participants: todos ? null : proxima })
  }

  return (
    <Card className="flex flex-col gap-4 p-5">
      <SecaoCabecalho titulo={t('pages.configuracoes.sectionAssignment')} />
      <p className="text-callout text-muted-foreground">
        {t('pages.configuracoes.assignmentHelp')}
      </p>

      <label className="flex items-center gap-2 text-callout">
        <Switch
          checked={ligada}
          disabled={salvar.isPending || query.isLoading}
          onCheckedChange={(v) => salvar.mutate({ enabled: v })}
        />
        {t('pages.configuracoes.assignmentEnabled')}
      </label>

      {/* Os momentos só fazem sentido com o rodízio ligado — desligado, seriam
          duas caixas que não mudam nada. */}
      {ligada ? (
        <div className="flex flex-col gap-2 border-l-2 border-muted pl-4">
          <label className="flex items-center gap-2 text-callout">
            <Switch
              checked={config?.on_create ?? true}
              disabled={salvar.isPending}
              onCheckedChange={(v) => salvar.mutate({ on_create: v })}
            />
            {t('pages.configuracoes.assignmentOnCreate')}
          </label>
          <label className="flex items-center gap-2 text-callout">
            <Switch
              checked={config?.on_handoff ?? true}
              disabled={salvar.isPending}
              onCheckedChange={(v) => salvar.mutate({ on_handoff: v })}
            />
            {t('pages.configuracoes.assignmentOnHandoff')}
          </label>
        </div>
      ) : null}

      <div className="flex flex-col gap-1.5">
        <Label>{t('pages.configuracoes.assignmentQueue')}</Label>
        {pessoas.length === 0 ? (
          <p className="text-callout text-muted-foreground">
            {t('pages.configuracoes.assignmentNoQueue')}
          </p>
        ) : (
          <>
            <p className="text-caption text-muted-foreground">
              {t('pages.configuracoes.assignmentQueueHint')}
            </p>
            <ul className="divide-y rounded-md border text-callout">
              {pessoas.map((p) => {
                const dentro = noRodizio(p.user_id)
                // O último que sobrou não pode sair: o servidor recusaria a
                // lista vazia, e o controle já avisa antes.
                const ultimoDentro = dentro && participantesAtuais.length === 1
                return (
                  <li
                    key={p.user_id}
                    className="flex items-center justify-between gap-3 px-3 py-2"
                  >
                    <span
                      className={cn(
                        'min-w-0 truncate',
                        !dentro && 'text-muted-foreground',
                      )}
                    >
                      {p.name}
                      <span className="text-muted-foreground">
                        {' · '}
                        {t(`pages.configuracoes.acessos.papeis.${p.role}`)}
                      </span>
                    </span>
                    <div className="flex shrink-0 items-center gap-3">
                      {config?.last_assignee_user_id === p.user_id ? (
                        <Badge tone="neutral">
                          {t('pages.configuracoes.assignmentLast')}
                        </Badge>
                      ) : null}
                      <span className="text-muted-foreground tabular-nums">
                        {t('pages.conversas.openLeads', {
                          count: p.open_leads,
                        })}
                      </span>
                      <label
                        className="flex items-center gap-2 text-caption text-muted-foreground"
                        title={
                          ultimoDentro
                            ? t('pages.configuracoes.assignmentLastOne')
                            : undefined
                        }
                      >
                        <Switch
                          checked={dentro}
                          disabled={
                            salvar.isPending || query.isLoading || ultimoDentro
                          }
                          onCheckedChange={(v) => alternarNoRodizio(p.user_id, v)}
                          aria-label={t(
                            'pages.configuracoes.assignmentInRotationFor',
                            { name: p.name },
                          )}
                        />
                        <span className="w-24">
                          {dentro
                            ? t('pages.configuracoes.assignmentInRotation')
                            : t('pages.configuracoes.assignmentOutOfRotation')}
                        </span>
                      </label>
                    </div>
                  </li>
                )
              })}
            </ul>
          </>
        )}
      </div>
    </Card>
  )
}

/* ── Sincronização com o Kommo ──────────────────────────────────────────── */

const ENTIDADE_SYNC = {
  pipeline: 'pages.configuracoes.syncEntity.pipeline',
  stage: 'pages.configuracoes.syncEntity.stage',
  field: 'pages.configuracoes.syncEntity.field',
  tag: 'pages.configuracoes.syncEntity.tag',
} as const satisfies Record<SyncChange['entity'], string>

function SecaoSync({ accountId }: { accountId: string | null }) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const { toast } = useToast()

  const diffQuery = useGetSyncDiff(accountId ?? '', {
    query: { enabled: accountId !== null, retry: tentarSalvoNaoImplementado },
  })
  const diff = dados(diffQuery.data)
  const changes = diff?.changes ?? []

  const invalidar = () =>
    void queryClient.invalidateQueries({
      queryKey: getGetSyncDiffQueryKey(accountId ?? ''),
    })

  const importar = useMutation({
    mutationFn: () => runSyncImport(accountId ?? ''),
    onSuccess: (resp) => {
      invalidar()
      const r = dados(resp)
      toast({
        title: t('pages.configuracoes.syncImported', {
          pipelines: r?.pipelines ?? 0,
          stages: r?.stages ?? 0,
          fields: r?.fields ?? 0,
          tags: r?.tags ?? 0,
        }),
        tone: 'success',
      })
    },
    onError: () =>
      toast({
        title: t('pages.configuracoes.syncImportError'),
        tone: 'destructive',
      }),
  })

  const aplicar = useMutation({
    mutationFn: () => applySyncChanges(accountId ?? ''),
    onSuccess: (resp) => {
      invalidar()
      const r = dados(resp)
      const falhas = r?.failed?.length ?? 0
      toast({
        title: t('pages.configuracoes.syncApplied', {
          applied: r?.applied ?? 0,
          failed: falhas,
        }),
        tone: falhas > 0 ? 'warning' : 'success',
      })
    },
    onError: () =>
      toast({
        title: t('pages.configuracoes.syncApplyError'),
        tone: 'destructive',
      }),
  })

  const ocupado = importar.isPending || aplicar.isPending

  return (
    <Card className="flex flex-col gap-4 p-5">
      <SecaoCabecalho titulo={t('pages.configuracoes.sectionSync')} />
      <p className="text-callout text-muted-foreground">
        {t('pages.configuracoes.syncHelp')}
      </p>

      <div className="flex flex-wrap gap-2">
        <Button disabled={ocupado} onClick={() => importar.mutate()}>
          {importar.isPending
            ? t('pages.configuracoes.syncImporting')
            : t('pages.configuracoes.syncImport')}
        </Button>
        <Button
          variant="outline"
          disabled={ocupado || changes.length === 0}
          onClick={() => aplicar.mutate()}
        >
          {aplicar.isPending
            ? t('pages.configuracoes.syncApplying')
            : t('pages.configuracoes.syncApply', { count: changes.length })}
        </Button>
      </div>

      <div>
        <div className="mb-2 text-callout font-medium">
          {t('pages.configuracoes.syncPending', { count: changes.length })}
        </div>
        {diffQuery.isPending && accountId !== null ? (
          <p className="text-callout text-muted-foreground">
            {t('common.loading')}
          </p>
        ) : changes.length === 0 ? (
          <p className="rounded-md bg-muted/50 px-3 py-2 text-callout text-muted-foreground">
            {t('pages.configuracoes.syncUpToDate')}
          </p>
        ) : (
          <ul className="divide-y rounded-md border">
            {changes.map((c) => (
              <li
                key={c.entity_id}
                className="flex items-center gap-2 px-3 py-2 text-callout"
              >
                <Badge tone="neutral">{t(ENTIDADE_SYNC[c.entity])}</Badge>
                <span className="min-w-0 flex-1 truncate font-medium">
                  {c.name}
                </span>
                <Badge tone={c.operation === 'create' ? 'success' : 'warning'}>
                  {t(`pages.configuracoes.syncOp.${c.operation}`)}
                </Badge>
              </li>
            ))}
          </ul>
        )}
      </div>
    </Card>
  )
}

/* ── Replicação ─────────────────────────────────────────────────────────── */

const PARTES = [
  ReplicatePart.agente,
  ReplicatePart.auditoria,
  ReplicatePart.campos,
  ReplicatePart.funis,
  ReplicatePart.automacoes,
  ReplicatePart.cadencias,
] as const

/**
 * O resumo por BLOCO, com a contagem de itens.
 *
 * "1 blocos copiados" dizia a mesma coisa para 172 campos e para nenhum — foi o
 * que deixou catorze replicações de um molde vazio passarem por sucesso. Aqui
 * cada bloco mostra quantos itens levou, e o que foi pulado diz por quê.
 */
function ResumoDosBlocos({ r }: { r: ReplicateResult }) {
  const { t } = useTranslation()
  const detalhes = r.detalhes ?? []
  if (detalhes.length === 0) {
    return (
      <>
        {t('pages.configuracoes.replicateOkResult', {
          count: r.applied_parts?.length ?? 0,
        })}
      </>
    )
  }
  return (
    <>
      {detalhes
        .map((d) => {
          const nome = t(`pages.configuracoes.part.${d.part}`)
          if (d.skipped_reason) {
            return `${nome}: ${t('pages.configuracoes.replicateSkipped')}`
          }
          const itens = `${nome}: ${t('pages.configuracoes.replicateItems', { count: d.items })}`
          return d.note ? `${itens} (${d.note})` : itens
        })
        .join(' · ')}
    </>
  )
}

function SecaoReplicacao({ accountId }: { accountId: string | null }) {
  const { t } = useTranslation()
  const { toast } = useToast()

  const contasQuery = useListAccounts()
  const contas = dados(contasQuery.data) ?? []
  const molde = contas.find((c) => c.id === accountId)
  const destinosPossiveis = contas.filter((c) => c.id !== accountId)

  const [partes, setPartes] = useState<Set<string>>(new Set(PARTES))
  const [destinos, setDestinos] = useState<Set<string>>(new Set())
  const [overwrite, setOverwrite] = useState(false)
  const [resultados, setResultados] = useState<ReplicateResult[] | null>(null)
  const [confirmandoSobrescrita, setConfirmandoSobrescrita] = useState(false)

  const replicar = useMutation({
    mutationFn: () =>
      replicateConfig(accountId ?? '', {
        targets: [...destinos],
        parts: [...partes] as ReplicatePart[],
        overwrite,
      }),
    onSuccess: (resp) => {
      const r = dados(resp)
      setResultados(r?.results ?? [])
      setConfirmandoSobrescrita(false)
    },
    onError: () =>
      toast({
        title: t('pages.configuracoes.replicateError'),
        tone: 'destructive',
      }),
  })

  const alternar = (set: Set<string>, valor: string): Set<string> => {
    const novo = new Set(set)
    if (novo.has(valor)) novo.delete(valor)
    else novo.add(valor)
    return novo
  }

  const podeReplicar =
    partes.size > 0 && destinos.size > 0 && !replicar.isPending

  return (
    <Card className="flex flex-col gap-5 p-5">
      <SecaoCabecalho titulo={t('pages.configuracoes.sectionReplication')} />
      {/* A direção precisa saltar aos olhos. Ela já era dita numa frase, e a
          frase se perdia entre os seletores: catorze replicações saíram da
          conta NOVA (vazia) para as antigas, quando a intenção era o contrário. */}
      <p className="rounded-md border border-border bg-muted/40 px-3 py-2 text-callout">
        {t('pages.configuracoes.replicateDirection')}{' '}
        <strong>{molde?.name ?? '—'}</strong>{' '}
        {t('pages.configuracoes.replicateDirectionTo')}
      </p>
      <p className="text-callout text-muted-foreground">
        {t('pages.configuracoes.replicateHelp2')}
      </p>

      <div className="flex flex-col gap-2">
        <Label>{t('pages.configuracoes.replicateParts')}</Label>
        <div className="grid grid-cols-2 gap-2 sm:grid-cols-3">
          {PARTES.map((p) => (
            <label key={p} className="flex items-center gap-2 text-callout">
              <input
                type="checkbox"
                className="size-4 accent-primary"
                checked={partes.has(p)}
                onChange={() => setPartes((s) => alternar(s, p))}
              />
              {t(`pages.configuracoes.part.${p}`)}
            </label>
          ))}
        </div>
      </div>

      <div className="flex flex-col gap-2">
        <Label>{t('pages.configuracoes.replicateTargets')}</Label>
        {destinosPossiveis.length === 0 ? (
          <p className="text-callout text-muted-foreground">
            {t('pages.configuracoes.replicateNoTargets')}
          </p>
        ) : (
          <div className="flex flex-col gap-1.5 rounded-md border p-3">
            {destinosPossiveis.map((c) => (
              <label key={c.id} className="flex items-center gap-2 text-callout">
                <input
                  type="checkbox"
                  className="size-4 accent-primary"
                  checked={destinos.has(c.id)}
                  onChange={() => setDestinos((s) => alternar(s, c.id))}
                />
                {c.name}
                {c.subdomain ? (
                  <span className="text-caption text-muted-foreground">
                    · {c.subdomain}
                  </span>
                ) : null}
              </label>
            ))}
          </div>
        )}
      </div>

      <label className="flex items-center gap-2 text-callout">
        <Switch checked={overwrite} onCheckedChange={setOverwrite} />
        {t('pages.configuracoes.replicateOverwrite')}
      </label>
      {overwrite ? (
        <p className="rounded-md bg-warning-subtle px-3 py-2 text-caption text-warning">
          {t('pages.configuracoes.replicateOverwriteWarn')}
        </p>
      ) : null}

      {resultados ? (
        <div className="flex flex-col gap-1.5">
          {resultados.map((r) => (
            <div
              key={r.account_id}
              className={
                r.ok
                  ? 'flex items-center gap-2 rounded-md bg-success-subtle px-3 py-2 text-callout text-success'
                  : 'flex items-center gap-2 rounded-md bg-destructive-subtle px-3 py-2 text-callout text-destructive'
              }
            >
              {r.ok ? (
                <CheckCircle2 className="size-4" />
              ) : (
                <XCircle className="size-4" />
              )}
              <span className="font-medium">{r.name}</span>
              <span className="min-w-0">
                {r.ok ? (
                  <ResumoDosBlocos r={r} />
                ) : (
                  (r.error ?? t('pages.configuracoes.replicateFailResult'))
                )}
              </span>
            </div>
          ))}
        </div>
      ) : null}

      <div>
        {/* Sem sobrescrever a cópia só acrescenta; com sobrescrever ela apaga
            o destino antes — só esse caminho pede confirmação (lacuna 15). */}
        <Button
          disabled={!podeReplicar}
          onClick={() =>
            overwrite ? setConfirmandoSobrescrita(true) : replicar.mutate()
          }
        >
          {replicar.isPending
            ? t('pages.configuracoes.replicating')
            : t('pages.configuracoes.replicate', { count: destinos.size })}
        </Button>
      </div>

      <ConfirmDialog
        open={confirmandoSobrescrita}
        onOpenChange={setConfirmandoSobrescrita}
        title={t('pages.configuracoes.replicateConfirmTitle', {
          count: destinos.size,
        })}
        description={t('pages.configuracoes.replicateConfirmBody')}
        confirmLabel={t('pages.configuracoes.replicateConfirmAction')}
        pending={replicar.isPending}
        onConfirm={() => replicar.mutate()}
      />
    </Card>
  )
}

/* ── auxiliares ─────────────────────────────────────────────────────────── */

function SecaoCabecalho({
  titulo,
  children,
}: {
  titulo: string
  children?: React.ReactNode
}) {
  return <CabecalhoDeSecao titulo={titulo}>{children}</CabecalhoDeSecao>
}

function ResultadoTeste({
  teste,
}: {
  teste: { ok: boolean; texto: string } | null
}) {
  if (!teste) return null
  return (
    <div
      className={
        teste.ok
          ? 'flex items-center gap-2 rounded-md bg-success-subtle px-3 py-2 text-callout text-success'
          : 'flex items-center gap-2 rounded-md bg-destructive-subtle px-3 py-2 text-callout text-destructive'
      }
    >
      {teste.ok ? (
        <CheckCircle2 className="size-4" />
      ) : (
        <XCircle className="size-4" />
      )}
      {teste.texto}
    </div>
  )
}
