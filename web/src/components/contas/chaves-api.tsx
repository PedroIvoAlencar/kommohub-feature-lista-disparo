import { useMutation, useQueryClient } from '@tanstack/react-query'
import { BookOpen, Trash2 } from 'lucide-react'
import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'

import {
  createApiKey,
  getListApiKeysQueryKey,
  revokeApiKey,
  useListApiKeys,
} from '@/api/gen/endpoints/api-keys/api-keys'
import {
  ApiKeyRole,
  type ApiKey,
  type ApiKeyCreated,
} from '@/api/gen/model'
import { mensagemDoErro, tentarSalvoNaoImplementado } from '@/api/erros'
import { dados } from '@/api/unwrap'
import { CampoCopiavel } from '@/components/contas/campo-copiavel'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card } from '@/components/ui/card'
import { CabecalhoDeSecao } from '@/components/ui/cabecalho-de-secao'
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
import { useToast } from '@/components/ui/toast'

const PAPEIS = [ApiKeyRole.operator, ApiKeyRole.viewer] as const

function dataCurta(iso: string) {
  return new Date(iso).toLocaleString('pt-BR', {
    dateStyle: 'short',
    timeStyle: 'short',
  })
}

/**
 * Chaves de API da conta, para sistemas de fora integrarem. Só o admin da
 * conta vê. A chave inteira aparece uma vez, no diálogo depois de criar — a
 * lista mostra só o final dela, como os outros segredos do painel.
 */
export function SecaoChavesApi({ accountId }: { accountId: string | null }) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const { toast } = useToast()

  const query = useListApiKeys(accountId ?? '', {
    query: { enabled: accountId !== null, retry: tentarSalvoNaoImplementado },
  })
  const chaves = useMemo<ApiKey[]>(() => dados(query.data) ?? [], [query.data])

  const invalidar = () =>
    queryClient.invalidateQueries({
      queryKey: getListApiKeysQueryKey(accountId ?? ''),
    })
  const erro = (e: unknown, padrao: string) =>
    toast({ title: mensagemDoErro(e) ?? padrao, tone: 'destructive' })

  const [nome, setNome] = useState('')
  const [papel, setPapel] = useState<ApiKeyRole>(ApiKeyRole.operator)
  // A chave recém-criada mora só aqui, enquanto o diálogo está aberto: fechar
  // é perdê-la de vez, e o diálogo diz isso.
  const [criada, setCriada] = useState<ApiKeyCreated | null>(null)

  const criar = useMutation({
    mutationFn: () =>
      createApiKey(accountId ?? '', { name: nome.trim(), role: papel }),
    onSuccess: (resp) => {
      const nova = dados(resp)
      if (nova) setCriada(nova)
      setNome('')
      setPapel(ApiKeyRole.operator)
      void invalidar()
    },
    onError: (e) => erro(e, t('pages.configuracoes.chavesApi.erroCriar')),
  })

  const [revogando, setRevogando] = useState<ApiKey | null>(null)
  const revogar = useMutation({
    mutationFn: (id: string) => revokeApiKey(accountId ?? '', id),
    onSuccess: () => {
      setRevogando(null)
      void invalidar()
      toast({ title: t('pages.configuracoes.chavesApi.revogada') })
    },
    onError: (e) => erro(e, t('pages.configuracoes.chavesApi.erroRevogar')),
  })

  return (
    <Card className="flex flex-col gap-5 p-5">
      <CabecalhoDeSecao titulo={t('pages.configuracoes.sectionApiKeys')} />
      <p className="text-callout text-muted-foreground">
        {t('pages.configuracoes.chavesApi.hint')}
      </p>
      <div>
        <Button variant="outline" size="sm" asChild>
          <a href="/docs/" target="_blank" rel="noopener">
            <BookOpen className="size-4" />
            {t('pages.configuracoes.chavesApi.verDocs')}
          </a>
        </Button>
      </div>

      {/* Nova chave */}
      <div className="flex flex-col gap-3 rounded-lg border border-border p-4">
        <p className="text-callout font-medium">
          {t('pages.configuracoes.chavesApi.novaTitulo')}
        </p>
        <div className="grid gap-3 sm:grid-cols-2">
          <div className="flex flex-col gap-1.5">
            <Label htmlFor="chave-nome">
              {t('pages.configuracoes.chavesApi.nome')}
            </Label>
            <Input
              id="chave-nome"
              value={nome}
              maxLength={80}
              onChange={(e) => setNome(e.target.value)}
              placeholder={t('pages.configuracoes.chavesApi.nomePlaceholder')}
            />
          </div>
          <div className="flex flex-col gap-1.5">
            <Label>{t('pages.configuracoes.chavesApi.papel')}</Label>
            <Select
              value={papel}
              onValueChange={(v) => setPapel(v as ApiKeyRole)}
            >
              <SelectTrigger>
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                {PAPEIS.map((p) => (
                  <SelectItem key={p} value={p}>
                    {t(`pages.configuracoes.chavesApi.papeis.${p}`)}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </div>
        </div>
        <div className="flex items-center gap-3">
          <Button
            size="sm"
            disabled={nome.trim() === '' || criar.isPending}
            onClick={() => criar.mutate()}
          >
            {t('pages.configuracoes.chavesApi.criar')}
          </Button>
          <p className="text-caption text-muted-foreground">
            {t('pages.configuracoes.chavesApi.novaAjuda')}
          </p>
        </div>
      </div>

      {/* Lista */}
      {chaves.length === 0 ? (
        <EmptyState title={t('pages.configuracoes.chavesApi.vazio')} />
      ) : (
        <ul className="flex flex-col divide-y divide-border rounded-lg border border-border">
          {chaves.map((c) => (
            <li key={c.id} className="flex flex-wrap items-center gap-3 px-4 py-3">
              <div className="min-w-0 flex-1">
                <div className="flex flex-wrap items-center gap-2">
                  <span className="text-callout font-medium">{c.name}</span>
                  <span className="font-mono text-caption text-muted-foreground">
                    kh_{c.hint}
                  </span>
                  <Badge tone={c.role === 'operator' ? 'warning' : 'neutral'}>
                    {t(`pages.configuracoes.chavesApi.papeisCurtos.${c.role}`)}
                  </Badge>
                </div>
                <p className="truncate text-caption text-muted-foreground">
                  {t('pages.configuracoes.chavesApi.criadaPor', {
                    nome: c.created_by_name,
                    quando: dataCurta(c.created_at),
                  })}
                  {' · '}
                  {c.last_used_at
                    ? t('pages.configuracoes.chavesApi.usadaEm', {
                        quando: dataCurta(c.last_used_at),
                      })
                    : t('pages.configuracoes.chavesApi.nuncaUsada')}
                </p>
              </div>
              <Button
                variant="outline"
                size="icon"
                aria-label={t('pages.configuracoes.chavesApi.revogar')}
                onClick={() => setRevogando(c)}
              >
                <Trash2 className="size-4" />
              </Button>
            </li>
          ))}
        </ul>
      )}

      <ConfirmDialog
        open={revogando !== null}
        onOpenChange={(aberto) => {
          if (!aberto) setRevogando(null)
        }}
        title={t('pages.configuracoes.chavesApi.revogarTitulo', {
          nome: revogando?.name ?? '',
        })}
        description={t('pages.configuracoes.chavesApi.revogarCorpo')}
        confirmLabel={t('pages.configuracoes.chavesApi.revogar')}
        pending={revogar.isPending}
        onConfirm={() => {
          if (revogando) revogar.mutate(revogando.id)
        }}
      />

      <Dialog
        open={criada !== null}
        onOpenChange={(aberto) => {
          if (!aberto) setCriada(null)
        }}
      >
        <DialogContent>
          <DialogHeader>
            <DialogTitle>
              {t('pages.configuracoes.chavesApi.criadaTitulo', {
                nome: criada?.name ?? '',
              })}
            </DialogTitle>
          </DialogHeader>
          <p className="text-callout text-destructive">
            {t('pages.configuracoes.chavesApi.umaVezSo')}
          </p>
          {criada ? (
            <div className="flex flex-col gap-4">
              <CampoCopiavel
                titulo={t('pages.configuracoes.chavesApi.chave')}
                ajuda={t('pages.configuracoes.chavesApi.chaveAjuda')}
                valor={criada.secret}
              />
              <CampoCopiavel
                titulo={t('pages.configuracoes.chavesApi.contaId')}
                ajuda={t('pages.configuracoes.chavesApi.contaIdAjuda')}
                valor={criada.account_id}
              />
            </div>
          ) : null}
          <DialogFooter>
            <Button onClick={() => setCriada(null)}>
              {t('pages.configuracoes.chavesApi.guardei')}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </Card>
  )
}
