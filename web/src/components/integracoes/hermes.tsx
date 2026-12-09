import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { useMutation, useQueryClient } from '@tanstack/react-query'

import {
  getGetHermesSettingsQueryKey,
  getListIntegrationsQueryKey,
  regenerateHermesKey,
  setHermesKey,
  testHermes,
  useGetHermesSettings,
} from '@/api/gen/endpoints/integrations/integrations'
import type { HermesTestResult } from '@/api/gen/model'
import { mensagemDoErro } from '@/api/erros'
import { dados } from '@/api/unwrap'
import type { PropsDoDetalhe } from '@/components/integracoes/registro'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { useToast } from '@/components/ui/toast'
import { usePodeAjustarEnvios } from '@/lib/permissoes'

/**
 * O Hermes: os modelos de IA da própria ZielHub, no servidor dela. Ligado na
 * página de integrações, os modelos aparecem no seletor do Agente IA — é lá
 * que a conta decide usá-los no atendimento. Aqui ficam a chave (a da conta,
 * opcional, para o gasto dela ser medido à parte) e o teste que diz se o
 * modelo chama ferramentas, sem as quais o agente não move card nem busca
 * produto.
 */
export function SecaoHermes({ accountId }: PropsDoDetalhe) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const { toast } = useToast()
  const podeEditar = usePodeAjustarEnvios()
  const estado = dados(useGetHermesSettings(accountId).data)
  const [chave, setChave] = useState('')
  const [resultado, setResultado] = useState<HermesTestResult | undefined>()

  const recarregar = () => {
    void queryClient.invalidateQueries({ queryKey: getGetHermesSettingsQueryKey(accountId) })
    void queryClient.invalidateQueries({ queryKey: getListIntegrationsQueryKey(accountId) })
  }
  const aoFalhar = (e: unknown) => toast({ title: mensagemDoErro(e) ?? t('pages.hermes.erro'), tone: 'destructive' })

  const gravar = useMutation({
    mutationFn: (valor: string) => setHermesKey(accountId, { key: valor }),
    onSuccess: (_r, valor) => {
      setChave('')
      setResultado(undefined)
      recarregar()
      toast({ title: valor ? t('pages.hermes.chaveSalva') : t('pages.hermes.chaveRemovida'), tone: 'success' })
    },
    onError: aoFalhar,
  })
  // Com a geração automática, a chave da conta nasce ao ligar o Hermes; aqui
  // só se troca (a anterior para de valer na hora).
  const gerarOutra = useMutation({
    mutationFn: () => regenerateHermesKey(accountId),
    onSuccess: () => {
      setResultado(undefined)
      recarregar()
      toast({ title: t('pages.hermes.chaveGerada'), tone: 'success' })
    },
    onError: aoFalhar,
  })
  const testar = useMutation({
    mutationFn: async () => dados(await testHermes(accountId, {})),
    onSuccess: (r) => setResultado(r),
    onError: aoFalhar,
  })

  if (estado && !estado.available) {
    return <p className="text-callout text-muted-foreground">{t('pages.hermes.indisponivel')}</p>
  }

  const origem = estado?.key_source ?? 'none'
  const automatica = estado?.automatic ?? false
  return (
    <div className="flex flex-col gap-4">
      <p className="text-callout text-muted-foreground">{t('pages.hermes.descricao')}</p>
      <p className="text-callout">{t('pages.hermes.comoUsar')}</p>

      <section className="flex flex-col gap-2 rounded-md border p-3" aria-label={t('pages.hermes.chaveTitulo')}>
        <div className="flex flex-wrap items-center justify-between gap-2">
          <span className="text-body font-medium">{t('pages.hermes.chaveTitulo')}</span>
          <Badge tone={origem === 'none' ? 'warning' : 'success'}>
            {automatica && origem === 'account' ? t('pages.hermes.origemGerada') : t(`pages.hermes.origem.${origem}`)}
          </Badge>
        </div>
        {origem === 'account' && estado?.key_hint ? (
          <span className="text-caption text-muted-foreground">{t('pages.hermes.dica', { dica: estado.key_hint })}</span>
        ) : null}
        <p className="text-caption text-muted-foreground">
          {automatica ? t('pages.hermes.chaveAjudaAutomatica') : t('pages.hermes.chaveAjuda')}
        </p>
        {automatica && podeEditar && estado?.enabled ? (
          <div>
            <Button variant="outline" onClick={() => gerarOutra.mutate()} disabled={gerarOutra.isPending}>
              {gerarOutra.isPending
                ? t('pages.hermes.gerando')
                : origem === 'account'
                  ? t('pages.hermes.gerarOutra')
                  : t('pages.hermes.gerar')}
            </Button>
          </div>
        ) : null}
        {!automatica && podeEditar ? (
          <form
            className="flex max-w-lg flex-col gap-2"
            onSubmit={(e) => {
              e.preventDefault()
              if (chave.trim()) gravar.mutate(chave.trim())
            }}
          >
            <Label htmlFor="hermes-chave">{t('pages.hermes.campoChave')}</Label>
            <Input
              id="hermes-chave"
              type="password"
              autoComplete="off"
              value={chave}
              onChange={(e) => setChave(e.target.value)}
            />
            <div className="flex flex-wrap gap-2">
              <Button type="submit" variant="outline" disabled={!chave.trim() || gravar.isPending}>
                {gravar.isPending ? t('common.saving') : t('pages.hermes.salvarChave')}
              </Button>
              {origem === 'account' ? (
                <Button type="button" variant="ghost" onClick={() => gravar.mutate('')} disabled={gravar.isPending}>
                  {t('pages.hermes.removerChave')}
                </Button>
              ) : null}
            </div>
          </form>
        ) : null}
      </section>

      <section className="flex flex-col gap-2" aria-label={t('pages.hermes.testeTitulo')}>
        <div>
          <Button variant="outline" onClick={() => testar.mutate()} disabled={testar.isPending || origem === 'none'}>
            {testar.isPending ? t('pages.hermes.testando') : t('pages.hermes.testar')}
          </Button>
        </div>
        {resultado ? <ResultadoDoTeste resultado={resultado} /> : null}
      </section>
    </div>
  )
}

function ResultadoDoTeste({ resultado }: { resultado: HermesTestResult }) {
  const { t } = useTranslation()
  const ferramentasOk = resultado.ok && resultado.tool_calling === true
  return (
    <div
      role="status"
      className={`flex flex-col gap-1 rounded-md border px-3 py-2 text-callout ${ferramentasOk ? 'border-border' : 'border-warning/40 text-warning'}`}
    >
      {resultado.detail ? <p>{resultado.detail}</p> : null}
      {resultado.models.length > 0 ? (
        <p className="text-caption text-muted-foreground">
          {t('pages.hermes.modelos', { modelos: resultado.models.map((m) => m.replace(/^hermes\//, '')).join(', ') })}
        </p>
      ) : null}
    </div>
  )
}
