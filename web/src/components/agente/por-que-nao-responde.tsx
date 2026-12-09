import { Link } from '@tanstack/react-router'
import { AlertTriangle, Clock } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { useGetSettings } from '@/api/gen/endpoints/settings/settings'
import type { Agent } from '@/api/gen/model'
import { tentarSalvoNaoImplementado } from '@/api/erros'
import { dados } from '@/api/unwrap'
import { foraDoHorario } from '@/lib/date'

/**
 * Por que o agente não vai responder agora.
 *
 * Existe porque cada um destes motivos é, no servidor, um `return` silencioso —
 * e o cliente só descobria pela ausência de resposta, sem nada na tela que
 * explicasse. Um cliente passou dias mudo por falta de chave da OpenAI e o
 * diagnóstico exigiu consulta ao banco de produção.
 *
 * A ordem é a do caminho que a mensagem percorre: o que barra primeiro aparece
 * primeiro, para quem lê consertar na mesma ordem em que o servidor decide.
 */
export function PorQueNaoResponde({
  accountId,
  agent,
}: {
  accountId: string | null
  agent: Agent
}) {
  const { t } = useTranslation()

  const settings = dados(
    useGetSettings(accountId ?? '', {
      query: { enabled: accountId !== null, retry: tentarSalvoNaoImplementado },
    }).data,
  )

  const avisos: { chave: string; texto: string; acao?: React.ReactNode }[] = []

  if (!agent.active) {
    avisos.push({ chave: 'desligado', texto: t('pages.agente.diagOff') })
  }
  // A chave que importa é a do provedor do modelo do agente: uma conta na
  // DeepSeek sem chave da OpenAI responde normalmente, e uma conta na OpenAI
  // com chave da DeepSeek não.
  const naDeepseek = agent.model_provider === 'deepseek'
  // No Hermes, a chave é conferida ao escolher o modelo (o servidor recusa
  // sem ela); a da OpenAI não é dele.
  const naOpenAI = (agent.model_provider ?? 'openai') === 'openai'
  // undefined = a resposta ainda não chegou; só afirmamos a falta quando ela veio.
  if (settings && naDeepseek && !settings.deepseek_configured) {
    avisos.push({
      chave: 'chave',
      texto: t('pages.agente.diagNoKeyDeepseek'),
      acao: (
        <Link
          to="/configuracoes"
          search={{ secao: 'ia' }}
          className="font-medium underline underline-offset-2"
        >
          {t('pages.agente.diagNoKeyAction')}
        </Link>
      ),
    })
  }
  if (settings && naOpenAI && !settings.openai_configured) {
    avisos.push({
      chave: 'chave',
      texto: t('pages.agente.diagNoKey'),
      acao: (
        <Link
          to="/configuracoes"
          search={{ secao: 'ia' }}
          className="font-medium underline underline-offset-2"
        >
          {t('pages.agente.diagNoKeyAction')}
        </Link>
      ),
    })
  }
  if (!agent.system_prompt.trim()) {
    avisos.push({ chave: 'prompt', texto: t('pages.agente.diagNoPrompt') })
  }

  const fora = foraDoHorario(agent.business_start, agent.business_end)
  if (fora) {
    avisos.push({
      chave: 'horario',
      texto: t('pages.agente.diagOutsideHours', {
        inicio: agent.business_start ?? '',
        fim: agent.business_end ?? '',
      }),
    })
  }

  // Não barra a resposta — só o áudio fica sem texto —, então não entra na
  // lista de "não vai responder": aparece à parte, sem alarmar. Só a DeepSeek
  // depende da OpenAI para o áudio: no Hermes, quem transcreve é o Whisper da
  // ZielHub.
  const audioSemTexto = settings && naDeepseek && !settings.openai_configured

  if (avisos.length === 0) {
    return audioSemTexto ? (
      <p className="rounded-md border border-border bg-muted/40 p-3 text-callout text-muted-foreground">
        {t('pages.agente.diagAudioSemTranscricao')}
      </p>
    ) : null
  }

  return (
    <div className="flex flex-col gap-2 rounded-md border border-warning/40 bg-warning-subtle p-3 text-callout text-warning">
      <span className="flex items-center gap-2 font-semibold">
        {fora && avisos.length === 1 ? (
          <Clock aria-hidden className="h-4 w-4 shrink-0" />
        ) : (
          <AlertTriangle aria-hidden className="h-4 w-4 shrink-0" />
        )}
        {t('pages.agente.diagTitle')}
      </span>
      <ul className="flex list-disc flex-col gap-1 pl-5">
        {avisos.map((a) => (
          <li key={a.chave}>
            {a.texto} {a.acao}
          </li>
        ))}
      </ul>
    </div>
  )
}
