import { useMutation, useQueryClient } from '@tanstack/react-query'
import { useMemo, useState, type FormEvent } from 'react'
import { useTranslation } from 'react-i18next'

import {
  createContact,
  getGetContactQueryKey,
  getListContactsQueryKey,
  updateContact,
  useGetContact,
} from '@/api/gen/endpoints/contacts/contacts'
import { getListConversationsQueryKey, useListAssignees } from '@/api/gen/endpoints/conversations/conversations'
import { useListFields } from '@/api/gen/endpoints/fields/fields'
import {
  createLead,
  getGetLeadQueryKey,
  getListLeadsQueryKey,
  updateLead,
  useGetLead,
} from '@/api/gen/endpoints/leads/leads'
import { useListAllStages, useListPipelines } from '@/api/gen/endpoints/pipelines/pipelines'
import type { ConsentSource, ContactConsent, ContactDetail, FieldValueInput, LeadDetail } from '@/api/gen/model'
import { tentarSalvoNaoImplementado } from '@/api/erros'
import { ApiError } from '@/api/http'
import { dados } from '@/api/unwrap'
import { CampoPorTipo } from '@/components/cadastro/campo-por-tipo'
import { Button } from '@/components/ui/button'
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
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Skeleton } from '@/components/ui/skeleton'
import { Switch } from '@/components/ui/switch'
import { useToast } from '@/components/ui/toast'

export type TipoDeCadastro = 'lead' | 'contato'

/** Sentinelas do Select — o Radix não aceita valor vazio. */
const ETAPA_DE_ENTRADA = '__entrada__'
const NA_FILA = '__fila__'

interface Valores {
  nome: string
  telefone: string
  email: string
  etapa: string
  responsavel: string
  /** Autorização dada fora da conversa (planilha, cadastro). */
  autorizou: boolean
  campos: Record<string, string>
}

/**
 * Cadastrar ou editar uma pessoa. Lead e contato são o mesmo registro; muda o
 * que o formulário mostra: o lead tem etapa, responsável e campos de lead; o
 * contato tem os campos de contato. `id` ausente é cadastro novo.
 */
export function FormularioDoCadastro({
  tipo,
  accountId,
  id,
  aberto,
  somenteLeitura = false,
  onFechar,
  onAbrirExistente,
}: {
  tipo: TipoDeCadastro
  accountId: string
  id?: string
  aberto: boolean
  /** Quem só lê a conta vê o cadastro, sem salvar. */
  somenteLeitura?: boolean
  onFechar: () => void
  onAbrirExistente: (id: string) => void
}) {
  const { t } = useTranslation()
  const editando = id !== undefined
  const leadQuery = useGetLead(accountId, id ?? '', {
    query: { enabled: aberto && editando && tipo === 'lead', retry: tentarSalvoNaoImplementado },
  })
  const contatoQuery = useGetContact(accountId, id ?? '', {
    query: { enabled: aberto && editando && tipo === 'contato', retry: tentarSalvoNaoImplementado },
  })
  const existente: LeadDetail | ContactDetail | undefined =
    tipo === 'lead' ? dados(leadQuery.data) : dados(contatoQuery.data)

  const titulo = editando
    ? t(tipo === 'lead' ? 'pages.cadastro.editarLead' : 'pages.cadastro.editarContato')
    : t(tipo === 'lead' ? 'pages.cadastro.novoLead' : 'pages.cadastro.novoContato')

  return (
    <Dialog open={aberto} onOpenChange={(v) => (v ? undefined : onFechar())}>
      <DialogContent className="max-w-xl">
        <DialogHeader>
          <DialogTitle>{titulo}</DialogTitle>
          <DialogDescription>
            {editando
              ? existente && 'waiting_first_contact' in existente && existente.waiting_first_contact
                ? t('pages.cadastro.aguardandoDica')
                : t('pages.cadastro.editarDica')
              : t('pages.cadastro.novoDica')}
          </DialogDescription>
        </DialogHeader>
        {editando && !existente ? (
          <div className="flex flex-col gap-3">
            <Skeleton className="h-9" />
            <Skeleton className="h-9" />
            <Skeleton className="h-9" />
          </div>
        ) : (
          <CorpoDoFormulario
            key={existente?.id ?? 'novo'}
            tipo={tipo}
            accountId={accountId}
            existente={existente}
            somenteLeitura={somenteLeitura}
            onFechar={onFechar}
            onAbrirExistente={onAbrirExistente}
          />
        )}
      </DialogContent>
    </Dialog>
  )
}

function valoresIniciais(existente: LeadDetail | ContactDetail | undefined): Valores {
  const campos: Record<string, string> = {}
  for (const f of existente?.fields ?? []) {
    campos[f.field_id] = f.value ?? ''
  }
  return {
    nome: existente?.name ?? '',
    telefone: existente?.phone ?? '',
    email: existente?.email ?? '',
    etapa: existente && 'stage_id' in existente ? (existente.stage_id ?? '') : '',
    responsavel: existente && 'assignee_user_id' in existente ? (existente.assignee_user_id ?? '') : '',
    autorizou:
      existente?.consent === 'authorized' &&
      (existente.consent_source === 'cadastro' || existente.consent_source === 'planilha'),
    campos,
  }
}

function CorpoDoFormulario({
  tipo,
  accountId,
  existente,
  somenteLeitura,
  onFechar,
  onAbrirExistente,
}: {
  tipo: TipoDeCadastro
  accountId: string
  existente: LeadDetail | ContactDetail | undefined
  somenteLeitura: boolean
  onFechar: () => void
  onAbrirExistente: (id: string) => void
}) {
  const { t } = useTranslation()
  const { toast } = useToast()
  const queryClient = useQueryClient()
  const inicial = useMemo(() => valoresIniciais(existente), [existente])
  const [v, setV] = useState<Valores>(inicial)
  const [erros, setErros] = useState<Record<string, string>>({})
  const [duplicado, setDuplicado] = useState<{ id: string; mensagem: string } | null>(null)

  const camposQuery = useListFields(accountId, { entity: tipo === 'lead' ? 'lead' : 'contact' }, { query: { enabled: true } })
  const campos = dados(camposQuery.data) ?? []
  const etapas = useOpcoesDeEtapa(accountId, tipo === 'lead')
  const membrosQuery = useListAssignees(accountId, { query: { enabled: tipo === 'lead' } })
  const membros = dados(membrosQuery.data)?.items ?? []
  const conversaAndando = existente?.has_messages ?? false

  const salvar = useMutation({
    mutationFn: async () => {
      if (!existente) {
        const fields: FieldValueInput[] = Object.entries(v.campos)
          .filter(([, valor]) => valor.trim() !== '')
          .map(([field_id, value]) => ({ field_id, value }))
        const base = {
          phone: v.telefone,
          ...(v.nome.trim() ? { name: v.nome } : {}),
          ...(v.email.trim() ? { email: v.email } : {}),
          ...(v.autorizou ? { contact_opt_in: true } : {}),
          ...(fields.length ? { fields } : {}),
        }
        return tipo === 'lead'
          ? createLead(accountId, {
              ...base,
              ...(v.etapa && v.etapa !== ETAPA_DE_ENTRADA ? { stage_id: v.etapa } : {}),
              ...(v.responsavel && v.responsavel !== NA_FILA ? { assignee_user_id: v.responsavel } : {}),
            })
          : createContact(accountId, base)
      }
      // Edição: só o que mudou. Campo esvaziado vai vazio — o servidor limpa.
      const fields: FieldValueInput[] = Object.entries(v.campos)
        .filter(([campo, valor]) => valor !== (inicial.campos[campo] ?? ''))
        .map(([field_id, value]) => ({ field_id, value }))
      const base = {
        ...(v.nome !== inicial.nome ? { name: v.nome } : {}),
        ...(v.telefone !== inicial.telefone ? { phone: v.telefone } : {}),
        ...(v.email !== inicial.email ? { email: v.email } : {}),
        ...(v.autorizou !== inicial.autorizou ? { contact_opt_in: v.autorizou } : {}),
        ...(fields.length ? { fields } : {}),
      }
      if (tipo === 'contato') return updateContact(accountId, existente.id, base)
      const responsavelMudou = v.responsavel !== inicial.responsavel
      return updateLead(accountId, existente.id, {
        ...base,
        ...(v.etapa !== inicial.etapa && v.etapa && v.etapa !== ETAPA_DE_ENTRADA ? { stage_id: v.etapa } : {}),
        ...(responsavelMudou
          ? v.responsavel === NA_FILA || v.responsavel === ''
            ? { unassign: true }
            : { assignee_user_id: v.responsavel }
          : {}),
      })
    },
    onSuccess: () => {
      // A mesma pessoa aparece nas duas listas e no inbox: tudo relê.
      void queryClient.invalidateQueries({ queryKey: getListLeadsQueryKey(accountId) })
      void queryClient.invalidateQueries({ queryKey: getListContactsQueryKey(accountId) })
      void queryClient.invalidateQueries({ queryKey: getListConversationsQueryKey(accountId) })
      if (existente) {
        void queryClient.invalidateQueries({ queryKey: getGetLeadQueryKey(accountId, existente.id) })
        void queryClient.invalidateQueries({ queryKey: getGetContactQueryKey(accountId, existente.id) })
      }
      toast({
        title: existente
          ? t('pages.cadastro.salvo')
          : t(tipo === 'lead' ? 'pages.cadastro.leadCadastrado' : 'pages.cadastro.contatoCadastrado'),
        tone: 'success',
      })
      onFechar()
    },
    onError: (erro) => {
      const corpo = erro instanceof ApiError && typeof erro.body === 'object' && erro.body !== null
        ? (erro.body as { error?: string; code?: string; details?: Record<string, string> })
        : {}
      if (corpo.code === 'lead_ja_existe' && corpo.details?.['id']) {
        setDuplicado({ id: corpo.details['id'], mensagem: corpo.error ?? '' })
        setErros({})
        return
      }
      setDuplicado(null)
      setErros({ ...(corpo.details ?? {}), geral: corpo.error ?? t('pages.cadastro.salvarErro') })
    },
  })

  const alterado = JSON.stringify(v) !== JSON.stringify(inicial)
  const enviar = (e: FormEvent) => {
    e.preventDefault()
    if (existente && !alterado) {
      onFechar()
      return
    }
    salvar.mutate()
  }
  const campo = (chave: keyof Omit<Valores, 'campos'>) => (valor: string) => {
    setV((antes) => ({ ...antes, [chave]: valor }))
    setErros((antes) => ({ ...antes, [chave === 'telefone' ? 'phone' : chave === 'nome' ? 'name' : chave]: '' }))
  }

  return (
    <form onSubmit={enviar} className="flex flex-col gap-4" noValidate>
      {duplicado ? (
        <div role="alert" className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-border bg-muted/50 p-3">
          <span className="text-callout">{duplicado.mensagem}</span>
          <Button type="button" size="sm" variant="outline" onClick={() => onAbrirExistente(duplicado.id)}>
            {t('pages.cadastro.abrirExistente')}
          </Button>
        </div>
      ) : erros['geral'] ? (
        <p role="alert" className="text-callout text-destructive">
          {erros['geral']}
        </p>
      ) : null}

      <fieldset disabled={somenteLeitura} className="flex flex-col gap-4">
      <div className="grid gap-4 sm:grid-cols-2">
        <div className="flex flex-col gap-1.5 sm:col-span-2">
          <Label htmlFor="cadastro-nome">{t('pages.cadastro.nome')}</Label>
          <Input
            id="cadastro-nome"
            value={v.nome}
            placeholder={t('pages.cadastro.nomeDica')}
            aria-invalid={erros['name'] ? true : undefined}
            onChange={(e) => campo('nome')(e.target.value)}
          />
          {erros['name'] ? <p className="text-caption text-destructive">{erros['name']}</p> : null}
        </div>
        <div className="flex flex-col gap-1.5">
          <Label htmlFor="cadastro-telefone">{t('pages.cadastro.telefone')}</Label>
          <Input
            id="cadastro-telefone"
            value={v.telefone}
            inputMode="tel"
            placeholder="(31) 98888-7777"
            disabled={conversaAndando}
            aria-invalid={erros['phone'] ? true : undefined}
            onChange={(e) => campo('telefone')(e.target.value)}
          />
          {erros['phone'] ? (
            <p className="text-caption text-destructive">{erros['phone']}</p>
          ) : conversaAndando ? (
            <p className="text-caption text-muted-foreground">{t('pages.cadastro.telefoneTravado')}</p>
          ) : null}
        </div>
        <div className="flex flex-col gap-1.5">
          <Label htmlFor="cadastro-email">{t('pages.cadastro.email')}</Label>
          <Input
            id="cadastro-email"
            type="email"
            value={v.email}
            placeholder="nome@empresa.com.br"
            aria-invalid={erros['email'] ? true : undefined}
            onChange={(e) => campo('email')(e.target.value)}
          />
          {erros['email'] ? <p className="text-caption text-destructive">{erros['email']}</p> : null}
        </div>

        {tipo === 'lead' ? (
          <>
            <div className="flex flex-col gap-1.5">
              <Label htmlFor="cadastro-etapa">{t('pages.cadastro.etapa')}</Label>
              <Select value={v.etapa || ETAPA_DE_ENTRADA} onValueChange={campo('etapa')}>
                <SelectTrigger id="cadastro-etapa">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  {!existente ? <SelectItem value={ETAPA_DE_ENTRADA}>{t('pages.cadastro.etapaEntrada')}</SelectItem> : null}
                  {etapas.map((e) => (
                    <SelectItem key={e.id} value={e.id}>
                      {e.rotulo}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </div>
            <div className="flex flex-col gap-1.5">
              <Label htmlFor="cadastro-responsavel">{t('pages.cadastro.responsavel')}</Label>
              <Select value={v.responsavel || NA_FILA} onValueChange={campo('responsavel')}>
                <SelectTrigger id="cadastro-responsavel">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value={NA_FILA}>{t('pages.cadastro.naFila')}</SelectItem>
                  {membros.map((m) => (
                    <SelectItem key={m.user_id} value={m.user_id}>
                      {m.name}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </div>
          </>
        ) : null}
      </div>

      <Consentimento
        consentimento={existente?.consent}
        origem={existente?.consent_source}
        autorizou={v.autorizou}
        onChange={(autorizou) => setV((antes) => ({ ...antes, autorizou }))}
      />

      {campos.length > 0 ? (
        <fieldset className="flex flex-col gap-3 border-t border-border pt-4">
          <legend className="sr-only">
            {t(tipo === 'lead' ? 'pages.cadastro.camposDoLead' : 'pages.cadastro.camposDoContato')}
          </legend>
          <div className="grid gap-4 sm:grid-cols-2">
            {campos.map((c) => (
              <CampoPorTipo
                key={c.id}
                campo={c}
                valor={v.campos[c.id] ?? ''}
                erro={erros[c.id] || undefined}
                onChange={(valor) => {
                  setV((antes) => ({ ...antes, campos: { ...antes.campos, [c.id]: valor } }))
                  setErros((antes) => ({ ...antes, [c.id]: '' }))
                }}
              />
            ))}
          </div>
        </fieldset>
      ) : null}
      </fieldset>

      <DialogFooter>
        <Button type="button" variant="outline" onClick={onFechar} disabled={salvar.isPending}>
          {somenteLeitura ? t('common.close') : t('common.cancel')}
        </Button>
        {somenteLeitura ? null : (
        <Button type="submit" disabled={salvar.isPending || v.telefone.trim() === '' || (!!existente && !alterado)}>
          {salvar.isPending
            ? t('pages.cadastro.salvando')
            : existente
              ? t('pages.cadastro.salvar')
              : t(tipo === 'lead' ? 'pages.cadastro.cadastrarLead' : 'pages.cadastro.cadastrarContato')}
        </Button>
        )}
      </DialogFooter>
    </form>
  )
}

/** Etapas como "Funil › Etapa": o mesmo nome de etapa se repete entre funis. */
function useOpcoesDeEtapa(accountId: string, ligado: boolean): Array<{ id: string; rotulo: string }> {
  const etapasQuery = useListAllStages(accountId, { query: { enabled: ligado } })
  const funisQuery = useListPipelines(accountId, { query: { enabled: ligado } })
  return useMemo(() => {
    const nomeDoFunil = new Map((dados(funisQuery.data) ?? []).map((f) => [f.id, f.name]))
    return (dados(etapasQuery.data) ?? []).map((e) => ({
      id: e.id,
      rotulo: `${nomeDoFunil.get(e.pipeline_id) ?? '—'} › ${e.name}`,
    }))
  }, [etapasQuery.data, funisQuery.data])
}

/**
 * Se a pessoa pode receber mensagem automática que puxa conversa. Quem
 * escreveu autorizou conversando; quem pediu para parar só volta escrevendo —
 * a equipe não pode desfazer isso por aqui. Para os demais, a caixa registra a
 * autorização dada fora do WhatsApp.
 */
function Consentimento({
  consentimento,
  origem,
  autorizou,
  onChange,
}: {
  consentimento: ContactConsent | undefined
  origem: ConsentSource | undefined
  autorizou: boolean
  onChange: (autorizou: boolean) => void
}) {
  const { t } = useTranslation()
  if (consentimento === 'opted_out') {
    return <p className="text-callout text-muted-foreground">{t('pages.cadastro.consentimento.pediuParar')}</p>
  }
  if (consentimento === 'authorized' && origem === 'conversa') {
    return <p className="text-callout text-muted-foreground">{t('pages.cadastro.consentimento.conversou')}</p>
  }
  return (
    <div className="flex items-start gap-3">
      <Switch id="cadastro-autorizou" checked={autorizou} onCheckedChange={onChange} className="mt-0.5" />
      <div className="flex flex-col gap-0.5">
        <Label htmlFor="cadastro-autorizou">{t('pages.cadastro.consentimento.rotulo')}</Label>
        <p className="text-caption text-muted-foreground">{t('pages.cadastro.consentimento.dica')}</p>
      </div>
    </div>
  )
}
