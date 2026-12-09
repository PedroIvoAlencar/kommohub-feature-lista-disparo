import { useMutation, useQueryClient } from '@tanstack/react-query'
import { createRoute, useNavigate } from '@tanstack/react-router'
import { Pencil, Plus, Sparkles, Trash2 } from 'lucide-react'
import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'

import {
  createField,
  deleteField,
  getListFieldsQueryKey,
  updateField,
  useListFields,
} from '@/api/gen/endpoints/fields/fields'
import { EntityType, FieldType, type CustomField } from '@/api/gen/model'
import { tentarSalvoNaoImplementado } from '@/api/erros'
import { dados } from '@/api/unwrap'
import { SyncBadge } from '@/components/kommo/sync-badge'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card } from '@/components/ui/card'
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
import { SkeletonTable } from '@/components/ui/skeleton'
import { Switch } from '@/components/ui/switch'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { Tabs, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { Textarea } from '@/components/ui/textarea'
import { useToast } from '@/components/ui/toast'
import { useResolvedAccountId } from '@/lib/use-account-id'
import { useBuscaNaUrl } from '@/lib/use-busca-na-url'
import { useContaSolo } from '@/lib/use-conta-atual'
import { panelRoute } from '@/routes/panel'
import { camposSearchSchema, type CampoEntity } from '@/routes/search'

/** §2.4 — campos por entidade (lead/contato/empresa), com preenchimento por IA. */
export const camposRoute = createRoute({
  getParentRoute: () => panelRoute,
  path: '/campos',
  validateSearch: camposSearchSchema,
  component: CamposPage,
})

const ENTITIES = [
  { value: 'lead', labelKey: 'pages.campos.entityLead' },
  { value: 'contato', labelKey: 'pages.campos.entityContato' },
  { value: 'empresa', labelKey: 'pages.campos.entityEmpresa' },
] as const satisfies ReadonlyArray<{ value: CampoEntity; labelKey: string }>

/** Entidade da URL (pt) → entidade do contrato (en). */
const ENTIDADE_API: Record<CampoEntity, EntityType> = {
  lead: EntityType.lead,
  contato: EntityType.contact,
  empresa: EntityType.company,
}

const TIPOS_COM_OPCOES: FieldType[] = [FieldType.select, FieldType.multiselect]

type RascunhoCampo = {
  id?: string
  name: string
  field_type: FieldType
  required: boolean
  ai_fill_enabled: boolean
  ai_fill_instruction: string
  options: string[]
}

function CamposPage() {
  const { t } = useTranslation()
  const search = camposRoute.useSearch()
  const navigate = useNavigate({ from: camposRoute.fullPath })
  const accountId = useResolvedAccountId()
  const queryClient = useQueryClient()
  const { toast } = useToast()
  // Conta solo não sincroniza com CRM — a coluna de sync inteira sai, em vez
  // de exibir "local" eterno como se houvesse pendência.
  const solo = useContaSolo()

  const [busca, setBusca] = useBuscaNaUrl(search.q ?? '', (valor) => {
    void navigate({
      search: (prev) => ({ ...prev, q: valor === '' ? undefined : valor }),
      replace: true,
    })
  })

  const entity = ENTIDADE_API[search.entidade]
  const query = useListFields(
    accountId ?? '',
    { entity },
    { query: { enabled: accountId !== null, retry: tentarSalvoNaoImplementado } },
  )
  const todos = useMemo(() => dados(query.data) ?? [], [query.data])

  const campos = useMemo(() => {
    const q = search.q?.toLowerCase()
    return todos.filter(
      (c) =>
        (!search.apenasIa || c.ai_fill_enabled) &&
        (!q || c.name.toLowerCase().includes(q)),
    )
  }, [todos, search.q, search.apenasIa])

  const [dialogo, setDialogo] = useState<RascunhoCampo | null>(null)
  const [apagar, setApagar] = useState<CustomField | null>(null)

  const invalidar = () =>
    void queryClient.invalidateQueries({
      queryKey: getListFieldsQueryKey(accountId ?? '', { entity }),
    })

  const salvar = useMutation({
    mutationFn: async (r: RascunhoCampo) => {
      const options = TIPOS_COM_OPCOES.includes(r.field_type) ? r.options : undefined
      if (r.id) {
        await updateField(accountId ?? '', r.id, {
          name: r.name,
          field_type: r.field_type,
          required: r.required,
          ai_fill_enabled: r.ai_fill_enabled,
          ai_fill_instruction: r.ai_fill_instruction,
          options,
        })
      } else {
        await createField(accountId ?? '', {
          entity,
          name: r.name,
          field_type: r.field_type,
          required: r.required,
          ai_fill_enabled: r.ai_fill_enabled,
          ai_fill_instruction: r.ai_fill_instruction,
          options,
        })
      }
    },
    onSuccess: () => {
      invalidar()
      setDialogo(null)
    },
    onError: () => toast({ title: t('pages.campos.saveError'), tone: 'destructive' }),
  })

  const excluir = useMutation({
    mutationFn: (id: string) => deleteField(accountId ?? '', id),
    onSuccess: () => {
      invalidar()
      setApagar(null)
    },
    onError: () => {
      setApagar(null)
      toast({ title: t('pages.campos.deleteError'), tone: 'destructive' })
    },
  })

  const novo = (): RascunhoCampo => ({
    name: '',
    field_type: FieldType.text,
    required: false,
    ai_fill_enabled: false,
    ai_fill_instruction: '',
    options: [],
  })

  return (
    <div className="flex flex-col gap-6 p-4 md:p-6">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div>
          <h1 className="text-xl font-semibold tracking-tight">{t('pages.campos.title')}</h1>
          <p className="text-callout text-muted-foreground">{t('pages.campos.subtitle')}</p>
        </div>
        <Button size="sm" onClick={() => setDialogo(novo())}>
          <Plus className="size-4" />
          {t('pages.campos.newField')}
        </Button>
      </div>

      <Tabs
        value={search.entidade}
        onValueChange={(value) =>
          void navigate({
            search: (prev) => ({ ...prev, entidade: value as CampoEntity }),
            replace: true,
          })
        }
      >
        <TabsList>
          {ENTITIES.map((e) => (
            <TabsTrigger key={e.value} value={e.value}>
              {t(e.labelKey)}
            </TabsTrigger>
          ))}
        </TabsList>
      </Tabs>

      <div className="flex flex-wrap items-center gap-4">
        <Input
          value={busca}
          onChange={(event) => setBusca(event.target.value)}
          placeholder={t('common.searchPlaceholder')}
          className="w-full sm:max-w-xs"
          aria-label={t('common.search')}
        />
        <div className="flex items-center gap-2">
          <Switch
            id="apenas-ia"
            checked={search.apenasIa}
            onCheckedChange={(checked) =>
              void navigate({
                search: (prev) => ({ ...prev, apenasIa: checked || undefined }),
                replace: true,
              })
            }
          />
          <Label htmlFor="apenas-ia">{t('pages.campos.onlyAiFill')}</Label>
        </div>
      </div>

      <Card>
        {query.isPending && accountId !== null ? (
          <div className="p-4">
            <SkeletonTable rows={6} />
          </div>
        ) : query.error ? (
          <div className="p-8">
            <EmptyState
              title={t('pages.campos.errorTitle')}
              description={t('pages.campos.errorBody')}
            />
          </div>
        ) : campos.length === 0 ? (
          <div className="p-8">
            <EmptyState
              title={t('pages.campos.emptyTitle')}
              description={t('pages.campos.emptyBody')}
            />
          </div>
        ) : (
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>{t('pages.campos.colName')}</TableHead>
                <TableHead>{t('pages.campos.colType')}</TableHead>
                <TableHead className="hidden md:table-cell">{t('pages.campos.colFlags')}</TableHead>
                {solo ? null : <TableHead>{t('pages.campos.colSync')}</TableHead>}
                <TableHead />
              </TableRow>
            </TableHeader>
            <TableBody>
              {campos.map((c) => (
                <TableRow key={c.id}>
                  <TableCell className="font-medium">{c.name}</TableCell>
                  <TableCell className="text-muted-foreground">
                    {t(`pages.campos.type.${c.field_type}`)}
                  </TableCell>
                  <TableCell className="hidden md:table-cell">
                    <div className="flex flex-wrap gap-1">
                      {c.required ? (
                        <Badge tone="neutral">{t('pages.campos.required')}</Badge>
                      ) : null}
                      {c.ai_fill_enabled ? (
                        <Badge tone="ai">
                          <Sparkles className="mr-1 size-3" />
                          {t('pages.campos.aiFill')}
                        </Badge>
                      ) : null}
                    </div>
                  </TableCell>
                  {solo ? null : (
                    <TableCell>
                      <SyncBadge state={c.sync_state} />
                    </TableCell>
                  )}
                  <TableCell className="text-right">
                    <div className="flex justify-end gap-2">
                      <button
                        type="button"
                        aria-label={t('common.edit')}
                        className="text-muted-foreground hover:text-foreground"
                        onClick={() =>
                          setDialogo({
                            id: c.id,
                            name: c.name,
                            field_type: c.field_type,
                            required: c.required,
                            ai_fill_enabled: c.ai_fill_enabled,
                            ai_fill_instruction: c.ai_fill_instruction ?? '',
                            options: (c.options ?? []).map((o) => o.value),
                          })
                        }
                      >
                        <Pencil className="size-4" />
                      </button>
                      <button
                        type="button"
                        aria-label={t('common.delete')}
                        className="text-muted-foreground hover:text-destructive"
                        onClick={() => setApagar(c)}
                      >
                        <Trash2 className="size-4" />
                      </button>
                    </div>
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        )}
      </Card>

      {dialogo ? (
        <DialogoCampo
          rascunho={dialogo}
          pendente={salvar.isPending}
          onCancelar={() => setDialogo(null)}
          onSalvar={(r) => salvar.mutate(r)}
        />
      ) : null}

      <ConfirmDialog
        open={apagar !== null}
        onOpenChange={(o) => !o && setApagar(null)}
        title={t('pages.campos.deleteTitle', { name: apagar?.name ?? '' })}
        description={t('pages.campos.deleteBody')}
        confirmLabel={t('common.delete')}
        pending={excluir.isPending}
        onConfirm={() => apagar && excluir.mutate(apagar.id)}
      />
    </div>
  )
}

function DialogoCampo({
  rascunho,
  pendente,
  onCancelar,
  onSalvar,
}: {
  rascunho: RascunhoCampo
  pendente: boolean
  onCancelar: () => void
  onSalvar: (r: RascunhoCampo) => void
}) {
  const { t } = useTranslation()
  const [r, setR] = useState(rascunho)
  const comOpcoes = TIPOS_COM_OPCOES.includes(r.field_type)
  const iaSemInstrucao = r.ai_fill_enabled && r.ai_fill_instruction.trim() === ''

  return (
    <Dialog open onOpenChange={(o) => !o && onCancelar()}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>
            {rascunho.id ? t('pages.campos.editField') : t('pages.campos.newField')}
          </DialogTitle>
        </DialogHeader>
        <form
          className="flex flex-col gap-4"
          onSubmit={(e) => {
            e.preventDefault()
            if (r.name.trim() && !iaSemInstrucao) onSalvar({ ...r, name: r.name.trim() })
          }}
        >
          <div className="flex flex-col gap-1.5">
            <Label htmlFor="nome">{t('pages.campos.fieldName')}</Label>
            <Input
              id="nome"
              value={r.name}
              onChange={(e) => setR({ ...r, name: e.target.value })}
              autoFocus
            />
          </div>

          <div className="flex flex-col gap-1.5">
            <Label>{t('pages.campos.fieldType')}</Label>
            <Select
              value={r.field_type}
              onValueChange={(v) => setR({ ...r, field_type: v as FieldType })}
            >
              <SelectTrigger>
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                {Object.values(FieldType).map((tipo) => (
                  <SelectItem key={tipo} value={tipo}>
                    {t(`pages.campos.type.${tipo}`)}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </div>

          {comOpcoes ? (
            <div className="flex flex-col gap-1.5">
              <Label htmlFor="opcoes">{t('pages.campos.options')}</Label>
              <Textarea
                id="opcoes"
                value={r.options.join('\n')}
                onChange={(e) =>
                  setR({ ...r, options: e.target.value.split('\n').map((s) => s.trim()).filter(Boolean) })
                }
                placeholder={t('pages.campos.optionsPlaceholder')}
                rows={4}
              />
            </div>
          ) : null}

          <label className="flex items-center gap-2 text-callout">
            <Switch
              checked={r.required}
              onCheckedChange={(v) => setR({ ...r, required: v })}
            />
            {t('pages.campos.required')}
          </label>

          <label className="flex items-center gap-2 text-callout">
            <Switch
              checked={r.ai_fill_enabled}
              onCheckedChange={(v) => setR({ ...r, ai_fill_enabled: v })}
            />
            {t('pages.campos.aiFill')}
          </label>

          {r.ai_fill_enabled ? (
            <div className="flex flex-col gap-1.5">
              <Label htmlFor="instrucao">{t('pages.campos.aiInstruction')}</Label>
              <Textarea
                id="instrucao"
                value={r.ai_fill_instruction}
                onChange={(e) => setR({ ...r, ai_fill_instruction: e.target.value })}
                placeholder={t('pages.campos.aiInstructionPlaceholder')}
                rows={3}
              />
              {iaSemInstrucao ? (
                <p className="text-caption text-destructive">{t('pages.campos.aiInstructionRequired')}</p>
              ) : null}
            </div>
          ) : null}

          <DialogFooter>
            <Button type="button" variant="outline" onClick={onCancelar} disabled={pendente}>
              {t('common.cancel')}
            </Button>
            <Button type="submit" disabled={pendente || r.name.trim() === '' || iaSemInstrucao}>
              {pendente ? t('common.saving') : t('common.save')}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}
