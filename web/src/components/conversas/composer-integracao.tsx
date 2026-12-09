import { useMutation, useQueryClient } from '@tanstack/react-query'
import { Send } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import {
  getListConversationsQueryKey,
  getListConversationThreadsQueryKey,
  getListMessagesQueryKey,
  sendMessage,
} from '@/api/gen/endpoints/conversations/conversations'
import type { Conversation, ConversationThread, ConversationThreadList, MessageThread } from '@/api/gen/model'
import { mensagemDoErro } from '@/api/erros'
import { Button } from '@/components/ui/button'
import { Textarea } from '@/components/ui/textarea'
import { useToast } from '@/components/ui/toast'
import { novaChaveDeEnvio } from '@/lib/anexos'
import { chaveDoFio } from '@/lib/canal'
import { formatarHora } from '@/lib/date'

/**
 * A caixa de resposta de uma conversa de integração (Mercado Livre).
 *
 * Não é a do WhatsApp com menos botões: aqui a resposta vai para UM fio — a
 * pergunta de um anúncio —, e o fio tem regras. A pergunta é pública e aceita
 * uma resposta só, que não se edita: a tela diz isso antes do envio, conta os
 * caracteres contra o limite da plataforma e não oferece anexo nem áudio.
 *
 * O fio é o escolhido na thread ("Responder" numa pergunta) ou, sem escolha, o
 * que espera há mais tempo — o mesmo que o servidor responderia (`next`).
 */
function recortar(texto: string, max: number): string {
  const t = texto.trim()
  return t.length > max ? `${t.slice(0, max - 1).trimEnd()}…` : t
}

export function ComposerDeIntegracao({
  accountId,
  conversaId,
  conversa,
  fios,
  escolhido,
  onEscolher,
  perguntas,
}: {
  accountId: string
  conversaId: string
  conversa: Conversation | undefined
  fios: ConversationThreadList | undefined
  escolhido: MessageThread | undefined
  onEscolher: (fio: MessageThread | undefined) => void
  /** A última fala do cliente em cada fio já carregado na thread, pela chave do fio. */
  perguntas?: ReadonlyMap<string, string>
}) {
  const { t } = useTranslation()
  const { toast } = useToast()
  const queryClient = useQueryClient()
  const [texto, setTexto] = useState('')
  // Uma chave por rascunho: a resposta pública é definitiva, e o clique
  // repetido depois de uma resposta perdida não pode publicar duas vezes.
  const [chave, setChave] = useState(novaChaveDeEnvio)

  const abertos = (fios?.items ?? []).filter((f) => f.status === 'open')
  const alvo: ConversationThread | undefined =
    abertos.find((f) => escolhido && chaveDoFio(f) === chaveDoFio(escolhido)) ??
    abertos.find((f) => fios?.next && chaveDoFio(f) === chaveDoFio(fios.next))

  const atualizar = () => {
    void queryClient.invalidateQueries({ queryKey: getListMessagesQueryKey(accountId, conversaId) })
    void queryClient.invalidateQueries({ queryKey: getListConversationThreadsQueryKey(accountId, conversaId) })
    void queryClient.invalidateQueries({ queryKey: getListConversationsQueryKey(accountId) })
  }

  const enviar = useMutation({
    mutationFn: (fio: ConversationThread) =>
      sendMessage(accountId, conversaId, {
        body: texto.trim(),
        idempotency_key: chave,
        thread: { type: fio.type, id: fio.id },
        // Responder uma pergunta não é assumir o comprador: as próximas
        // perguntas seguem com quem estava (a IA, se ligada).
        ...(fio.public ? { takeover: false } : {}),
      }),
    onSuccess: (_, fio) => {
      setTexto('')
      setChave(novaChaveDeEnvio())
      onEscolher(undefined)
      atualizar()
      if (fio.public) toast({ title: t('pages.conversas.integracao.respondida'), tone: 'success' })
    },
    onError: (e) => {
      // Pergunta que deixou de esperar (respondida pelo site, apagada): a
      // lista dos fios se atualiza e a mensagem do servidor diz o que houve.
      atualizar()
      toast({ title: mensagemDoErro(e) ?? t('pages.conversas.sendError'), tone: 'destructive' })
    },
  })

  const limite = alvo?.max_chars ?? 0
  const tamanho = [...texto.trim()].length
  const passou = limite > 0 && tamanho > limite
  const pronto = alvo !== undefined && tamanho > 0 && !passou && !enviar.isPending && conversa !== undefined
  const submeter = () => {
    if (pronto && alvo) enviar.mutate(alvo)
  }

  if (fios && !alvo) {
    return (
      <footer className="border-t border-border p-3">
        <p className="text-callout text-muted-foreground">{t('pages.conversas.integracao.nadaAResponder')}</p>
      </footer>
    )
  }

  const anuncio = alvo?.context?.title
  const venda = alvo?.context?.order_id
  // Duas perguntas do mesmo anúncio (ou duas vendas do mesmo produto) só se
  // distinguem pelo que o comprador disse: é o rótulo, quando a thread já o
  // carregou.
  const rotulo = (f: ConversationThread) => {
    const texto = perguntas?.get(chaveDoFio(f))
    return texto ? `“${recortar(texto, 70)}”` : (f.context?.title ?? f.id)
  }
  return (
    <footer className="flex flex-col gap-2 border-t border-border p-3">
      {abertos.length > 1 ? (
        <label className="flex flex-col gap-1 text-caption text-muted-foreground">
          {t('pages.conversas.integracao.escolher')}
          <select
            className="h-8 rounded-md border border-input bg-background px-2 text-callout text-foreground"
            value={alvo ? chaveDoFio(alvo) : ''}
            onChange={(e) => {
              const fio = abertos.find((f) => chaveDoFio(f) === e.target.value)
              onEscolher(fio ? { type: fio.type, id: fio.id } : undefined)
            }}
          >
            {abertos.map((f) => (
              <option key={chaveDoFio(f)} value={chaveDoFio(f)}>
                {t('pages.conversas.integracao.opcao', {
                  anuncio: rotulo(f),
                  quando: formatarHora(f.last_inbound_at ?? f.created_at) ?? '',
                })}
              </option>
            ))}
          </select>
        </label>
      ) : (
        <p className="text-caption font-medium">
          {venda
            ? t('pages.conversas.integracao.respondendoVenda', { venda, produto: anuncio ?? '' })
            : anuncio
              ? t('pages.conversas.integracao.respondendo', { anuncio })
              : t('pages.conversas.integracao.respondendoSemAnuncio')}
        </p>
      )}
      {alvo?.public ? (
        <p role="note" className="rounded-md border border-warning/40 px-2 py-1 text-caption text-warning">
          {t('pages.conversas.integracao.publica')} {t('pages.conversas.integracao.semContato')}
        </p>
      ) : null}
      {alvo?.latin1_only ? (
        <p className="text-caption text-muted-foreground">{t('pages.conversas.integracao.latin1')}</p>
      ) : null}
      <div className="flex items-end gap-2">
        <Textarea
          rows={3}
          value={texto}
          onChange={(e) => {
            setTexto(e.target.value)
            setChave(novaChaveDeEnvio())
          }}
          onKeyDown={(e) => {
            if (e.key === 'Enter' && !e.shiftKey) {
              e.preventDefault()
              submeter()
            }
          }}
          placeholder={t('pages.conversas.integracao.placeholder')}
          aria-label={t('pages.conversas.integracao.placeholder')}
          disabled={!alvo || enviar.isPending}
          className="max-h-48 min-h-0 flex-1 resize-none"
        />
        <Button size="icon" disabled={!pronto} onClick={submeter} aria-label={t('pages.conversas.send')}>
          <Send aria-hidden />
        </Button>
      </div>
      {limite > 0 ? (
        <p className={passou ? 'text-caption text-destructive' : 'text-caption text-muted-foreground'}>
          {t('pages.conversas.integracao.contador', { n: tamanho, max: limite })}
        </p>
      ) : null}
      {conversa?.status === 'ai' ? (
        <p className="text-caption text-muted-foreground">{t('pages.conversas.composerAiHint')}</p>
      ) : null}
    </footer>
  )
}
