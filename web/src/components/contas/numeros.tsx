import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { useMutation, useQueryClient } from '@tanstack/react-query'

import {
  addWhatsappNumber,
  removeWhatsappNumber,
  updateWhatsappNumberSettings,
  useListAvailableWhatsappNumbers,
  useListWhatsappNumbers,
  getListAvailableWhatsappNumbersQueryKey,
  getListWhatsappNumbersQueryKey,
} from '@/api/gen/endpoints/whatsapp/whatsapp'
import type { AvailableWhatsappNumber, WhatsappNumber, WhatsappStatus } from '@/api/gen/model'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card } from '@/components/ui/card'
import { ConfirmDialog } from '@/components/ui/confirm-dialog'
import { Input } from '@/components/ui/input'
import { Switch } from '@/components/ui/switch'
import { useToast } from '@/components/ui/toast'
import { CabecalhoDeSecao } from '@/components/ui/cabecalho-de-secao'
import { dados } from '@/api/unwrap'

/**
 * Os números de WhatsApp da conta.
 *
 * A tela existe para tirar o token da frente do usuário. Ele nasce no servidor
 * uazapi e não é recuperável depois — copiá-lo à mão era a única forma de
 * trazer um número, e a que mais dava errado. Aqui há dois botões: criar um
 * número novo, ou adotar um que já está no ar.
 */

const TOM: Record<WhatsappStatus, 'success' | 'warning' | 'neutral'> = {
  connected: 'success',
  waiting: 'warning',
  disconnected: 'neutral',
}

export function SecaoNumeros({ accountId }: { accountId: string | null }) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const { toast } = useToast()

  // Quais instâncias do servidor o admin marcou como sendo desta conta.
  const [marcados, setMarcados] = useState<Record<string, boolean>>({})
  // Remoção passa pelo diálogo (lacuna 15): o clique só escolhe o número.
  const [removendo, setRemovendo] = useState<WhatsappNumber | null>(null)

  const lista = useListWhatsappNumbers(accountId ?? '', { query: { enabled: accountId !== null } })
  const numeros = dados(lista.data) ?? []

  // A lista do servidor carrega sozinha: o caminho normal é o admin olhar as
  // instâncias que existem e apontar quais são desta conta. Esconder isso atrás
  // de um botão fazia parecer que só dava para criar número novo.
  const servidor = useListAvailableWhatsappNumbers(accountId ?? '', {
    query: { enabled: accountId !== null, retry: false },
  })
  const disponiveis: AvailableWhatsappNumber[] = dados(servidor.data) ?? []
  const escolhidos = disponiveis.filter((d) => marcados[d.name])

  const recarregar = () => {
    void queryClient.invalidateQueries({ queryKey: getListWhatsappNumbersQueryKey(accountId ?? '') })
    void queryClient.invalidateQueries({
      queryKey: getListAvailableWhatsappNumbersQueryKey(accountId ?? ''),
    })
  }

  const aoFalhar = (e: unknown) =>
    toast({
      title: mensagemDoErro(e) ?? t('pages.numeros.errorGeneric'),
      tone: 'destructive',
    })

  // Sem token no corpo: o servidor acha a instância pelo mesmo apelido e adota o
  // token dela. É o caminho do número que já está no ar.
  //
  // Em lote e em sequência, não em paralelo: são escritas na mesma conta, e uma
  // rajada de criações simultâneas só serviria para disputar a unicidade do
  // apelido entre si.
  const adotar = useMutation({
    mutationFn: async (nomes: string[]) => {
      const falhas: string[] = []
      for (const nome of nomes) {
        try {
          await addWhatsappNumber(accountId ?? '', { name: nome })
        } catch {
          falhas.push(nome)
        }
      }
      return falhas
    },
    onSuccess: (falhas) => {
      setMarcados({})
      recarregar()
      if (falhas.length > 0) {
        toast({ title: t('pages.numeros.adoptPartial', { nomes: falhas.join(', ') }), tone: 'destructive' })
        return
      }
      toast({ title: t('pages.numeros.adopted'), tone: 'success' })
    },
    onError: aoFalhar,
  })

  const remover = useMutation({
    mutationFn: (id: string) => removeWhatsappNumber(accountId ?? '', id),
    onSuccess: () => {
      setRemovendo(null)
      recarregar()
      toast({ title: t('pages.numeros.removed') })
    },
    onError: aoFalhar,
  })

  const configurar = useMutation({
    mutationFn: (v: { id: string; ai_enabled: boolean; source_label: string; token?: string }) =>
      updateWhatsappNumberSettings(accountId ?? '', v.id, {
        ai_enabled: v.ai_enabled,
        source_label: v.source_label,
        token: v.token,
      }),
    onSuccess: recarregar,
    onError: aoFalhar,
  })

  return (
    <Card className="flex flex-col gap-4 p-5">
      <CabecalhoDeSecao
        titulo={t('pages.numeros.title')}
        descricao={t('pages.numeros.subtitle')}
      />

      {numeros.length === 0 && !lista.isLoading ? (
        <p className="text-callout text-muted-foreground">{t('pages.numeros.empty')}</p>
      ) : null}

      <div className="flex flex-col gap-2">
        {numeros.map((n) => (
          <LinhaNumero
            key={n.id}
            numero={n}
            onConfig={(ai, src, token) =>
              configurar.mutate({ id: n.id, ai_enabled: ai, source_label: src, token })
            }
            onRemove={() => setRemovendo(n)}
            salvando={configurar.isPending}
          />
        ))}
      </div>

      {/* O caminho principal: o admin vê o que existe no servidor e aponta
          quais instâncias são desta conta. */}
      <div className="flex flex-col gap-2 border-t pt-4">
        <div className="flex items-baseline justify-between gap-2">
          <p className="text-callout font-medium">{t('pages.numeros.availableTitle')}</p>
          {servidor.isFetching ? (
            <span className="text-caption text-muted-foreground">{t('pages.numeros.searching')}</span>
          ) : null}
        </div>

        {servidor.isError ? (
          <p className="text-callout text-muted-foreground">{t('pages.numeros.serverUnreachable')}</p>
        ) : null}

        {!servidor.isError && !servidor.isFetching && disponiveis.length === 0 ? (
          <p className="text-callout text-muted-foreground">{t('pages.numeros.noneAvailable')}</p>
        ) : null}

        {disponiveis.map((d) => (
          <label
            key={d.name}
            className="flex cursor-pointer flex-wrap items-center justify-between gap-2 rounded-md border px-3 py-2"
          >
            <span className="flex items-center gap-3">
              <input
                type="checkbox"
                className="size-4"
                checked={marcados[d.name] ?? false}
                onChange={(e) => setMarcados((m) => ({ ...m, [d.name]: e.target.checked }))}
              />
              <span className="flex flex-col">
                <span className="text-body">{d.name}</span>
                <span className="text-caption text-muted-foreground">
                  {d.phone || t('pages.numeros.notPaired')}
                </span>
              </span>
            </span>
            {d.status ? (
              <Badge tone={d.connected ? 'success' : 'neutral'}>
                {t(`pages.configuracoes.waStatus.${d.status as WhatsappStatus}`)}
              </Badge>
            ) : null}
          </label>
        ))}

        {disponiveis.length > 0 ? (
          <div className="flex flex-wrap items-center gap-2">
            <Button
              disabled={adotar.isPending || escolhidos.length === 0}
              onClick={() => adotar.mutate(escolhidos.map((d) => d.name))}
            >
              {adotar.isPending
                ? t('common.saving')
                : t('pages.numeros.adoptSelected', { count: escolhidos.length })}
            </Button>
            <Button variant="ghost" size="sm" onClick={() => void servidor.refetch()}>
              {t('pages.numeros.refresh')}
            </Button>
          </div>
        ) : null}
        <p className="text-callout text-muted-foreground">{t('pages.numeros.availableHelp')}</p>
      </div>

      <ConfirmDialog
        open={removendo !== null}
        onOpenChange={(aberto) => {
          if (!aberto) setRemovendo(null)
        }}
        title={t('pages.numeros.removeTitle', { nome: removendo?.name ?? '' })}
        description={t('pages.numeros.removeBody')}
        confirmLabel={t('pages.numeros.remove')}
        pending={remover.isPending}
        onConfirm={() => {
          if (removendo) remover.mutate(removendo.id)
        }}
      />
    </Card>
  )
}

function LinhaNumero({
  numero,
  onConfig,
  onRemove,
  salvando,
}: {
  numero: WhatsappNumber
  onConfig: (aiEnabled: boolean, sourceLabel: string, token?: string) => void
  onRemove: () => void
  salvando: boolean
}) {
  const { t } = useTranslation()
  const [fonte, setFonte] = useState(numero.source_label ?? '')
  const [token, setToken] = useState('')
  const ia = numero.ai_enabled ?? true

  return (
    <div className="flex flex-col gap-2 rounded-md border p-3">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex flex-col">
          <span className="text-body font-medium">{numero.name}</span>
          <span className="text-caption text-muted-foreground">
            {numero.phone || t('pages.numeros.notPaired')}
          </span>
        </div>
        <div className="flex items-center gap-2">
          <Badge tone={TOM[numero.status]}>{t(`pages.configuracoes.waStatus.${numero.status}`)}</Badge>
          {/* Sem token o número não envia nem recebe: é a pendência que a tela
              precisa gritar, senão o operador acha que está tudo certo. */}
          {numero.has_token === false ? (
            <Badge tone="warning">{t('pages.numeros.noToken')}</Badge>
          ) : null}
        </div>
      </div>

      <div className="flex flex-wrap items-center gap-3">
        <label className="flex items-center gap-2 text-callout">
          <Switch checked={ia} onCheckedChange={(v) => onConfig(v, fonte)} disabled={salvando} />
          {t('pages.numeros.aiAnswers')}
        </label>
        <Input
          className="h-8 max-w-[240px]"
          value={fonte}
          onChange={(e) => setFonte(e.target.value)}
          onBlur={() => {
            if ((numero.source_label ?? '') !== fonte) onConfig(ia, fonte)
          }}
          placeholder={t('pages.numeros.sourcePlaceholder')}
        />
        <Button size="sm" variant="ghost" onClick={onRemove}>
          {t('pages.numeros.remove')}
        </Button>
      </div>

      {/* O token só é digitado para SUBSTITUIR: nunca volta do servidor, então o
          campo nasce vazio mesmo num número que já tem um. Trocar aqui evita
          apagar e recadastrar o número, o que perderia o vínculo das conversas
          que entraram por ele. */}
      <div className="flex flex-wrap items-center gap-2">
        <Input
          className="h-8 max-w-[320px]"
          type="password"
          autoComplete="off"
          value={token}
          onChange={(e) => setToken(e.target.value)}
          placeholder={t('pages.numeros.tokenPlaceholder')}
        />
        <Button
          size="sm"
          variant="outline"
          disabled={salvando || token.trim() === ''}
          onClick={() => {
            onConfig(ia, fonte, token.trim())
            setToken('')
          }}
        >
          {t('pages.numeros.replaceToken')}
        </Button>
      </div>
      {!ia ? (
        <p className="text-caption text-muted-foreground">{t('pages.numeros.aiOffHelp')}</p>
      ) : null}
    </div>
  )
}

/** mensagemDoErro tira a frase que a API escreveu — ela diz o que fazer. */
function mensagemDoErro(e: unknown): string | undefined {
  const corpo = (e as { data?: { message?: string } } | undefined)?.data
  return corpo?.message
}
