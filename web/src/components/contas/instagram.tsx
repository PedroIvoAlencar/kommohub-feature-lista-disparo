import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { useMutation, useQueryClient } from '@tanstack/react-query'

import {
  connectInstagram,
  disconnectInstagramAccount,
  getGetInstagramAppQueryKey,
  getListInstagramAccountsQueryKey,
  setInstagramApp,
  updateInstagramAccount,
  useGetInstagramApp,
  useListInstagramAccounts,
} from '@/api/gen/endpoints/instagram/instagram'
import type { InstagramAccount, InstagramAccountPatch, InstagramAccountStatus } from '@/api/gen/model'
import { mensagemDoErro } from '@/api/erros'
import { dados } from '@/api/unwrap'
import { CampoCopiavel } from '@/components/contas/campo-copiavel'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { CabecalhoDeSecao } from '@/components/ui/cabecalho-de-secao'
import { Card } from '@/components/ui/card'
import { ConfirmDialog } from '@/components/ui/confirm-dialog'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Switch } from '@/components/ui/switch'
import { Textarea } from '@/components/ui/textarea'
import { useToast } from '@/components/ui/toast'
import { usePodeAjustarEnvios } from '@/lib/permissoes'

/**
 * O Instagram Direct, pelo app da Meta do próprio cliente.
 *
 * A tela é um passo a passo porque metade do trabalho acontece fora dela, no
 * painel da Meta: criar o app, colar aqui o id e a chave, colar lá o que esta
 * tela devolve. Cada valor que precisa ir para a Meta tem o botão de copiar ao
 * lado — digitar URL e token à mão era o erro mais provável de todo o caminho.
 */

const TOM: Record<InstagramAccountStatus, 'success' | 'warning' | 'neutral'> = {
  active: 'success',
  expired: 'warning',
  revoked: 'neutral',
}

/** Motivos que o retorno da Meta traz na URL (`instagram_erro`). */
const ERROS_DA_VOLTA = ['estado_invalido', 'autorizacao_negada', 'troca_falhou', 'webhooks'] as const

export function SecaoInstagram({
  accountId,
  voltaDaMeta,
}: {
  accountId: string | null
  /** O que a Meta devolveu ao terminar a autorização, lido da URL. */
  voltaDaMeta?: { conectado?: boolean; erro?: string }
}) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const { toast } = useToast()
  const podeEditar = usePodeAjustarEnvios()
  const conta = accountId ?? ''

  const app = dados(useGetInstagramApp(conta, { query: { enabled: accountId !== null } }).data)
  const contas = dados(useListInstagramAccounts(conta, { query: { enabled: accountId !== null } }).data) ?? []

  const recarregar = () => {
    void queryClient.invalidateQueries({ queryKey: getGetInstagramAppQueryKey(conta) })
    void queryClient.invalidateQueries({ queryKey: getListInstagramAccountsQueryKey(conta) })
  }
  const aoFalhar = (e: unknown) => toast({ title: mensagemDoErro(e) ?? t('pages.instagram.erro'), tone: 'destructive' })

  const conectar = useMutation({
    mutationFn: async () => dados(await connectInstagram(conta)),
    onSuccess: (r) => {
      // A autorização acontece na Meta; a volta cai de novo nesta tela.
      if (r?.authorize_url) window.location.assign(r.authorize_url)
    },
    onError: aoFalhar,
  })

  const erroDaVolta = ERROS_DA_VOLTA.find((e) => e === voltaDaMeta?.erro)

  return (
    <Card className="flex flex-col gap-5 p-5">
      <CabecalhoDeSecao titulo={t('pages.instagram.titulo')} descricao={t('pages.instagram.descricao')} />

      {voltaDaMeta?.conectado ? (
        <p role="status" className="rounded-md border border-border px-3 py-2 text-callout">
          {t('pages.instagram.volta.conectado')}
        </p>
      ) : null}
      {voltaDaMeta?.erro ? (
        <p role="alert" className="rounded-md border border-destructive/40 px-3 py-2 text-callout text-destructive">
          {t(`pages.instagram.volta.${erroDaVolta ?? 'troca_falhou'}`)}
        </p>
      ) : null}

      {/* O Instagram nativo do Kommo recebe as mesmas mensagens: com os dois
          ligados, o lead leva duas respostas. O aviso fica no alto porque é a
          primeira coisa a fazer. */}
      <p className="rounded-md border border-border bg-muted/40 px-3 py-2 text-callout">{t('pages.instagram.avisoKommo')}</p>

      {contas.length > 0 ? (
        <section className="flex flex-col gap-2" aria-label={t('pages.instagram.contas')}>
          {contas.map((c) => (
            <ContaInstagram key={c.id} accountId={conta} conta={c} podeEditar={podeEditar} onMudou={recarregar} />
          ))}
        </section>
      ) : null}

      <ol className="flex list-decimal flex-col gap-5 pl-5">
        <li className="flex flex-col gap-2">
          <p className="text-callout">{t('pages.instagram.passos.criarApp')}</p>
        </li>
        <li className="flex flex-col gap-2">
          <p className="text-callout">{t('pages.instagram.passos.colarApp')}</p>
          <FormularioDoApp
            key={`${app?.app_id ?? ''}|${app?.app_secret_hint ?? ''}`}
            accountId={conta}
            appId={app?.app_id ?? ''}
            dicaDoSegredo={app?.app_secret_hint}
            dicaDoSegredoMeta={app?.meta_app_secret_hint}
            podeEditar={podeEditar}
            onSalvo={recarregar}
          />
        </li>
        <li className="flex flex-col gap-2">
          <p className="text-callout">{t('pages.instagram.passos.retorno')}</p>
          {app ? (
            <CampoCopiavel titulo={t('pages.instagram.campos.retorno')} ajuda={t('pages.instagram.campos.retornoAjuda')} valor={app.redirect_uri} />
          ) : null}
        </li>
        <li className="flex flex-col gap-2">
          <p className="text-callout">{t('pages.instagram.passos.webhook')}</p>
          {app ? (
            <>
              <CampoCopiavel titulo={t('pages.instagram.campos.webhook')} ajuda={t('pages.instagram.campos.webhookAjuda')} valor={app.webhook_url} />
              <CampoCopiavel titulo={t('pages.instagram.campos.verificacao')} ajuda={t('pages.instagram.campos.verificacaoAjuda')} valor={app.verify_token} />
            </>
          ) : null}
        </li>
        <li className="flex flex-col gap-2">
          <p className="text-callout">{t('pages.instagram.passos.publicar')}</p>
        </li>
        <li className="flex flex-col gap-2">
          <p className="text-callout">{t('pages.instagram.passos.conectar')}</p>
          {podeEditar ? (
            <div>
              <Button onClick={() => conectar.mutate()} disabled={!app?.configured || conectar.isPending}>
                {conectar.isPending ? t('pages.instagram.indoParaMeta') : t('pages.instagram.conectar')}
              </Button>
            </div>
          ) : null}
          {app && !app.configured ? <p className="text-caption text-muted-foreground">{t('pages.instagram.semApp')}</p> : null}
        </li>
      </ol>
    </Card>
  )
}

function FormularioDoApp({
  accountId,
  appId,
  dicaDoSegredo,
  dicaDoSegredoMeta,
  podeEditar,
  onSalvo,
}: {
  accountId: string
  appId: string
  dicaDoSegredo?: string
  dicaDoSegredoMeta?: string
  podeEditar: boolean
  onSalvo: () => void
}) {
  const { t } = useTranslation()
  const { toast } = useToast()
  const [id, setId] = useState(appId)
  // Os segredos nunca voltam do servidor: os campos nascem vazios e só
  // SUBSTITUEM o gravado quando preenchidos.
  const [segredo, setSegredo] = useState('')
  const [segredoMeta, setSegredoMeta] = useState('')

  const salvar = useMutation({
    mutationFn: () =>
      setInstagramApp(accountId, {
        app_id: id.trim(),
        ...(segredo.trim() ? { app_secret: segredo.trim() } : {}),
        ...(segredoMeta.trim() ? { meta_app_secret: segredoMeta.trim() } : {}),
      }),
    onSuccess: () => {
      onSalvo()
      toast({ title: t('pages.instagram.appSalvo'), tone: 'success' })
    },
  })

  return (
    <form
      className="flex max-w-lg flex-col gap-3"
      onSubmit={(e) => {
        e.preventDefault()
        salvar.mutate()
      }}
    >
      <div className="flex flex-col gap-1.5">
        <Label htmlFor="instagram-app-id">{t('pages.instagram.campos.appId')}</Label>
        <Input id="instagram-app-id" value={id} onChange={(e) => setId(e.target.value)} disabled={!podeEditar} autoComplete="off" />
      </div>
      <div className="flex flex-col gap-1.5">
        <Label htmlFor="instagram-app-secret">{t('pages.instagram.campos.appSecret')}</Label>
        <Input
          id="instagram-app-secret"
          type="password"
          autoComplete="off"
          value={segredo}
          onChange={(e) => setSegredo(e.target.value)}
          disabled={!podeEditar}
          placeholder={dicaDoSegredo ? t('pages.instagram.campos.gravado', { dica: dicaDoSegredo }) : undefined}
        />
      </div>
      <div className="flex flex-col gap-1.5">
        <Label htmlFor="instagram-meta-secret">{t('pages.instagram.campos.metaSecret')}</Label>
        <Input
          id="instagram-meta-secret"
          type="password"
          autoComplete="off"
          value={segredoMeta}
          onChange={(e) => setSegredoMeta(e.target.value)}
          disabled={!podeEditar}
          placeholder={dicaDoSegredoMeta ? t('pages.instagram.campos.gravado', { dica: dicaDoSegredoMeta }) : undefined}
        />
        <p className="text-caption text-muted-foreground">{t('pages.instagram.campos.metaSecretAjuda')}</p>
      </div>
      {salvar.isError ? (
        <p role="alert" className="text-callout text-destructive">
          {mensagemDoErro(salvar.error) ?? t('pages.instagram.erro')}
        </p>
      ) : null}
      {podeEditar ? (
        <div>
          <Button type="submit" variant="outline" disabled={!id.trim() || salvar.isPending}>
            {salvar.isPending ? t('common.saving') : t('pages.instagram.salvarApp')}
          </Button>
        </div>
      ) : null}
    </form>
  )
}

function ContaInstagram({
  accountId,
  conta,
  podeEditar,
  onMudou,
}: {
  accountId: string
  conta: InstagramAccount
  podeEditar: boolean
  onMudou: () => void
}) {
  const { t } = useTranslation()
  const { toast } = useToast()
  const [fonte, setFonte] = useState(conta.source_label)
  const [aviso, setAviso] = useState(conta.bot_disclosure)
  const [desconectando, setDesconectando] = useState(false)

  const ajustar = useMutation({
    mutationFn: (patch: InstagramAccountPatch) => updateInstagramAccount(accountId, conta.id, patch),
    onSuccess: onMudou,
    onError: (e) => toast({ title: mensagemDoErro(e) ?? t('pages.instagram.erro'), tone: 'destructive' }),
  })
  const desconectar = useMutation({
    mutationFn: () => disconnectInstagramAccount(accountId, conta.id),
    onSuccess: () => {
      setDesconectando(false)
      onMudou()
      toast({ title: t('pages.instagram.desconectada') })
    },
    onError: (e) => toast({ title: mensagemDoErro(e) ?? t('pages.instagram.erro'), tone: 'destructive' }),
  })
  const idAviso = `instagram-aviso-${conta.id}`

  return (
    <div className="flex flex-col gap-3 rounded-md border p-3">
      <div className="flex flex-wrap items-start justify-between gap-2">
        <div className="flex flex-col">
          <span className="text-body font-medium">@{conta.username}</span>
          {conta.name ? <span className="text-caption text-muted-foreground">{conta.name}</span> : null}
        </div>
        <Badge tone={TOM[conta.status]}>{t(`pages.instagram.status.${conta.status}`)}</Badge>
      </div>
      {conta.status === 'expired' ? <p className="text-callout">{t('pages.instagram.expirada')}</p> : null}

      {conta.status === 'active' ? (
        <>
          <label className="flex items-center gap-2 text-callout">
            <Switch
              checked={conta.ai_enabled}
              onCheckedChange={(v) => ajustar.mutate({ ai_enabled: v })}
              disabled={!podeEditar || ajustar.isPending}
            />
            {t('pages.instagram.iaAtende')}
          </label>
          <div className="flex flex-col gap-1.5">
            <Label htmlFor={`instagram-fonte-${conta.id}`}>{t('pages.instagram.fonte')}</Label>
            <Input
              id={`instagram-fonte-${conta.id}`}
              className="max-w-xs"
              value={fonte}
              disabled={!podeEditar}
              onChange={(e) => setFonte(e.target.value)}
              onBlur={() => {
                if (fonte.trim() !== conta.source_label) ajustar.mutate({ source_label: fonte })
              }}
            />
          </div>
          <div className="flex flex-col gap-1.5">
            <Label htmlFor={idAviso}>{t('pages.instagram.aviso')}</Label>
            <Textarea id={idAviso} rows={2} value={aviso} disabled={!podeEditar} onChange={(e) => setAviso(e.target.value)} />
            <p className="text-caption text-muted-foreground">{t('pages.instagram.avisoAjuda')}</p>
            {podeEditar ? (
              <div>
                <Button
                  size="sm"
                  variant="outline"
                  disabled={!aviso.trim() || aviso === conta.bot_disclosure || ajustar.isPending}
                  onClick={() => ajustar.mutate({ bot_disclosure: aviso })}
                >
                  {t('pages.instagram.salvarAviso')}
                </Button>
              </div>
            ) : null}
          </div>
        </>
      ) : null}

      {podeEditar && conta.status !== 'revoked' ? (
        <div>
          <Button size="sm" variant="ghost" onClick={() => setDesconectando(true)}>
            {t('pages.instagram.desconectar')}
          </Button>
        </div>
      ) : null}

      <ConfirmDialog
        open={desconectando}
        onOpenChange={setDesconectando}
        title={t('pages.instagram.desconectarTitulo', { usuario: conta.username })}
        description={t('pages.instagram.desconectarTexto')}
        confirmLabel={t('pages.instagram.desconectar')}
        pending={desconectar.isPending}
        onConfirm={() => desconectar.mutate()}
      />
    </div>
  )
}
