import { useMutation, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { getListAgentModelsQueryKey } from '@/api/gen/endpoints/agent/agent'
import {
  getGetSettingsQueryKey,
  setDeepseekKey,
  testDeepseekKey,
  useGetSettings,
} from '@/api/gen/endpoints/settings/settings'
import { mensagemDoErro, tentarSalvoNaoImplementado } from '@/api/erros'
import { dados } from '@/api/unwrap'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card } from '@/components/ui/card'
import { ConfirmDialog } from '@/components/ui/confirm-dialog'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { useToast } from '@/components/ui/toast'
import { CabecalhoDeSecao } from '@/components/ui/cabecalho-de-secao'

/**
 * A chave da DeepSeek da conta. Mora em Configurações › Inteligência
 * artificial, junto das outras chaves de IA: quem procura "a chave da IA" vai
 * lá. O seletor de modelo, no Agente, diz onde configurar quando falta — o
 * servidor recusa a troca para a DeepSeek sem chave.
 *
 * O arranjo é o da OpenAI e da ElevenLabs: a da conta, senão a da plataforma.
 * O segredo nunca volta: a tela mostra só o final da chave.
 */
export function SecaoDeepseek({ accountId }: { accountId: string | null }) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const { toast } = useToast()
  const [key, setKey] = useState('')
  const [teste, setTeste] = useState<{ ok: boolean; texto: string } | null>(
    null,
  )
  // Remover a chave passa pelo diálogo (lacuna 15): o clique só o abre.
  const [confirmandoRemocao, setConfirmandoRemocao] = useState(false)

  const settingsQuery = useGetSettings(accountId ?? '', {
    query: { enabled: accountId !== null, retry: tentarSalvoNaoImplementado },
  })
  const settings = dados(settingsQuery.data)

  // O seletor de modelo lê as settings para habilitar a DeepSeek: as duas
  // consultas precisam refletir a chave nova juntas.
  const invalidar = () => {
    void queryClient.invalidateQueries({
      queryKey: getGetSettingsQueryKey(accountId ?? ''),
    })
    void queryClient.invalidateQueries({
      queryKey: getListAgentModelsQueryKey(accountId ?? ''),
    })
  }

  const salvar = useMutation({
    mutationFn: (valor: string) =>
      setDeepseekKey(accountId ?? '', { key: valor }),
    onSuccess: (_, valor) => {
      invalidar()
      setKey('')
      setTeste(null)
      setConfirmandoRemocao(false)
      toast({
        title: valor
          ? t('pages.agente.deepseekSalva')
          : t('pages.agente.deepseekRemovida'),
        tone: 'success',
      })
    },
    onError: (erro) =>
      toast({
        title: mensagemDoErro(erro) ?? t('pages.agente.saveError'),
        tone: 'destructive',
      }),
  })

  const testar = useMutation({
    mutationFn: () =>
      testDeepseekKey(
        accountId ?? '',
        key.trim() ? { key: key.trim() } : undefined,
      ),
    onSuccess: (resp) => {
      const r = dados(resp)
      setTeste(
        r?.ok
          ? {
              ok: true,
              texto: t('pages.agente.deepseekOk', {
                count: r.models_available ?? 0,
              }),
            }
          : { ok: false, texto: r?.error ?? t('pages.agente.deepseekFalhou') },
      )
    },
    onError: () =>
      setTeste({ ok: false, texto: t('pages.agente.deepseekFalhou') }),
  })

  const configurada = settings?.deepseek_configured ?? false
  const daConta = settings?.deepseek_source === 'account'

  return (
    <Card className="flex flex-col gap-4 p-5">
      <CabecalhoDeSecao titulo={t('pages.agente.deepseekTitulo')}>
        {settings ? (
          <Badge tone={configurada ? 'success' : 'neutral'}>
            {configurada
              ? daConta
                ? t('pages.agente.deepseekDaConta', {
                    fim: settings.deepseek_hint ?? '',
                  })
                : t('pages.agente.deepseekDaPlataforma')
              : t('pages.agente.deepseekSemChave')}
          </Badge>
        ) : null}
      </CabecalhoDeSecao>

      <p className="text-callout text-muted-foreground">
        {t('pages.agente.deepseekIntro')}
      </p>

      <div className="flex flex-col gap-1.5">
        <Label htmlFor="deepseek-key">{t('pages.agente.deepseekChave')}</Label>
        <Input
          id="deepseek-key"
          type="password"
          value={key}
          onChange={(e) => setKey(e.target.value)}
          placeholder="sk-…"
          autoComplete="off"
        />
        <p className="text-caption text-muted-foreground">
          {t('pages.agente.deepseekChaveDica')}
        </p>
      </div>

      {teste ? (
        <p
          className={
            teste.ok
              ? 'text-callout text-success'
              : 'text-callout text-destructive'
          }
        >
          {teste.texto}
        </p>
      ) : null}

      <div className="flex flex-wrap gap-2">
        <Button
          disabled={salvar.isPending || !key.trim()}
          onClick={() => salvar.mutate(key.trim())}
        >
          {salvar.isPending ? t('common.saving') : t('common.save')}
        </Button>
        <Button
          variant="outline"
          disabled={testar.isPending || (!key.trim() && !configurada)}
          onClick={() => testar.mutate()}
        >
          {testar.isPending
            ? t('pages.agente.deepseekTestando')
            : t('pages.agente.deepseekTestar')}
        </Button>
        {daConta ? (
          <Button
            variant="ghost"
            disabled={salvar.isPending}
            onClick={() => setConfirmandoRemocao(true)}
          >
            {t('pages.agente.deepseekRemover')}
          </Button>
        ) : null}
      </div>

      <ConfirmDialog
        open={confirmandoRemocao}
        onOpenChange={setConfirmandoRemocao}
        title={t('pages.agente.deepseekRemoverTitulo')}
        description={t('pages.agente.deepseekRemoverCorpo')}
        confirmLabel={t('pages.agente.deepseekRemoverConfirma')}
        pending={salvar.isPending}
        onConfirm={() => salvar.mutate('')}
      />
    </Card>
  )
}
