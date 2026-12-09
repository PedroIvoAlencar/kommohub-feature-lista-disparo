import { useState, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { useMutation } from '@tanstack/react-query'

import { setIntegrationApp } from '@/api/gen/endpoints/integrations/integrations'
import type { IntegrationSlug } from '@/api/gen/model'
import { mensagemDoErro } from '@/api/erros'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { useToast } from '@/components/ui/toast'

/**
 * O que toda integração com "cada cliente cadastra o seu app" repete na aba
 * do app: os passos numerados e o formulário das credenciais. Cada plataforma
 * dá os nomes que ela usa ("App ID" no Mercado Livre, "client_id" na OLX).
 */

/**
 * Um passo do cadastro do app. O número é desenhado: `display: flex` no
 * `<li>` some com o marcador da lista.
 */
export function Passo({ n, texto, children }: { n: number; texto: string; children?: ReactNode }) {
  return (
    <li className="flex gap-3">
      <span
        aria-hidden
        className="flex h-6 w-6 shrink-0 items-center justify-center rounded-full bg-muted text-caption font-medium text-muted-foreground"
      >
        {n}
      </span>
      <div className="flex min-w-0 flex-1 flex-col gap-2">
        <p className="text-callout">{texto}</p>
        {children}
      </div>
    </li>
  )
}

export interface RotulosDoApp {
  id: string
  segredo: string
  /** O placeholder do segredo quando já há um gravado (com a dica). */
  segredoGravado?: string
  salvar: string
  salvo: string
  erro: string
}

export function FormularioDoApp({
  accountId,
  slug,
  clientId,
  podeEditar,
  onSalvo,
  rotulos,
  prefixo,
  numerico = false,
}: {
  accountId: string
  slug: IntegrationSlug
  clientId: string
  podeEditar: boolean
  onSalvo: () => void
  rotulos: RotulosDoApp
  /** Prefixo dos ids dos campos — os rótulos apontam para eles. */
  prefixo: string
  /** O id do app é só número (no Mercado Livre): o teclado do celular segue. */
  numerico?: boolean
}) {
  const { t } = useTranslation()
  const { toast } = useToast()
  const [id, setId] = useState(clientId)
  // O segredo nunca volta do servidor: o campo nasce vazio e só SUBSTITUI o
  // gravado quando preenchido.
  const [segredo, setSegredo] = useState('')

  const salvar = useMutation({
    mutationFn: () =>
      setIntegrationApp(accountId, slug, {
        client_id: id.trim(),
        ...(segredo.trim() ? { client_secret: segredo.trim() } : {}),
      }),
    onSuccess: () => {
      setSegredo('')
      onSalvo()
      toast({ title: rotulos.salvo, tone: 'success' })
    },
  })

  return (
    <form
      className="flex max-w-lg flex-col gap-3"
      onSubmit={(e) => {
        e.preventDefault()
        salvar.mutate()
      }}
    >
      <div className="flex flex-col gap-1.5">
        <Label htmlFor={`${prefixo}-id`}>{rotulos.id}</Label>
        <Input
          id={`${prefixo}-id`}
          value={id}
          onChange={(e) => setId(e.target.value)}
          disabled={!podeEditar}
          autoComplete="off"
          inputMode={numerico ? 'numeric' : undefined}
        />
      </div>
      <div className="flex flex-col gap-1.5">
        <Label htmlFor={`${prefixo}-secret`}>{rotulos.segredo}</Label>
        <Input
          id={`${prefixo}-secret`}
          type="password"
          autoComplete="off"
          value={segredo}
          onChange={(e) => setSegredo(e.target.value)}
          disabled={!podeEditar}
          placeholder={rotulos.segredoGravado}
        />
      </div>
      {salvar.isError ? (
        <p role="alert" className="text-callout text-destructive">
          {mensagemDoErro(salvar.error) ?? rotulos.erro}
        </p>
      ) : null}
      {podeEditar ? (
        <div>
          <Button type="submit" variant="outline" disabled={!id.trim() || salvar.isPending}>
            {salvar.isPending ? t('common.saving') : rotulos.salvar}
          </Button>
        </div>
      ) : null}
    </form>
  )
}
