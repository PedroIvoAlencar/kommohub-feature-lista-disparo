import type { LucideIcon } from 'lucide-react'
import {
  Bell,
  Briefcase,
  Clock,
  FileText,
  LayoutGrid,
  List,
  MessageSquare,
  Plug,
  Settings,
  Sparkles,
  Target,
  Users,
  UserSearch,
  Workflow,
} from 'lucide-react'

import type { ptBR } from '@/i18n/pt-BR'

/**
 * Navegação real do v1, extraída do bundle `panel-layout.js` (arrays `d` e `h`).
 * Mesmos rótulos, mesma ordem, mesmos caminhos — a migração não pode mover o
 * menu de lugar debaixo de quem já usa o produto.
 *
 * A única diferença: aqui o rótulo é chave de i18n, não string cravada.
 */

export interface NavItem {
  key: string
  to: string
  /** Chave em `nav.*` do catálogo pt-BR. */
  labelKey: keyof typeof ptBR.nav
  icon: LucideIcon
  /** Contador opcional (notificações não lidas, conversas em handoff). */
  badge?: 'notificacoes' | 'conversas'
}

/** Grupo GERAL — não depende da conta selecionada. */
export const GENERAL_NAV: readonly NavItem[] = [
  {
    key: 'dashboard',
    to: '/dashboard',
    labelKey: 'dashboard',
    icon: LayoutGrid,
  },
  { key: 'contas', to: '/contas', labelKey: 'contas', icon: Briefcase },
] as const

/** Grupo "Conta · {nome}" — tudo escopado na conta atual. */
export const ACCOUNT_NAV: readonly NavItem[] = [
  { key: 'funis', to: '/funis', labelKey: 'funis', icon: Target },
  { key: 'campos', to: '/campos', labelKey: 'campos', icon: List },
  { key: 'leads', to: '/leads', labelKey: 'leads', icon: UserSearch },
  { key: 'contatos', to: '/contatos', labelKey: 'contatos', icon: Users },
  { key: 'automacoes', to: '/automacoes', labelKey: 'automacoes', icon: Workflow },
  { key: 'agente', to: '/agente', labelKey: 'agente', icon: Sparkles },
  { key: 'followups', to: '/followups', labelKey: 'followups', icon: Clock },
  {
    key: 'conversas',
    to: '/conversas',
    labelKey: 'conversas',
    icon: MessageSquare,
    badge: 'conversas',
  },
  { key: 'resumos', to: '/resumos', labelKey: 'resumos', icon: FileText },
  {
    key: 'notificacoes',
    to: '/notificacoes',
    labelKey: 'notificacoes',
    icon: Bell,
    badge: 'notificacoes',
  },
  { key: 'integracoes', to: '/integracoes', labelKey: 'integracoes', icon: Plug },
  {
    key: 'configuracoes',
    to: '/configuracoes',
    labelKey: 'configuracoes',
    icon: Settings,
  },
] as const

/** Título da tela para o breadcrumb — porte do mapa `x` do chunk 871. */
export const BREADCRUMB_KEYS: Record<string, keyof typeof ptBR.nav> = {
  '/dashboard': 'dashboard',
  '/contas': 'contas',
  '/contas/conectar': 'conectar',
  '/funis': 'funis',
  '/campos': 'campos',
  '/leads': 'leads',
  '/contatos': 'contatos',
  '/automacoes': 'automacoes',
  '/agente': 'agente',
  '/followups': 'followups',
  '/conversas': 'conversas',
  '/resumos': 'resumos',
  '/notificacoes': 'notificacoes',
  '/configuracoes': 'configuracoes',
  '/integracoes': 'integracoes',
  '/importacoes': 'importacoes',
}

/**
 * Rótulo do breadcrumb de um caminho. Rotas com id (`/importacoes/<id>`) usam
 * o da tela-mãe: o id não diz nada a quem lê.
 */
export function chaveDoBreadcrumb(pathname: string): keyof typeof ptBR.nav | undefined {
  return BREADCRUMB_KEYS[pathname] ?? BREADCRUMB_KEYS[`/${pathname.split('/')[1] ?? ''}`]
}

/** As duas telas do grupo GERAL mostram "Geral" no breadcrumb, não a conta. */
export const GENERAL_PATHS = new Set([
  '/dashboard',
  '/contas',
  '/contas/conectar',
])
