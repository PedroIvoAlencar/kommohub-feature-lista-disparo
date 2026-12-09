import { useMutation, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import {
  getGetSettingsQueryKey,
  setElevenlabs,
  testElevenlabs,
  useGetSettings,
} from '@/api/gen/endpoints/settings/settings'
import { tentarSalvoNaoImplementado } from '@/api/erros'
import { dados } from '@/api/unwrap'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card } from '@/components/ui/card'
import { ConfirmDialog } from '@/components/ui/confirm-dialog'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Switch } from '@/components/ui/switch'
import { useToast } from '@/components/ui/toast'
import { CabecalhoDeSecao } from '@/components/ui/cabecalho-de-secao'

/**
 * Resposta em áudio (ElevenLabs): lead que manda nota de voz recebe a resposta
 * do agente como nota de voz. A chave segue o arranjo da OpenAI — da conta,
 * senão a da plataforma — e a voz vazia usa a padrão em português.
 *
 * Mora em Configurações › Inteligência artificial, com as outras chaves de IA:
 * a chave é o que o operador vem procurar, e o interruptor de responder em
 * áudio só funciona com ela ao lado. Busca as configurações sozinha — assim a
 * seção pode morar em qualquer página sem depender de quem a monta.
 */
export function SecaoElevenlabs({ accountId }: { accountId: string | null }) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const { toast } = useToast()
  const [key, setKey] = useState('')
  const [voiceId, setVoiceId] = useState('')
  const [teste, setTeste] = useState<{ ok: boolean; texto: string } | null>(
    null,
  )
  // Remover a chave passa pelo diálogo (lacuna 15): o clique só o abre.
  const [confirmandoRemocao, setConfirmandoRemocao] = useState(false)

  const settingsQuery = useGetSettings(accountId ?? '', {
    query: { enabled: accountId !== null, retry: tentarSalvoNaoImplementado },
  })
  const settings = dados(settingsQuery.data)

  const invalidar = () =>
    void queryClient.invalidateQueries({
      queryKey: getGetSettingsQueryKey(accountId ?? ''),
    })

  const salvar = useMutation({
    // Só o que foi digitado entra no corpo: omitir mantém o gravado. Remover a
    // chave é ação explícita do botão ao lado, nunca efeito colateral.
    mutationFn: () =>
      setElevenlabs(accountId ?? '', {
        ...(key.trim() ? { key: key.trim() } : {}),
        ...(voiceId.trim() ? { voice_id: voiceId.trim() } : {}),
      }),
    onSuccess: () => {
      invalidar()
      setKey('')
      setVoiceId('')
      setTeste(null)
      toast({ title: t('pages.configuracoes.saved'), tone: 'success' })
    },
    onError: () =>
      toast({ title: t('pages.configuracoes.saveError'), tone: 'destructive' }),
  })

  const removerChave = useMutation({
    mutationFn: () => setElevenlabs(accountId ?? '', { key: '' }),
    onSuccess: () => {
      invalidar()
      setConfirmandoRemocao(false)
      toast({
        title: t('pages.configuracoes.vozChaveRemovida'),
        tone: 'success',
      })
    },
    onError: () =>
      toast({ title: t('pages.configuracoes.saveError'), tone: 'destructive' }),
  })

  const alternarEspelho = useMutation({
    mutationFn: (ligada: boolean) =>
      setElevenlabs(accountId ?? '', { responder_com_audio: ligada }),
    onSuccess: () => {
      invalidar()
      toast({ title: t('pages.configuracoes.saved'), tone: 'success' })
    },
    onError: () =>
      toast({ title: t('pages.configuracoes.saveError'), tone: 'destructive' }),
  })

  const testar = useMutation({
    mutationFn: () =>
      testElevenlabs(
        accountId ?? '',
        key.trim() ? { key: key.trim() } : undefined,
      ),
    onSuccess: (resp) => {
      const r = dados(resp)
      setTeste(
        r?.ok
          ? {
              ok: true,
              texto: t('pages.configuracoes.vozOk', { count: r.voices ?? 0 }),
            }
          : { ok: false, texto: r?.error ?? t('pages.configuracoes.testFail') },
      )
    },
    onError: () =>
      setTeste({ ok: false, texto: t('pages.configuracoes.testFail') }),
  })

  const configurada = settings?.elevenlabs_configured ?? false
  const daConta = settings?.elevenlabs_source === 'account'

  return (
    <Card className="flex flex-col gap-4 p-5">
      <CabecalhoDeSecao titulo={t('pages.configuracoes.sectionVoz')}>
        {settings ? (
          <Badge tone={configurada ? 'success' : 'neutral'}>
            {configurada
              ? daConta
                ? t('pages.configuracoes.vozChaveDaConta')
                : t('pages.configuracoes.vozChaveDaPlataforma')
              : t('pages.configuracoes.vozNaoConfigurada')}
          </Badge>
        ) : null}
      </CabecalhoDeSecao>

      <p className="text-callout text-muted-foreground">
        {t('pages.configuracoes.vozIntro')}
      </p>

      <div className="flex flex-col gap-1.5">
        <Label htmlFor="voz-key">{t('pages.configuracoes.vozKey')}</Label>
        <Input
          id="voz-key"
          type="password"
          value={key}
          onChange={(e) => setKey(e.target.value)}
          autoComplete="off"
        />
        <p className="text-caption text-muted-foreground">
          {t('pages.configuracoes.vozKeyHint')}
        </p>
      </div>

      <div className="flex flex-col gap-1.5">
        <Label htmlFor="voz-voice">{t('pages.configuracoes.vozVoiceId')}</Label>
        <Input
          id="voz-voice"
          value={voiceId}
          onChange={(e) => setVoiceId(e.target.value)}
          placeholder={t('pages.configuracoes.vozVoiceIdPadrao')}
          autoComplete="off"
        />
        <p className="text-caption text-muted-foreground">
          {t('pages.configuracoes.vozVoiceIdHint')}
        </p>
      </div>

      <div className="flex items-start justify-between gap-3 rounded-md border p-3">
        <div className="flex flex-col gap-0.5">
          <Label htmlFor="voz-espelho">
            {t('pages.configuracoes.vozEspelho')}
          </Label>
          <p className="text-caption text-muted-foreground">
            {t('pages.configuracoes.vozEspelhoHint')}
          </p>
        </div>
        <Switch
          id="voz-espelho"
          checked={settings?.responder_com_audio ?? false}
          disabled={!configurada || alternarEspelho.isPending}
          onCheckedChange={(v) => alternarEspelho.mutate(v)}
        />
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
          disabled={salvar.isPending || (!key.trim() && !voiceId.trim())}
          onClick={() => salvar.mutate()}
        >
          {salvar.isPending ? t('common.saving') : t('common.save')}
        </Button>
        <Button
          variant="outline"
          disabled={testar.isPending || (!key.trim() && !configurada)}
          onClick={() => testar.mutate()}
        >
          {testar.isPending
            ? t('pages.configuracoes.testing')
            : t('pages.configuracoes.test')}
        </Button>
        {daConta ? (
          <Button
            variant="ghost"
            disabled={removerChave.isPending}
            onClick={() => setConfirmandoRemocao(true)}
          >
            {t('pages.configuracoes.vozRemoverChave')}
          </Button>
        ) : null}
      </div>

      <ConfirmDialog
        open={confirmandoRemocao}
        onOpenChange={setConfirmandoRemocao}
        title={t('pages.configuracoes.vozRemoverTitulo')}
        description={t('pages.configuracoes.vozRemoverCorpo')}
        confirmLabel={t('pages.configuracoes.vozRemoverConfirma')}
        pending={removerChave.isPending}
        onConfirm={() => removerChave.mutate()}
      />
    </Card>
  )
}
