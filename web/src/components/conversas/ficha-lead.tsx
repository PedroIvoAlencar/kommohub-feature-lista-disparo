import { useMutation, useQueryClient } from '@tanstack/react-query'
import { ExternalLink, ShieldOff, Sparkles, Trash2 } from 'lucide-react'
import { useState, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'

import {
  deleteConversationData,
  erasePersonalData,
  getListConversationsQueryKey,
} from '@/api/gen/endpoints/conversations/conversations'
import { generateSummary } from '@/api/gen/endpoints/summaries/summaries'
import type { AuditStatus, Conversation, Sentiment, Summary } from '@/api/gen/model'
import { dados } from '@/api/unwrap'
import { CaminhoNoFunil } from '@/components/conversas/caminho-no-funil'
import { RotuloDeConducao } from '@/components/conversas/conducao'
import { FichaCrm } from '@/components/conversas/ficha-crm'
import { SeletorResponsavel } from '@/components/conversas/seletor-responsavel'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { ConfirmDialog } from '@/components/ui/confirm-dialog'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { useToast } from '@/components/ui/toast'
import { ehInstagram, ehIntegracao, identificacaoDoLead } from '@/lib/canal'
import { formatarRelativo } from '@/lib/date'
import { cn } from '@/lib/utils'

export interface FichaLeadProps {
  accountId?: string | null
  conversa: Conversation | undefined
  /** Chamado após apagar a conversa — o dono da tela fecha a seleção. */
  onApagada?: () => void
  className?: string
}

/**
 * Coluna da direita: quem é o lead e onde ele está no funil.
 *
 * Lacuna 10: na v1 esta ficha só tinha conteúdo no modo demo — em produção
 * vinha vazia. Aqui cada linha sai da conversa que o servidor devolveu, e o que
 * não existe fica de fora em vez de virar um rótulo com traço do lado.
 */
export function FichaLead({ accountId, conversa, onApagada, className }: FichaLeadProps) {
  const { t } = useTranslation()

  if (!conversa) return <aside className={className} />

  const inicio = formatarRelativo(conversa.created_at)

  return (
    <aside
      aria-label={t('pages.conversas.leadCard')}
      className={cn(
        'flex min-h-0 flex-col overflow-y-auto scrollbar-thin',
        className,
      )}
    >
      <div className="border-b border-border p-3">
        <h2 className="text-caption font-medium text-muted-foreground">
          {t('pages.conversas.leadCard')}
        </h2>
      </div>

      <dl className="flex flex-col gap-3 p-3 text-callout">
        <Campo rotulo={t('pages.conversas.leadName')}>
          <span className="font-semibold">{conversa.name}</span>
        </Campo>

        {ehInstagram(conversa) && conversa.instagram_username ? (
          <Campo rotulo={t('pages.conversas.leadInstagram')}>
            <a
              href={`https://instagram.com/${conversa.instagram_username}`}
              target="_blank"
              rel="noreferrer"
              className="text-primary underline underline-offset-2"
            >
              @{conversa.instagram_username}
            </a>
          </Campo>
        ) : null}

        {ehIntegracao(conversa) && conversa.integration_username && conversa.channel ? (
          <Campo rotulo={t('pages.conversas.leadApelido', { canal: t(`pages.conversas.canal.${conversa.channel}`) })}>
            <span>{conversa.integration_username}</span>
          </Campo>
        ) : null}

        {conversa.phone || (!ehInstagram(conversa) && !ehIntegracao(conversa)) ? (
          <Campo rotulo={t('pages.conversas.leadPhone')}>
            <a
              href={`tel:${conversa.phone}`}
              className="tabular-nums text-primary underline underline-offset-2"
            >
              {conversa.phone}
            </a>
          </Campo>
        ) : null}

        {conversa.ad ? (
          <Campo rotulo={t('pages.conversas.leadOrigemAnuncio')}>
            <span>{conversa.ad.title ?? conversa.ad.id}</span>
          </Campo>
        ) : null}

        <Campo rotulo={t('pages.conversas.leadStatus')}>
          <RotuloDeConducao
            status={conversa.status}
            nomeDoResponsavel={conversa.assignee_name}
            longo
          />
        </Campo>

        {accountId ? (
          <Campo rotulo={t('pages.conversas.leadAssignee')}>
            <SeletorResponsavel
              accountId={accountId}
              conversaId={conversa.id}
              assigneeUserId={conversa.assignee_user_id}
            />
          </Campo>
        ) : null}

        {conversa.pipeline_label ? (
          <Campo rotulo={t('pages.conversas.leadPipeline')}>
            {conversa.pipeline_label}
          </Campo>
        ) : null}

        {inicio ? (
          <Campo rotulo={t('pages.conversas.leadCreatedAt')}>{inicio}</Campo>
        ) : null}
      </dl>

      {conversa.kommo_url ? (
        <div className="p-3 pt-0">
          <Button asChild size="sm" variant="outline" className="w-full">
            <a href={conversa.kommo_url} target="_blank" rel="noreferrer">
              <ExternalLink aria-hidden />
              {t('pages.conversas.openInKommo')}
            </a>
          </Button>
        </div>
      ) : null}

      {accountId ? (
        <FichaCrm accountId={accountId} conversaId={conversa.id} stageLabel={conversa.stage_label} />
      ) : null}

      {accountId ? <CaminhoNoFunil accountId={accountId} conversaId={conversa.id} /> : null}

      {accountId ? (
        <ResumoDaConversa accountId={accountId} conversaId={conversa.id} />
      ) : null}

      {accountId ? (
        <ZonaDeRisco accountId={accountId} conversa={conversa} onApagada={onApagada} />
      ) : null}
    </aside>
  )
}


/**
 * Resumo da conversa, gerado SOB DEMANDA.
 *
 * Fica aqui, ao lado da thread, porque é onde a pergunta nasce: quem está lendo
 * a conversa é quem quer saber a intenção, as objeções e se o atendimento seguiu
 * as diretrizes. Nada é gerado sozinho — resumir toda conversa gastava IA em
 * gente que ninguém ia ler.
 */
function ResumoDaConversa({ accountId, conversaId }: { accountId: string; conversaId: string }) {
  const { t } = useTranslation()
  const { toast } = useToast()
  const [resumo, setResumo] = useState<Summary | null>(null)

  const gerar = useMutation({
    mutationFn: () => generateSummary(accountId, conversaId),
    onSuccess: (resp) => {
      const r = dados(resp)
      if (r) setResumo(r)
    },
    onError: () => toast({ title: t('pages.conversas.resumo.erro'), tone: 'destructive' }),
  })

  return (
    <div className="flex flex-col gap-2 border-t border-border p-3">
      <div className="flex items-center justify-between gap-2">
        <h3 className="text-caption font-medium text-muted-foreground">
          {t('pages.conversas.resumo.titulo')}
        </h3>
        <Button
          size="sm"
          variant="outline"
          disabled={gerar.isPending}
          onClick={() => gerar.mutate()}
        >
          <Sparkles aria-hidden />
          {gerar.isPending
            ? t('pages.conversas.resumo.gerando')
            : resumo
              ? t('pages.conversas.resumo.regerar')
              : t('pages.conversas.resumo.gerar')}
        </Button>
      </div>

      {resumo ? (
        <div className="flex flex-col gap-2 text-callout">
          <div className="flex flex-wrap gap-1.5">
            <Badge tone={TOM_SENTIMENTO_FICHA[resumo.sentiment]}>
              {t(`pages.resumos.sentiment.${resumo.sentiment}`)}
            </Badge>
            <Badge tone={TOM_AUDITORIA_FICHA[resumo.audit_status]}>
              {t(
                `pages.resumos.audit.${resumo.audit_status === 'ok' ? 'conforme' : resumo.audit_status}`,
              )}
            </Badge>
          </div>

          {resumo.intent ? <p className="text-muted-foreground">{resumo.intent}</p> : null}

          <ListaDoResumo titulo={t('pages.resumos.objections')} itens={resumo.objections} />
          <ListaDoResumo titulo={t('pages.resumos.nextSteps')} itens={resumo.next_steps} />
          <ListaDoResumo titulo={t('pages.resumos.auditNotes')} itens={resumo.audit_notes} />
        </div>
      ) : (
        <p className="text-caption text-muted-foreground">{t('pages.conversas.resumo.vazio')}</p>
      )}
    </div>
  )
}

const TOM_SENTIMENTO_FICHA: Record<Sentiment, 'success' | 'neutral' | 'destructive'> = {
  pos: 'success',
  neu: 'neutral',
  neg: 'destructive',
}

const TOM_AUDITORIA_FICHA: Record<AuditStatus, 'success' | 'warning' | 'destructive'> = {
  ok: 'success',
  alerta: 'warning',
  violacao: 'destructive',
}

function ListaDoResumo({ titulo, itens }: { titulo: string; itens?: string[] }) {
  if (!itens || itens.length === 0) return null
  return (
    <div>
      <div className="text-caption font-medium text-muted-foreground">{titulo}</div>
      <ul className="list-inside list-disc">
        {itens.map((i, idx) => (
          <li key={idx}>{i}</li>
        ))}
      </ul>
    </div>
  )
}

/**
 * As duas ações irreversíveis da conversa, com a dupla confirmação da lacuna
 * 15: apagar tudo (thread some) e anonimizar (LGPD — o histórico fica, o
 * titular some). Banco de produção sem backup: o diálogo diz exatamente isso.
 */
function ZonaDeRisco({
  accountId,
  conversa,
  onApagada,
}: {
  accountId: string
  conversa: Conversation
  onApagada?: () => void
}) {
  const { t } = useTranslation()
  const { toast } = useToast()
  const queryClient = useQueryClient()
  const [confirmando, setConfirmando] = useState<'apagar' | 'anonimizar' | null>(null)
  const [telDigitado, setTelDigitado] = useState('')
  const [motivo, setMotivo] = useState('')

  const invalidar = () =>
    void queryClient.invalidateQueries({ queryKey: getListConversationsQueryKey(accountId) })

  const fechar = () => {
    setConfirmando(null)
    setTelDigitado('')
    setMotivo('')
  }

  const executar = useMutation({
    mutationFn: async (acao: 'apagar' | 'anonimizar') => {
      if (acao === 'apagar') {
        await deleteConversationData(accountId, conversa.id)
        return null
      }
      await erasePersonalData(accountId, conversa.id, {
        confirm: telDigitado.trim(),
        reason: motivo.trim(),
      })
      return null
    },
    onSuccess: (_r, acao) => {
      fechar()
      invalidar()
      toast({
        title:
          acao === 'apagar'
            ? t('pages.conversas.risco.apagada')
            : t('pages.conversas.risco.anonimizada'),
        tone: 'success',
      })
      if (acao === 'apagar') onApagada?.()
    },
    onError: () => {
      fechar()
      toast({ title: t('pages.conversas.risco.erro'), tone: 'destructive' })
    },
  })

  return (
    <div className="mt-auto border-t border-border p-3">
      <h3 className="mb-2 text-caption font-medium text-destructive">
        {t('pages.conversas.risco.titulo')}
      </h3>
      <div className="flex flex-col gap-1.5">
        <Button
          size="sm"
          variant="outline"
          className="justify-start"
          onClick={() => setConfirmando('anonimizar')}
        >
          <ShieldOff aria-hidden />
          {t('pages.conversas.risco.anonimizar')}
        </Button>
        <Button
          size="sm"
          variant="outline"
          className="justify-start text-destructive"
          onClick={() => setConfirmando('apagar')}
        >
          <Trash2 aria-hidden />
          {t('pages.conversas.risco.apagar')}
        </Button>
      </div>

      <ConfirmDialog
        open={confirmando === 'apagar'}
        onOpenChange={(aberto) => {
          if (!aberto) fechar()
        }}
        title={t('pages.conversas.risco.apagarTitulo', { nome: conversa.name })}
        description={t('pages.conversas.risco.apagarCorpo')}
        confirmLabel={t('pages.conversas.risco.apagarConfirma')}
        pending={executar.isPending}
        onConfirm={() => executar.mutate('apagar')}
      />

      {/* A anonimização exige a dupla confirmação DO CONTRATO: digitar o
          telefone exato e registrar o motivo (vai para o audit log). */}
      <Dialog
        open={confirmando === 'anonimizar'}
        onOpenChange={(aberto) => {
          if (!aberto) fechar()
        }}
      >
        <DialogContent>
          <DialogHeader>
            <DialogTitle>
              {t('pages.conversas.risco.anonimizarTitulo', { nome: conversa.name })}
            </DialogTitle>
            <DialogDescription>{t('pages.conversas.risco.anonimizarCorpo')}</DialogDescription>
          </DialogHeader>
          <div className="flex flex-col gap-3">
            <div className="flex flex-col gap-1.5">
              <Label htmlFor="risco-tel">
                {ehInstagram(conversa) || ehIntegracao(conversa)
                  ? t('pages.conversas.risco.digiteUsuario', { usuario: identificacaoDoLead(conversa) })
                  : t('pages.conversas.risco.digiteTelefone', { tel: conversa.phone ?? '' })}
              </Label>
              <Input
                id="risco-tel"
                value={telDigitado}
                onChange={(e) => setTelDigitado(e.target.value)}
                placeholder={identificacaoDoLead(conversa)}
              />
            </div>
            <div className="flex flex-col gap-1.5">
              <Label htmlFor="risco-motivo">{t('pages.conversas.risco.motivo')}</Label>
              <Input
                id="risco-motivo"
                value={motivo}
                onChange={(e) => setMotivo(e.target.value)}
                placeholder={t('pages.conversas.risco.motivoPlaceholder')}
              />
            </div>
          </div>
          <DialogFooter>
            <Button variant="ghost" onClick={fechar}>
              {t('common.cancel')}
            </Button>
            <Button
              variant="destructive"
              disabled={
                executar.isPending ||
                motivo.trim() === '' ||
                telDigitado.trim() !== identificacaoDoLead(conversa)
              }
              onClick={() => executar.mutate('anonimizar')}
            >
              {t('pages.conversas.risco.anonimizarConfirma')}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </div>
  )
}

function Campo({ rotulo, children }: { rotulo: string; children: ReactNode }) {
  return (
    <div className="flex flex-col gap-1">
      <dt className="text-caption font-medium text-muted-foreground">
        {rotulo}
      </dt>
      <dd className="min-w-0 break-words">{children}</dd>
    </div>
  )
}
