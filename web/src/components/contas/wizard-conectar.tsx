import { useMutation, useQueryClient } from '@tanstack/react-query'
import { useNavigate } from '@tanstack/react-router'
import { Building2, CheckCircle2, MessageCircle, XCircle } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import {
  createAccount,
  getListAccountsQueryKey,
  testKommoConnection,
} from '@/api/gen/endpoints/accounts/accounts'
import type { Account, KommoTestResponse } from '@/api/gen/model'
import { mensagemDoErro } from '@/api/erros'
import { dados } from '@/api/unwrap'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card } from '@/components/ui/card'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { useToast } from '@/components/ui/toast'
import { useAccountStore } from '@/lib/account'
import { cn } from '@/lib/utils'

/**
 * Wizard de conexão (PLANO-V2 §2.1): dois modos de conta.
 *
 *   com Kommo → subdomínio + token, testados contra o CRM antes de criar;
 *   só WhatsApp (solo) → sem CRM: apenas nome e cor.
 *
 * O modo e o passo vivem na URL (conectarSearchSchema) — recarregar no meio não
 * volta para a primeira tela. A exceção deliberada é o passo final: ele depende
 * da conta recém-criada, que só existe no estado deste componente; um reload ali
 * cai de volta na lista de contas, que é onde a conta já aparece.
 */

export type ModoConexao = 'kommo' | 'solo'

/** Paleta do avatar — mesmo espírito das cores que a listagem já usa. */
const CORES = [
  '#7c3aed',
  '#2563eb',
  '#0891b2',
  '#059669',
  '#ca8a04',
  '#ea580c',
  '#dc2626',
  '#db2777',
] as const

/**
 * Aceita o que o operador colar — "empresa", "empresa.kommo.com", uma URL
 * inteira — e reduz ao subdomínio puro, espelhando a normalização do servidor
 * para o campo passar na validação do contrato.
 */
function limparSubdominio(bruto: string): string {
  let s = bruto.trim().toLowerCase()
  s = s.replace(/^https?:\/\//, '')
  s = s.replace(/\/.*$/, '')
  s = s.replace(/\.(kommo|amocrm)\.com.*$/, '')
  return s
}

export function WizardConectar({ modo, passo }: { modo: ModoConexao; passo: number }) {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const [criada, setCriada] = useState<Account | null>(null)

  const irPara = (proximoModo: ModoConexao, proximoPasso: number) => {
    void navigate({
      to: '/contas/conectar',
      search: { modo: proximoModo, passo: proximoPasso },
    })
  }

  return (
    <div className="mx-auto flex w-full max-w-2xl flex-col gap-6 p-4 md:p-6">
      <div>
        <h1 className="text-xl font-semibold tracking-tight">{t('pages.conectar.title')}</h1>
        <p className="text-callout text-muted-foreground">{t('pages.conectar.subtitle')}</p>
      </div>

      <Passos atual={criada ? 3 : Math.min(passo, 2)} />

      {criada ? (
        <PassoPronto conta={criada} />
      ) : passo <= 1 ? (
        <PassoModo aoEscolher={(m) => irPara(m, 2)} />
      ) : (
        <PassoDados
          modo={modo}
          aoVoltar={() => irPara(modo, 1)}
          aoCriar={(conta) => setCriada(conta)}
        />
      )}
    </div>
  )
}

/* ── indicador de passos ────────────────────────────────────────────────── */

function Passos({ atual }: { atual: number }) {
  const { t } = useTranslation()
  const rotulos = [
    t('pages.conectar.stepModo'),
    t('pages.conectar.stepDados'),
    t('pages.conectar.stepPronto'),
  ]
  return (
    <ol className="flex items-center gap-2 text-caption" aria-label={t('pages.conectar.title')}>
      {rotulos.map((rotulo, i) => {
        const n = i + 1
        const ativo = n === atual
        const feito = n < atual
        return (
          <li key={rotulo} className="flex items-center gap-2">
            {i > 0 ? <span className="h-px w-6 bg-border" aria-hidden /> : null}
            <span
              className={cn(
                'flex size-5 items-center justify-center rounded-full border text-caption font-medium',
                ativo && 'border-primary bg-primary text-primary-foreground',
                feito && 'border-primary text-primary',
                !ativo && !feito && 'border-border text-muted-foreground',
              )}
              aria-current={ativo ? 'step' : undefined}
            >
              {n}
            </span>
            <span className={cn(ativo ? 'text-foreground' : 'text-muted-foreground')}>
              {rotulo}
            </span>
          </li>
        )
      })}
    </ol>
  )
}

/* ── passo 1: escolha do modo ───────────────────────────────────────────── */

function PassoModo({ aoEscolher }: { aoEscolher: (m: ModoConexao) => void }) {
  const { t } = useTranslation()

  const opcoes: Array<{
    modo: ModoConexao
    icone: typeof Building2
    titulo: string
    descricao: string
  }> = [
    {
      modo: 'kommo',
      icone: Building2,
      titulo: t('pages.conectar.modoKommoTitle'),
      descricao: t('pages.conectar.modoKommoDesc'),
    },
    {
      modo: 'solo',
      icone: MessageCircle,
      titulo: t('pages.conectar.modoSoloTitle'),
      descricao: t('pages.conectar.modoSoloDesc'),
    },
  ]

  return (
    <div className="grid gap-3 sm:grid-cols-2">
      {opcoes.map(({ modo, icone: Icone, titulo, descricao }) => (
        <button
          key={modo}
          type="button"
          onClick={() => aoEscolher(modo)}
          className="rounded-lg border bg-card p-5 text-left transition-colors hover:border-primary focus-visible:outline-2 focus-visible:outline-primary"
        >
          <Icone className="mb-3 size-6 text-primary" aria-hidden />
          <p className="font-medium">{titulo}</p>
          <p className="mt-1 text-callout text-muted-foreground">{descricao}</p>
        </button>
      ))}
    </div>
  )
}

/* ── passo 2: dados + criação ───────────────────────────────────────────── */

function PassoDados({
  modo,
  aoVoltar,
  aoCriar,
}: {
  modo: ModoConexao
  aoVoltar: () => void
  aoCriar: (conta: Account) => void
}) {
  const { t } = useTranslation()
  const { toast } = useToast()
  const queryClient = useQueryClient()
  const selecionarConta = useAccountStore((s) => s.setCurrentAccountId)

  const [nome, setNome] = useState('')
  const [cor, setCor] = useState<string>(CORES[0])
  const [subdominio, setSubdominio] = useState('')
  const [token, setToken] = useState('')
  const [teste, setTeste] = useState<KommoTestResponse | null>(null)

  const testar = useMutation({
    mutationFn: () =>
      testKommoConnection({ subdomain: limparSubdominio(subdominio), token }),
    onSuccess: (resp) => setTeste(dados(resp) ?? null),
    onError: (erro) => {
      setTeste(null)
      toast({
        title: mensagemDoErro(erro) ?? t('pages.conectar.testFail'),
        tone: 'destructive',
      })
    },
  })

  const criar = useMutation({
    mutationFn: () =>
      createAccount({
        name: nome.trim(),
        mode: modo,
        color: cor,
        ...(modo === 'kommo'
          ? { subdomain: limparSubdominio(subdominio), kommo_token: token }
          : {}),
      }),
    onSuccess: (resp) => {
      const conta = dados(resp)
      if (!conta) return
      // A conta nova vira a selecionada: o operador veio até aqui para usá-la.
      selecionarConta(conta.id)
      void queryClient.invalidateQueries({ queryKey: getListAccountsQueryKey() })
      aoCriar(conta)
    },
    onError: (erro) => {
      toast({
        title: mensagemDoErro(erro) ?? t('pages.conectar.criarErro'),
        tone: 'destructive',
      })
    },
  })

  const nomeOk = nome.trim().length >= 2
  const kommoOk = modo !== 'kommo' || (limparSubdominio(subdominio) !== '' && token.trim() !== '')
  const podeCriar = nomeOk && kommoOk && !criar.isPending

  return (
    <Card className="flex flex-col gap-5 p-5">
      <div className="flex flex-col gap-1.5">
        <Label htmlFor="conta-nome">{t('pages.conectar.nome')}</Label>
        <Input
          id="conta-nome"
          value={nome}
          onChange={(e) => setNome(e.target.value)}
          placeholder={t('pages.conectar.nomePlaceholder')}
          maxLength={120}
          autoComplete="off"
        />
      </div>

      <div className="flex flex-col gap-1.5">
        <span className="text-sm font-medium">{t('pages.conectar.cor')}</span>
        <div className="flex flex-wrap gap-2" role="radiogroup" aria-label={t('pages.conectar.cor')}>
          {CORES.map((c) => (
            <button
              key={c}
              type="button"
              role="radio"
              aria-checked={cor === c}
              aria-label={c}
              onClick={() => setCor(c)}
              className={cn(
                'size-7 rounded-full border-2 transition-transform',
                cor === c ? 'scale-110 border-foreground' : 'border-transparent',
              )}
              style={{ backgroundColor: c }}
            />
          ))}
        </div>
      </div>

      {modo === 'kommo' ? (
        <>
          <div className="flex flex-col gap-1.5">
            <Label htmlFor="conta-subdominio">{t('pages.conectar.subdominio')}</Label>
            <Input
              id="conta-subdominio"
              value={subdominio}
              onChange={(e) => {
                setSubdominio(e.target.value)
                setTeste(null)
              }}
              placeholder={t('pages.conectar.subdominioPlaceholder')}
              autoComplete="off"
            />
            <p className="text-caption text-muted-foreground">
              {t('pages.conectar.subdominioHint')}
            </p>
          </div>

          <div className="flex flex-col gap-1.5">
            <Label htmlFor="conta-token">{t('pages.conectar.token')}</Label>
            <Input
              id="conta-token"
              type="password"
              value={token}
              onChange={(e) => {
                setToken(e.target.value)
                setTeste(null)
              }}
              placeholder={t('pages.conectar.tokenPlaceholder')}
              autoComplete="off"
            />
            <p className="text-caption text-muted-foreground">{t('pages.conectar.tokenHint')}</p>
          </div>

          <div className="flex items-center gap-3">
            <Button
              type="button"
              variant="outline"
              disabled={
                testar.isPending || limparSubdominio(subdominio) === '' || token.trim() === ''
              }
              onClick={() => testar.mutate()}
            >
              {testar.isPending ? t('pages.conectar.testando') : t('pages.conectar.testar')}
            </Button>
            {teste ? (
              teste.ok ? (
                <Badge tone="success">
                  <CheckCircle2 aria-hidden />
                  {t('pages.conectar.testOk', {
                    account: teste.account ?? limparSubdominio(subdominio),
                    leads: teste.leads ?? 0,
                  })}
                </Badge>
              ) : (
                <Badge tone="destructive">
                  <XCircle aria-hidden />
                  {teste.error ?? t('pages.conectar.testFail')}
                </Badge>
              )
            ) : null}
          </div>
        </>
      ) : (
        <p className="text-callout text-muted-foreground">{t('pages.conectar.soloNota')}</p>
      )}

      <div className="flex items-center justify-between border-t pt-4">
        <Button type="button" variant="ghost" onClick={aoVoltar}>
          {t('pages.conectar.voltar')}
        </Button>
        <Button type="button" disabled={!podeCriar} onClick={() => criar.mutate()}>
          {criar.isPending ? t('pages.conectar.criando') : t('pages.conectar.criar')}
        </Button>
      </div>
    </Card>
  )
}

/* ── passo 3: pronto ────────────────────────────────────────────────────── */

function PassoPronto({ conta }: { conta: Account }) {
  const { t } = useTranslation()
  const navigate = useNavigate()

  return (
    <Card className="flex flex-col items-start gap-4 p-6">
      <CheckCircle2 className="size-8 text-success" aria-hidden />
      <div>
        <p className="text-lg font-semibold">
          {t('pages.conectar.prontoTitle', { name: conta.name })}
        </p>
        <p className="mt-1 text-callout text-muted-foreground">
          {conta.mode === 'solo'
            ? t('pages.conectar.prontoSoloBody')
            : t('pages.conectar.prontoKommoBody')}
        </p>
      </div>
      <div className="flex gap-3">
        <Button onClick={() => void navigate({ to: '/configuracoes' })}>
          {t('pages.conectar.irConfiguracoes')}
        </Button>
        <Button variant="outline" onClick={() => void navigate({ to: '/contas' })}>
          {t('pages.conectar.irContas')}
        </Button>
      </div>
    </Card>
  )
}
