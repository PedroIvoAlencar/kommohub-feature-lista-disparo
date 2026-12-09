import { useMutation } from '@tanstack/react-query'
import { ChevronDown } from 'lucide-react'
import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { useListFields } from '@/api/gen/endpoints/fields/fields'
import { reparseLeadImport } from '@/api/gen/endpoints/lead-imports/lead-imports'
import type {
  ImportColumn,
  ImportDelimiter,
  ImportSuggestionConfidence,
  ImportTargetKind,
  LeadImport,
  LeadImportParseEncoding,
} from '@/api/gen/model'
import { mensagemDoErro } from '@/api/erros'
import { dados } from '@/api/unwrap'
import {
  IGNORAR,
  mapeamentoInicial,
  problemasDoMapeamento,
  rotuloDaColuna,
  type ValorDoDestino,
} from '@/components/importacao/destinos'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Label } from '@/components/ui/label'
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectLabel,
  SelectSeparator,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Dica } from '@/components/ui/tooltip'

/** Destinos que não são campo da ficha, na ordem em que aparecem no seletor. */
const DESTINOS_DO_LEAD = ['name', 'phone', 'phone_ddd'] as const
const DESTINOS_DO_FUNIL = ['pipeline', 'stage', 'assignee'] as const

const TOM_DA_CONFIANCA: Record<ImportSuggestionConfidence, 'success' | 'neutral' | 'warning'> = {
  high: 'success',
  medium: 'neutral',
  low: 'warning',
}

/**
 * Passo 2: conferir para onde cada coluna vai. O servidor já sugeriu (pelo
 * nome e pelo conteúdo); aqui a pessoa confirma ou troca. Nada é gravado até
 * "Continuar", que manda o mapeamento e volta com a prévia.
 */
export function PassoColunas({
  accountId,
  importacao,
  pendente,
  onContinuar,
  onRelida,
}: {
  accountId: string
  importacao: LeadImport
  pendente: boolean
  onContinuar: (escolhas: Record<number, ValorDoDestino>) => void
  onRelida: (imp: LeadImport) => void
}) {
  const { t } = useTranslation()
  const [escolhas, setEscolhas] = useState(() => mapeamentoInicial(importacao))
  const camposQuery = useListFields(accountId, { entity: 'lead' }, { query: { enabled: true } })
  const campos = useMemo(() => dados(camposQuery.data) ?? [], [camposQuery.data])

  const problemas = problemasDoMapeamento(escolhas)
  const repetidas = new Set(
    problemas.flatMap((p) => (p.tipo === 'destino_repetido' ? p.colunas : [])),
  )
  const semTelefone = problemas.some((p) => p.tipo === 'sem_telefone')

  const nomeDoDestino = (v: ValorDoDestino): string => {
    if (v.startsWith('field:')) {
      return campos.find((c) => `field:${c.id}` === v)?.name ?? t('pages.importacao.colunas.campoSumiu')
    }
    return t(`pages.importacao.destino.${v as Exclude<ImportTargetKind, 'field'>}`)
  }

  return (
    <div className="flex flex-col gap-4">
      <LeituraDoArquivo accountId={accountId} importacao={importacao} onRelida={onRelida} />

      <ul className="flex flex-col divide-y divide-border rounded-lg border border-border">
        {importacao.columns.map((coluna) => (
          <LinhaDaColuna
            key={coluna.index}
            coluna={coluna}
            valor={escolhas[coluna.index] ?? IGNORAR}
            repetida={repetidas.has(coluna.index)}
            campos={campos}
            nomeDoDestino={nomeDoDestino}
            onEscolher={(v) => setEscolhas((antes) => ({ ...antes, [coluna.index]: v }))}
          />
        ))}
      </ul>

      <div className="flex flex-wrap items-center justify-between gap-3">
        <div role="status" className="text-callout text-muted-foreground">
          {semTelefone ? (
            <span className="text-destructive">{t('pages.importacao.colunas.semTelefone')}</span>
          ) : repetidas.size > 0 ? (
            <span className="text-destructive">{t('pages.importacao.colunas.repetido')}</span>
          ) : (
            t('pages.importacao.colunas.pronto')
          )}
        </div>
        <Button
          onClick={() => onContinuar(escolhas)}
          disabled={pendente || problemas.length > 0}
        >
          {pendente ? t('pages.importacao.colunas.calculando') : t('pages.importacao.colunas.continuar')}
        </Button>
      </div>
    </div>
  )
}

function LinhaDaColuna({
  coluna,
  valor,
  repetida,
  campos,
  nomeDoDestino,
  onEscolher,
}: {
  coluna: ImportColumn
  valor: ValorDoDestino
  repetida: boolean
  campos: Array<{ id: string; name: string }>
  nomeDoDestino: (v: ValorDoDestino) => string
  onEscolher: (v: ValorDoDestino) => void
}) {
  const { t } = useTranslation()
  const sugestao = coluna.suggestion
  const rotulo = rotuloDaColuna(coluna)
  const seguiuASugestao =
    sugestao !== undefined &&
    valor ===
      (sugestao.target.kind === 'field' ? `field:${sugestao.target.field_id}` : sugestao.target.kind)

  return (
    <li className="grid gap-2 p-3 md:grid-cols-[minmax(0,1fr)_minmax(0,16rem)] md:items-center md:gap-4">
      <div className="flex min-w-0 flex-col gap-0.5">
        <span className="flex items-center gap-2">
          <span className="truncate text-body font-medium">{rotulo}</span>
          <span className="shrink-0 text-caption tabular-nums text-muted-foreground">
            {t('pages.importacao.colunas.preenchida', { pct: Math.round(coluna.fill_rate * 100) })}
          </span>
        </span>
        <span className="truncate text-callout text-muted-foreground">
          {coluna.samples.length > 0 ? coluna.samples.join(' · ') : t('pages.importacao.colunas.vazia')}
        </span>
      </div>

      <div className="flex flex-col gap-1">
        <Select value={valor} onValueChange={onEscolher}>
          <SelectTrigger
            aria-label={t('pages.importacao.colunas.destinoDe', { coluna: rotulo })}
            aria-invalid={repetida || undefined}
            className={repetida ? 'border-destructive' : undefined}
          >
            <SelectValue>{valor === IGNORAR ? t('pages.importacao.destino.ignore') : nomeDoDestino(valor)}</SelectValue>
          </SelectTrigger>
          <SelectContent>
            <SelectGroup>
              <SelectLabel>{t('pages.importacao.colunas.grupoLead')}</SelectLabel>
              {DESTINOS_DO_LEAD.map((d) => (
                <SelectItem key={d} value={d}>
                  {t(`pages.importacao.destino.${d}`)}
                </SelectItem>
              ))}
            </SelectGroup>
            <SelectGroup>
              <SelectLabel>{t('pages.importacao.colunas.grupoFunil')}</SelectLabel>
              {DESTINOS_DO_FUNIL.map((d) => (
                <SelectItem key={d} value={d}>
                  {t(`pages.importacao.destino.${d}`)}
                </SelectItem>
              ))}
            </SelectGroup>
            {campos.length > 0 ? (
              <SelectGroup>
                <SelectLabel>{t('pages.importacao.colunas.grupoCampos')}</SelectLabel>
                {campos.map((c) => (
                  <SelectItem key={c.id} value={`field:${c.id}`}>
                    {c.name}
                  </SelectItem>
                ))}
              </SelectGroup>
            ) : null}
            <SelectSeparator />
            <SelectItem value={IGNORAR}>{t('pages.importacao.destino.ignore')}</SelectItem>
          </SelectContent>
        </Select>
        {sugestao && seguiuASugestao ? (
          <Dica texto={sugestao.reason}>
            <span tabIndex={0} className="w-fit rounded-md focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring">
              <Badge tone={TOM_DA_CONFIANCA[sugestao.confidence]} className="cursor-default text-caption">
                {t(`pages.importacao.confianca.${sugestao.confidence}`)}
              </Badge>
            </span>
          </Dica>
        ) : null}
      </div>
    </li>
  )
}

/**
 * "O arquivo foi lido errado?": acentos trocados (encoding) ou tudo numa
 * coluna só (delimitador). Reler descarta o mapeamento — as colunas mudam.
 */
function LeituraDoArquivo({
  accountId,
  importacao,
  onRelida,
}: {
  accountId: string
  importacao: LeadImport
  onRelida: (imp: LeadImport) => void
}) {
  const { t } = useTranslation()
  const [aberto, setAberto] = useState(false)
  const reler = useMutation({
    mutationFn: async (mudanca: { encoding?: LeadImportParseEncoding; delimiter?: ImportDelimiter; header_row?: number }) => {
      const imp = dados(await reparseLeadImport(accountId, importacao.id, mudanca))
      if (!imp) throw new Error('a API não devolveu a importação')
      return imp
    },
    onSuccess: onRelida,
  })

  return (
    <div className="flex flex-col gap-2 rounded-lg bg-muted/50 p-3">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <p className="text-callout text-muted-foreground">
          {t('pages.importacao.colunas.leitura', {
            linhas: importacao.total_rows.toLocaleString('pt-BR'),
            encoding: t(`pages.importacao.encoding.${importacao.encoding}`),
            delimitador: t(`pages.importacao.delimitador.${importacao.delimiter}`),
          })}
        </p>
        <Button variant="ghost" size="sm" aria-expanded={aberto} onClick={() => setAberto((a) => !a)}>
          {t('pages.importacao.colunas.lidoErrado')}
          <ChevronDown className={aberto ? 'size-4 rotate-180' : 'size-4'} aria-hidden />
        </Button>
      </div>
      {importacao.warnings.length > 0 ? (
        <ul className="list-disc pl-5 text-callout text-muted-foreground">
          {importacao.warnings.map((a) => (
            <li key={a}>{a}</li>
          ))}
        </ul>
      ) : null}
      {aberto ? (
        <div className="grid gap-3 sm:grid-cols-3">
          <div className="flex flex-col gap-1.5">
            <Label>{t('pages.importacao.colunas.encodingLabel')}</Label>
            <Select
              value={importacao.encoding}
              disabled={reler.isPending}
              onValueChange={(v) => reler.mutate({ encoding: v as LeadImportParseEncoding })}
            >
              <SelectTrigger aria-label={t('pages.importacao.colunas.encodingLabel')}>
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                {(['utf-8', 'windows-1252', 'utf-16'] as const).map((e) => (
                  <SelectItem key={e} value={e}>
                    {t(`pages.importacao.encoding.${e}`)}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </div>
          <div className="flex flex-col gap-1.5">
            <Label>{t('pages.importacao.colunas.delimitadorLabel')}</Label>
            <Select
              value={importacao.delimiter}
              disabled={reler.isPending}
              onValueChange={(v) => reler.mutate({ delimiter: v as ImportDelimiter })}
            >
              <SelectTrigger aria-label={t('pages.importacao.colunas.delimitadorLabel')}>
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                {(['semicolon', 'comma', 'tab', 'pipe'] as const).map((d) => (
                  <SelectItem key={d} value={d}>
                    {t(`pages.importacao.delimitador.${d}`)}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </div>
          <div className="flex flex-col gap-1.5">
            <Label>{t('pages.importacao.colunas.cabecalhoLabel')}</Label>
            <Select
              value={String(importacao.header_row)}
              disabled={reler.isPending}
              onValueChange={(v) => reler.mutate({ header_row: Number(v) })}
            >
              <SelectTrigger aria-label={t('pages.importacao.colunas.cabecalhoLabel')}>
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="0">{t('pages.importacao.colunas.detectarCabecalho')}</SelectItem>
                {[1, 2, 3, 4, 5].map((n) => (
                  <SelectItem key={n} value={String(n)}>
                    {t('pages.importacao.colunas.linhaN', { n })}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </div>
          {reler.isError ? (
            <p role="alert" className="text-callout text-destructive sm:col-span-3">
              {mensagemDoErro(reler.error) ?? t('pages.importacao.colunas.relerErro')}
            </p>
          ) : null}
        </div>
      ) : null}
    </div>
  )
}
