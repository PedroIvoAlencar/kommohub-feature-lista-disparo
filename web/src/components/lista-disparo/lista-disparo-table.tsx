import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Search, Pencil, Trash2 } from 'lucide-react'
import { Input } from '@/components/ui/input'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { Switch } from '@/components/ui/switch'
import { Card } from '@/components/ui/card'
import { Tabs, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { SkeletonTable } from '@/components/ui/skeleton'
import { EmptyState } from '@/components/ui/empty-state'
import { dados } from '@/api/unwrap'
import type { ListaDeDisparoItem } from '@/api/gen/model'
import { useListaDeDisparo, useMarcarVerificado, useMarcarDisparado, useApagarListaDeDisparo } from './use-lista-disparo'
import { ItemSheet } from './item-sheet'

// Recebe as props de navegação da rota pra não depender de hooks internos
import { useNavigate } from '@tanstack/react-router'
import { listaDisparoRoute } from '@/routes/lista-disparo'

export function ListaDeDisparoTable({ accountId }: { accountId: string | null }) {
  const { t } = useTranslation()
  const search = listaDisparoRoute.useSearch()
  const navigate = useNavigate({ from: listaDisparoRoute.fullPath })

  const [busca, setBusca] = useState(search.q ?? '')

  const query = useListaDeDisparo(accountId, search)
  const items = dados(query.data)?.items ?? []

  const { mutate: toggleVerificado } = useMarcarVerificado(accountId)
  const { mutate: toggleDisparado } = useMarcarDisparado(accountId)
  const { mutate: excluir } = useApagarListaDeDisparo(accountId)

  const [itemAberto, setItemAberto] = useState<ListaDeDisparoItem | null>(null)

  return (
    <div className="flex flex-col gap-6">
      <div className="flex flex-col sm:flex-row gap-4 items-center justify-between">
        <Tabs
          value={search.aba}
          onValueChange={(aba) => void navigate({ search: (prev: any) => ({ ...prev, aba }), replace: true })}
        >
          <TabsList>
            <TabsTrigger value="lista">{t('pages.listaDisparo.abaLista', 'Lista')}</TabsTrigger>
            <TabsTrigger value="observacao">{t('pages.listaDisparo.abaObs', 'Observações')}</TabsTrigger>
          </TabsList>
        </Tabs>

        <div className="flex items-center gap-2 w-full sm:w-auto">
          <div className="relative w-full sm:w-64">
            <Search className="absolute left-2.5 top-2.5 size-4 text-muted-foreground" />
            <Input
              value={busca}
              onChange={(e) => setBusca(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === 'Enter') {
                  void navigate({ search: (prev: any) => ({ ...prev, q: busca || undefined }), replace: true })
                }
              }}
              placeholder={t('common.search', 'Buscar...')}
              className="pl-9"
            />
          </div>
          <Select
            value={search.filtro}
            onValueChange={(f) => void navigate({ search: (prev: any) => ({ ...prev, filtro: f }), replace: true })}
          >
            <SelectTrigger className="w-[180px]">
              <SelectValue placeholder="Filtro" />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="todos">{t('pages.listaDisparo.filtroTodos', 'Todos')}</SelectItem>
              <SelectItem value="nao_disparados">{t('pages.listaDisparo.filtroNaoDisp', 'Não disparados')}</SelectItem>
              <SelectItem value="disparados">{t('pages.listaDisparo.filtroDisp', 'Disparados')}</SelectItem>
              <SelectItem value="nao_verificados">{t('pages.listaDisparo.filtroNaoVer', 'Não verificados')}</SelectItem>
              <SelectItem value="verificados">{t('pages.listaDisparo.filtroVer', 'Verificados')}</SelectItem>
            </SelectContent>
          </Select>
        </div>
      </div>

      <Card>
        {query.isPending && accountId !== null ? (
          <div className="p-4"><SkeletonTable rows={6} /></div>
        ) : items.length === 0 ? (
          <div className="p-8">
            <EmptyState
              title={t('pages.listaDisparo.emptyTitle', 'Nenhuma loja encontrada')}
              description={t('pages.listaDisparo.emptyBody', 'Adicione uma loja para começar.')}
            />
          </div>
        ) : (
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead className="w-[50px]">V</TableHead>
                <TableHead className="w-[50px]">D</TableHead>
                <TableHead>{t('pages.listaDisparo.colLoja', 'Loja')}</TableHead>
                <TableHead>Instagram</TableHead>
                <TableHead>{t('pages.listaDisparo.colObs', 'Observação')}</TableHead>
                <TableHead className="text-right"></TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {items.map((item) => (
                <TableRow key={item.id}>
                  <TableCell>
                    <Switch checked={item.verificado} onCheckedChange={(c) => toggleVerificado({ id: item.id, verificado: c })} title="Verificado" />
                  </TableCell>
                  <TableCell>
                    <Switch checked={item.disparado} onCheckedChange={(c) => toggleDisparado({ id: item.id, disparado: c })} title="Disparado" />
                  </TableCell>
                  <TableCell>
                    <div className="font-medium">{item.nome || item.numero}</div>
                    {item.nome && <div className="text-xs text-muted-foreground">{item.numero}</div>}
                  </TableCell>
                  <TableCell className="text-muted-foreground">{item.instagram || '—'}</TableCell>
                  <TableCell className="text-muted-foreground truncate max-w-[200px]">{item.observacao || '—'}</TableCell>
                  <TableCell className="text-right">
                    <div className="flex justify-end gap-2">
                      <button onClick={() => setItemAberto(item)} className="text-muted-foreground hover:text-foreground">
                        <Pencil className="size-4" />
                      </button>
                      <button onClick={() => { if (confirm('Apagar?')) excluir(item.id) }} className="text-muted-foreground hover:text-destructive">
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

      <ItemSheet item={itemAberto} accountId={accountId} open={itemAberto !== null} onOpenChange={(o) => !o && setItemAberto(null)} />
    </div>
  )
}