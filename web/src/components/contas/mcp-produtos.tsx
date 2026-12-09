import { useMutation, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import {
  getGetSettingsQueryKey,
  setMcpProdutos,
  testMcpProdutos,
  useGetSettings,
} from '@/api/gen/endpoints/settings/settings'
import { tentarSalvoNaoImplementado } from '@/api/erros'
import { dados } from '@/api/unwrap'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card } from '@/components/ui/card'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Switch } from '@/components/ui/switch'
import { useToast } from '@/components/ui/toast'
import { CabecalhoDeSecao } from '@/components/ui/cabecalho-de-secao'

/**
 * Conexão do catálogo de produtos externo (servidor MCP) — a porta de entrada
 * da ferramenta buscar_produtos do agente. Mora na aba Produtos porque é lá
 * que quem cuida de catálogo procura; busca as configurações sozinha para
 * poder morar em qualquer página.
 */
export function SecaoMcpProdutos({ accountId }: { accountId: string | null }) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const { toast } = useToast()
  const [url, setUrl] = useState('')
  const [token, setToken] = useState('')
  const [teste, setTeste] = useState<{ ok: boolean; texto: string } | null>(null)

  const settingsQuery = useGetSettings(accountId ?? '', {
    query: { enabled: accountId !== null, retry: tentarSalvoNaoImplementado },
  })
  const settings = dados(settingsQuery.data)

  const salvar = useMutation({
    // URL em branco COM catálogo já conectado significa "não mexer no endereço";
    // desconectar é ação explícita do operador apagando e salvando — por isso a
    // URL só entra no corpo quando digitada, ou vazia quando havia conexão.
    mutationFn: () =>
      setMcpProdutos(accountId ?? '', {
        ...(url.trim() || settings?.mcp_produtos_configured
          ? { url: url.trim() }
          : {}),
        ...(token.trim() ? { token: token.trim() } : {}),
      }),
    onSuccess: (resp) => {
      void queryClient.invalidateQueries({ queryKey: getGetSettingsQueryKey(accountId ?? '') })
      const r = dados(resp)
      setUrl('')
      setToken('')
      setTeste(null)
      toast({
        title: r?.configured
          ? t('pages.configuracoes.saved')
          : t('pages.configuracoes.mcpDisconnected'),
        tone: 'success',
      })
    },
    onError: () => toast({ title: t('pages.configuracoes.saveError'), tone: 'destructive' }),
  })

  const alternarObrigatoria = useMutation({
    mutationFn: (ligada: boolean) =>
      setMcpProdutos(accountId ?? '', { consulta_obrigatoria: ligada }),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: getGetSettingsQueryKey(accountId ?? '') })
      toast({ title: t('pages.configuracoes.saved'), tone: 'success' })
    },
    onError: () => toast({ title: t('pages.configuracoes.saveError'), tone: 'destructive' }),
  })

  const testar = useMutation({
    mutationFn: () => testMcpProdutos(accountId ?? ''),
    onSuccess: (resp) => {
      const r = dados(resp)
      setTeste({
        ok: r?.ok ?? false,
        texto:
          r?.detail ?? (r?.ok ? t('pages.configuracoes.saved') : t('pages.configuracoes.testFail')),
      })
    },
    onError: () => setTeste({ ok: false, texto: t('pages.configuracoes.testFail') }),
  })

  return (
    <Card className="flex flex-col gap-4 p-5">
      <CabecalhoDeSecao titulo={t('pages.configuracoes.sectionMcp')}>
        {settings ? (
          <Badge tone={settings.mcp_produtos_configured ? 'success' : 'neutral'}>
            {settings.mcp_produtos_configured
              ? t('pages.configuracoes.mcpConnected', { url: settings.mcp_produtos_url ?? '' })
              : t('pages.configuracoes.mcpNotConfigured')}
          </Badge>
        ) : null}
      </CabecalhoDeSecao>

      <p className="text-callout text-muted-foreground">{t('pages.configuracoes.mcpIntro')}</p>

      <div className="flex flex-col gap-1.5">
        <Label htmlFor="mcp-url">{t('pages.configuracoes.mcpUrl')}</Label>
        <Input
          id="mcp-url"
          value={url}
          onChange={(e) => setUrl(e.target.value)}
          placeholder="https://…"
          autoComplete="off"
        />
        <p className="text-caption text-muted-foreground">{t('pages.configuracoes.mcpUrlHint')}</p>
      </div>

      <div className="flex flex-col gap-1.5">
        <Label htmlFor="mcp-token">{t('pages.configuracoes.mcpToken')}</Label>
        <Input
          id="mcp-token"
          type="password"
          value={token}
          onChange={(e) => setToken(e.target.value)}
          autoComplete="off"
        />
        <p className="text-caption text-muted-foreground">{t('pages.configuracoes.mcpTokenHint')}</p>
      </div>

      <div className="flex items-start justify-between gap-3 rounded-md border p-3">
        <div className="flex flex-col gap-0.5">
          <Label htmlFor="mcp-forcar">{t('pages.configuracoes.mcpForcar')}</Label>
          <p className="text-caption text-muted-foreground">
            {t('pages.configuracoes.mcpForcarHint')}
          </p>
        </div>
        <Switch
          id="mcp-forcar"
          checked={settings?.mcp_produtos_consulta_obrigatoria ?? true}
          disabled={!settings?.mcp_produtos_configured || alternarObrigatoria.isPending}
          onCheckedChange={(v) => alternarObrigatoria.mutate(v)}
        />
      </div>

      {teste ? (
        <p className={teste.ok ? 'text-callout text-success' : 'text-callout text-destructive'}>
          {teste.texto}
        </p>
      ) : null}

      <div className="flex flex-wrap gap-2">
        <Button disabled={salvar.isPending} onClick={() => salvar.mutate()}>
          {salvar.isPending ? t('common.saving') : t('common.save')}
        </Button>
        <Button
          variant="outline"
          disabled={testar.isPending || !settings?.mcp_produtos_configured}
          onClick={() => testar.mutate()}
        >
          {testar.isPending ? t('pages.configuracoes.testing') : t('pages.configuracoes.test')}
        </Button>
      </div>
    </Card>
  )
}
