import { useMutation, useQueryClient } from '@tanstack/react-query'
import { Mic, Square, Trash2 } from 'lucide-react'
import { useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'

import {
  getListConversationsQueryKey,
  getListMessagesQueryKey,
  sendVoiceMessage,
} from '@/api/gen/endpoints/conversations/conversations'
import { Button } from '@/components/ui/button'
import { useToast } from '@/components/ui/toast'
import { formatarDuracao } from '@/lib/date'

/**
 * Formatos que o MediaRecorder aceita, do melhor para o pior.
 *
 * ogg/opus primeiro porque é o que o WhatsApp usa em nota de voz — quando o
 * navegador sabe gravar nele, o arquivo chega ao lead sem ninguém converter
 * nada no caminho. O Chrome só sabe webm/opus e o Safari só mp4; os dois
 * funcionam, com uma conversão a mais do lado do provedor.
 */
const FORMATOS = ['audio/ogg;codecs=opus', 'audio/webm;codecs=opus', 'audio/webm', 'audio/mp4']

function melhorFormato(): string | undefined {
  if (typeof MediaRecorder === 'undefined') return undefined
  return FORMATOS.find((f) => MediaRecorder.isTypeSupported(f))
}

export interface GravadorVozProps {
  accountId: string
  conversaId: string
  desabilitado?: boolean
}

/**
 * O microfone do painel: grava e manda como NOTA DE VOZ.
 *
 * A duração vai medida daqui, do relógio da gravação. O servidor até sabe ler a
 * duração de um Ogg, mas o navegador acabou de cronometrar — e é isso que
 * impede a tela de voltar a exibir um número inventado (lacuna 9).
 *
 * O fluxo tem duas saídas de propósito: parar ENVIA, o lixo DESCARTA. Gravação
 * de voz não tem rascunho — ou vai, ou não existiu —, e quem falou errado
 * precisa de um jeito óbvio de jogar fora antes que saia.
 */
export function GravadorVoz({ accountId, conversaId, desabilitado }: GravadorVozProps) {
  const { t } = useTranslation()
  const { toast } = useToast()
  const queryClient = useQueryClient()

  const [gravando, setGravando] = useState(false)
  const [segundos, setSegundos] = useState(0)
  const gravador = useRef<MediaRecorder | null>(null)
  const pedacos = useRef<Blob[]>([])
  const descartar = useRef(false)
  // O onstop do MediaRecorder fecha sobre o valor que `segundos` tinha quando o
  // gravador foi criado — sempre 0. O ref carrega o valor de agora.
  const segundosAgora = useRef(0)

  const enviar = useMutation({
    mutationFn: (v: { arquivo: Blob; segundos: number }) =>
      sendVoiceMessage(accountId, conversaId, {
        file: v.arquivo,
        duration_seconds: v.segundos,
        idempotency_key: crypto.randomUUID().slice(0, 32),
      }),
    onSuccess: () => {
      void queryClient.invalidateQueries({
        queryKey: getListMessagesQueryKey(accountId, conversaId),
      })
      void queryClient.invalidateQueries({ queryKey: getListConversationsQueryKey(accountId) })
    },
    onError: () => toast({ title: t('pages.conversas.audioSendError'), tone: 'destructive' }),
  })

  // O cronômetro da gravação. Só existe enquanto grava.
  useEffect(() => {
    if (!gravando) return
    const id = window.setInterval(() => setSegundos((s) => s + 1), 1000)
    return () => window.clearInterval(id)
  }, [gravando])

  useEffect(() => {
    segundosAgora.current = segundos
  }, [segundos])

  // Sair da conversa com o microfone ligado deixaria a luz acesa na barra do
  // navegador e a gravação rodando sem tela.
  useEffect(
    () => () => {
      gravador.current?.stream.getTracks().forEach((faixa) => faixa.stop())
    },
    [],
  )

  const comecar = async () => {
    const formato = melhorFormato()
    if (!navigator.mediaDevices?.getUserMedia || !formato) {
      toast({ title: t('pages.conversas.audioNoSupport'), tone: 'destructive' })
      return
    }
    let entrada: MediaStream
    try {
      entrada = await navigator.mediaDevices.getUserMedia({ audio: true })
    } catch {
      // Recusa de permissão é o caso comum, e não é erro de sistema: explicar o
      // que fazer vale mais do que repetir a mensagem do navegador.
      toast({ title: t('pages.conversas.audioNoPermission'), tone: 'destructive' })
      return
    }

    const rec = new MediaRecorder(entrada, { mimeType: formato })
    pedacos.current = []
    descartar.current = false
    rec.ondataavailable = (e) => {
      if (e.data.size > 0) pedacos.current.push(e.data)
    }
    rec.onstop = () => {
      entrada.getTracks().forEach((faixa) => faixa.stop())
      const duracao = segundosAgora.current
      const arquivo = new Blob(pedacos.current, { type: formato })
      pedacos.current = []
      if (descartar.current || arquivo.size === 0) return
      enviar.mutate({ arquivo, segundos: duracao })
    }
    rec.start()
    gravador.current = rec
    setSegundos(0)
    setGravando(true)
  }

  const parar = (jogarFora: boolean) => {
    descartar.current = jogarFora
    gravador.current?.stop()
    gravador.current = null
    setGravando(false)
  }

  if (gravando) {
    return (
      <div className="flex items-center gap-1.5">
        <span
          aria-live="polite"
          className="flex items-center gap-1.5 rounded-md bg-destructive/10 px-2 py-1 text-caption font-medium text-destructive tabular-nums"
        >
          <span aria-hidden className="h-2 w-2 animate-pulse rounded-full bg-destructive" />
          {formatarDuracao(segundos) ?? '0:00'}
        </span>
        <Button
          size="icon"
          variant="ghost"
          onClick={() => parar(true)}
          aria-label={t('pages.conversas.audioDiscard')}
        >
          <Trash2 aria-hidden />
        </Button>
        <Button size="icon" onClick={() => parar(false)} aria-label={t('pages.conversas.audioSend')}>
          <Square aria-hidden />
        </Button>
      </div>
    )
  }

  return (
    <Button
      size="icon"
      variant="outline"
      disabled={desabilitado || enviar.isPending}
      onClick={() => void comecar()}
      aria-label={t('pages.conversas.audioRecord')}
    >
      <Mic aria-hidden />
    </Button>
  )
}
