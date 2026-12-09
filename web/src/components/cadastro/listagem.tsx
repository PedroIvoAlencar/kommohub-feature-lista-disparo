import { ChevronLeft, ChevronRight, SearchX, Users } from 'lucide-react'
import { type ReactNode, useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { mensagemDoErro } from '@/api/erros'
import { Button } from '@/components/ui/button'
import { EmptyState } from '@/components/ui/empty-state'
import { Input } from '@/components/ui/input'
import { Skeleton } from '@/components/ui/skeleton'
import {
  Table,
  TableBody,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import { useDebounce } from '@/lib/use-debounce'
import { cn } from '@/lib/utils'

export interface Coluna {
  chave: string
  rotulo: string
  /** Some abaixo de `md`: no celular fica o que identifica a pessoa. */
  ocultarEstreito?: boolean
}

/**
 * A lista do cadastro (Leads e Contatos). Busca, filtros e página são da URL e
 * vão ao servidor — a tela só pede e mostra. A linha inteira abre o cadastro.
 */
export function ListagemDoCadastro<T>({
  busca,
  aoBuscar,
  placeholderBusca,
  filtros,
  colunas,
  itens,
  linha,
  chaveDoItem,
  aoAbrir,
  rotuloDaLinha,
  carregando,
  erro,
  total,
  pagina,
  porPagina,
  temProxima,
  aoPaginar,
  vazioTitulo,
  vazioDescricao,
  acaoVazio,
}: {
  busca: string
  aoBuscar: (termo: string) => void
  placeholderBusca: string
  filtros?: ReactNode
  colunas: Coluna[]
  itens: T[]
  linha: (item: T) => ReactNode
  chaveDoItem: (item: T) => string
  aoAbrir: (item: T) => void
  rotuloDaLinha: (item: T) => string
  carregando: boolean
  erro: unknown
  total: number
  pagina: number
  porPagina: number
  temProxima: boolean
  aoPaginar: (pagina: number) => void
  vazioTitulo: string
  vazioDescricao: string
  acaoVazio?: ReactNode
}) {
  const { t } = useTranslation()
  const filtrando = busca !== ''

  return (
    <div className="flex flex-col gap-4">
      <div className="flex flex-wrap items-center gap-2">
        {/*
          A busca é remontada pela `key` quando a URL muda (voltar, link colado):
          o campo acompanha sem um efeito de sincronização.
        */}
        <CampoBusca key={busca} inicial={busca} aoBuscar={aoBuscar} placeholder={placeholderBusca} />
        {filtros}
      </div>

      {erro ? (
        <EmptyState
          icon={SearchX}
          title={t('pages.cadastro.erroTitulo')}
          description={mensagemDoErro(erro) ?? t('pages.cadastro.erroTexto')}
        />
      ) : carregando ? (
        <div className="flex flex-col gap-2">
          {Array.from({ length: 6 }, (_, i) => (
            <Skeleton key={i} className="h-11" />
          ))}
        </div>
      ) : itens.length === 0 ? (
        <EmptyState
          icon={filtrando ? SearchX : Users}
          title={filtrando ? t('pages.cadastro.semResultadoTitulo') : vazioTitulo}
          description={filtrando ? t('pages.cadastro.semResultadoTexto') : vazioDescricao}
          action={filtrando ? undefined : acaoVazio}
        />
      ) : (
        <div className="overflow-x-auto rounded-lg border border-border">
          <Table>
            <TableHeader>
              <TableRow>
                {colunas.map((c) => (
                  <TableHead key={c.chave} className={c.ocultarEstreito ? 'hidden md:table-cell' : undefined}>
                    {c.rotulo}
                  </TableHead>
                ))}
              </TableRow>
            </TableHeader>
            <TableBody>
              {itens.map((item) => (
                <TableRow
                  key={chaveDoItem(item)}
                  tabIndex={0}
                  aria-label={rotuloDaLinha(item)}
                  onClick={() => aoAbrir(item)}
                  onKeyDown={(e) => {
                    if (e.key === 'Enter' || e.key === ' ') {
                      e.preventDefault()
                      aoAbrir(item)
                    }
                  }}
                  className={cn('cursor-pointer focus-visible:bg-muted focus-visible:outline-none')}
                >
                  {linha(item)}
                </TableRow>
              ))}
            </TableBody>
          </Table>
        </div>
      )}

      {!erro && total > 0 ? (
        <div className="flex items-center justify-end gap-2">
          <span className="text-callout tabular-nums text-muted-foreground">
            {t('pages.cadastro.faixa', {
              de: ((pagina - 1) * porPagina + 1).toLocaleString('pt-BR'),
              ate: Math.min(pagina * porPagina, total).toLocaleString('pt-BR'),
              total: total.toLocaleString('pt-BR'),
            })}
          </span>
          <Button
            variant="outline"
            size="icon"
            disabled={pagina <= 1 || carregando}
            onClick={() => aoPaginar(pagina - 1)}
            aria-label={t('common.previous')}
          >
            <ChevronLeft className="size-4" />
          </Button>
          <Button
            variant="outline"
            size="icon"
            disabled={!temProxima || carregando}
            onClick={() => aoPaginar(pagina + 1)}
            aria-label={t('common.next')}
          >
            <ChevronRight className="size-4" />
          </Button>
        </div>
      ) : null}
    </div>
  )
}

function CampoBusca({
  inicial,
  aoBuscar,
  placeholder,
}: {
  inicial: string
  aoBuscar: (termo: string) => void
  placeholder: string
}) {
  const [texto, setTexto] = useState(inicial)
  const termo = useDebounce(texto, 400)

  useEffect(() => {
    // Só dispara quando o usuário muda o texto; o valor inicial já veio da URL.
    if (termo !== inicial) aoBuscar(termo)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [termo])

  return (
    <Input
      type="search"
      value={texto}
      onChange={(e) => setTexto(e.target.value)}
      placeholder={placeholder}
      aria-label={placeholder}
      className="max-w-sm"
    />
  )
}
