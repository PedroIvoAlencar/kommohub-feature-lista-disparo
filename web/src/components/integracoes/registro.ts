import type { ComponentType } from 'react'

import type { IntegrationSlug } from '@/api/gen/model'
import { SecaoHermes } from '@/components/integracoes/hermes'
import { SecaoMaquinaDeVendas } from '@/components/integracoes/maquina-de-vendas'
import { SecaoMercadoLivre } from '@/components/integracoes/mercado-livre'
import { SecaoOLX } from '@/components/integracoes/olx'
import type { AbaDaIntegracao, FiltrosDoPainel } from '@/routes/search'

/** O que a tela de detalhe de toda integração recebe. */
export interface PropsDoDetalhe {
  accountId: string
  /** A volta da autorização na plataforma, lida da URL. */
  volta?: { conectado?: boolean; erro?: string }
  /** A aba aberta, da URL. Vazia, a integração escolhe pelo próprio estado. */
  aba?: AbaDaIntegracao
  onAba: (aba: AbaDaIntegracao) => void
  /** Os filtros do painel, da URL. Só quem mede o funil usa. */
  filtros?: FiltrosDoPainel
  onFiltros?: (filtros: FiltrosDoPainel) => void
}

/**
 * A tela de cada integração, que abre no modal da página. Uma integração nova
 * entra aqui: o catálogo e a página não mudam. O tipo obriga a ter tela para
 * cada slug do contrato.
 */
export const DETALHES: Record<IntegrationSlug, ComponentType<PropsDoDetalhe>> = {
  hermes: SecaoHermes,
  maquinadevendas: SecaoMaquinaDeVendas,
  mercadolivre: SecaoMercadoLivre,
  olx: SecaoOLX,
}

/** O painel da Máquina precisa de largura para o funil; o resto é formulário. */
export const LARGURA_DO_MODAL: Partial<Record<IntegrationSlug, string>> = {
  maquinadevendas: 'max-w-4xl',
}
