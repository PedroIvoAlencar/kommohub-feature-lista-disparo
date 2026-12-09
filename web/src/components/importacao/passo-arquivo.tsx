import { useMutation } from '@tanstack/react-query'
import { Download, FileUp } from 'lucide-react'
import { useId, useRef, useState, type DragEvent } from 'react'
import { useTranslation } from 'react-i18next'

import { useListFields } from '@/api/gen/endpoints/fields/fields'
import { uploadLeadImport } from '@/api/gen/endpoints/lead-imports/lead-imports'
import type { LeadImport } from '@/api/gen/model'
import { mensagemDoErro } from '@/api/erros'
import { dados } from '@/api/unwrap'
import { Button } from '@/components/ui/button'
import { cn } from '@/lib/utils'

/** O servidor recusa acima disso; conferir antes poupa o upload inteiro. */
const TETO_BYTES = 5 * 1024 * 1024

/**
 * Passo 1: soltar o arquivo. A leitura (encoding, delimitador, cabeçalho) e o
 * reconhecimento das colunas acontecem no servidor — aqui é só entregar o
 * arquivo e dizer, em português, por que um arquivo foi recusado.
 */
export function PassoArquivo({
  accountId,
  onEnviado,
}: {
  accountId: string
  onEnviado: (imp: LeadImport) => void
}) {
  const { t } = useTranslation()
  const idDoCampo = useId()
  const campo = useRef<HTMLInputElement>(null)
  const [arrastando, setArrastando] = useState(false)
  const [erroLocal, setErroLocal] = useState<string | null>(null)

  const enviar = useMutation({
    mutationFn: async (arquivo: File) => {
      const imp = dados(await uploadLeadImport(accountId, { file: arquivo }))
      if (!imp) throw new Error('a API não devolveu a importação')
      return imp
    },
    onSuccess: (imp) => onEnviado(imp),
  })

  const escolher = (arquivo: File | undefined) => {
    if (!arquivo) return
    setErroLocal(null)
    if (/\.xlsx?$/i.test(arquivo.name)) {
      setErroLocal(t('pages.importacao.arquivo.excel'))
      return
    }
    if (arquivo.size > TETO_BYTES) {
      setErroLocal(t('pages.importacao.arquivo.grandeDemais'))
      return
    }
    enviar.mutate(arquivo)
  }

  const soltar = (e: DragEvent<HTMLLabelElement>) => {
    e.preventDefault()
    setArrastando(false)
    escolher(e.dataTransfer.files[0])
  }

  const erro = erroLocal ?? (enviar.isError ? (mensagemDoErro(enviar.error) ?? t('pages.importacao.arquivo.erro')) : null)

  return (
    <div className="flex flex-col gap-3">
      <label
        htmlFor={idDoCampo}
        onDragOver={(e) => {
          e.preventDefault()
          setArrastando(true)
        }}
        onDragLeave={() => setArrastando(false)}
        onDrop={soltar}
        className={cn(
          'flex cursor-pointer flex-col items-center justify-center gap-3 rounded-lg border border-dashed border-border px-6 py-10 text-center transition-colors',
          'hover:border-foreground/40 focus-within:border-foreground/40',
          arrastando && 'border-foreground/60 bg-muted',
          enviar.isPending && 'pointer-events-none opacity-60',
        )}
      >
        <span className="flex h-10 w-10 items-center justify-center rounded-full bg-muted text-muted-foreground">
          <FileUp className="h-5 w-5" aria-hidden />
        </span>
        <span className="flex flex-col gap-1">
          <span className="text-body font-semibold">
            {enviar.isPending ? t('pages.importacao.arquivo.lendo') : t('pages.importacao.arquivo.soltar')}
          </span>
          <span className="text-callout text-muted-foreground">{t('pages.importacao.arquivo.dica')}</span>
        </span>
        <input
          ref={campo}
          id={idDoCampo}
          type="file"
          accept=".csv,.txt,text/csv,text/plain"
          className="sr-only"
          disabled={enviar.isPending}
          onChange={(e) => {
            escolher(e.target.files?.[0])
            e.target.value = '' // escolher o mesmo arquivo de novo tem de reenviar
          }}
        />
      </label>

      {erro ? (
        <p role="alert" className="text-callout text-destructive">
          {erro}
        </p>
      ) : null}

      <div>
        <BaixarModelo accountId={accountId} />
      </div>
    </div>
  )
}

/**
 * Um CSV de exemplo com as colunas que o reconhecimento entende de primeira —
 * inclusive os campos da ficha desta conta. `;` e BOM: é o que o Excel em
 * português abre sem perguntar nada.
 */
function BaixarModelo({ accountId }: { accountId: string }) {
  const { t } = useTranslation()
  const campos = useListFields(accountId, { entity: 'lead' }, { query: { enabled: accountId !== '' } })
  const nomesDosCampos = (dados(campos.data) ?? []).map((c) => c.name)

  const baixar = () => {
    const cabecalho = [
      t('pages.importacao.modelo.nome'),
      t('pages.importacao.modelo.telefone'),
      t('pages.importacao.modelo.etapa'),
      t('pages.importacao.modelo.responsavel'),
      ...nomesDosCampos,
    ]
    const exemplo = [
      t('pages.importacao.modelo.exemploNome'),
      '(11) 98888-7777',
      '',
      '',
      ...nomesDosCampos.map(() => ''),
    ]
    const linha = (celulas: string[]) =>
      celulas.map((c) => (/[;"\n]/.test(c) ? `"${c.replaceAll('"', '""')}"` : c)).join(';')
    const conteudo = `\uFEFF${linha(cabecalho)}\r\n${linha(exemplo)}\r\n`
    const url = URL.createObjectURL(new Blob([conteudo], { type: 'text/csv;charset=utf-8' }))
    const a = document.createElement('a')
    a.href = url
    a.download = t('pages.importacao.modelo.arquivo')
    a.click()
    URL.revokeObjectURL(url)
  }

  return (
    <Button type="button" variant="ghost" size="sm" onClick={baixar}>
      <Download className="size-4" />
      {t('pages.importacao.modelo.baixar')}
    </Button>
  )
}
