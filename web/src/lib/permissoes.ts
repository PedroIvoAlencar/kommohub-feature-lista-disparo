import { useGetMyPermissions } from '@/api/gen/endpoints/auth/auth'
import { dados } from '@/api/unwrap'
import { useContaAtual } from '@/lib/use-conta-atual'

/**
 * Permissões que valem FORA de uma conta específica.
 *
 * Conectar uma conta nova é a primeira delas: não existe conta onde conferir
 * papel, então a permissão vem da organização. Super admin e quem administra ao
 * menos uma conta podem; operador do dia a dia e viewer, não.
 *
 * Isto só ESCONDE o controle — quem autoriza é o servidor, que recusa com 403.
 * Esconder botão nunca foi autorização; é só a metade que evita o usuário
 * descobrir o limite batendo nele (lacuna 24 da v1).
 */
export function usePodeConectarConta(): boolean {
  // O acesso é defensivo porque este hook roda no seletor de contas, que está
  // em toda tela: se a consulta ainda não existe, o certo é esconder o botão —
  // não derrubar o painel inteiro.
  const consulta = useGetMyPermissions()
  const perms = dados(consulta?.data)
  if (!perms) {
    // Enquanto não sabemos, esconde. Mostrar e sumir depois é pior do que
    // aparecer um instante mais tarde.
    return false
  }
  return perms.is_super_admin || (perms.org_permissions ?? []).includes('account:create')
}

/**
 * Importar planilha de leads (`lead:import`): admin e operador da conta atual.
 * Quem só lê não vê o botão — e o servidor recusaria com 403 do mesmo jeito.
 */
export function usePodeImportarLeads(): boolean {
  return usePodeEditarLeads()
}

/**
 * Cadastrar e editar leads e contatos: a mesma regra de importar — quem
 * escreve na conta. Quem só lê vê o cadastro, sem salvar.
 */
export function usePodeEditarLeads(): boolean {
  const conta = useContaAtual()
  return conta?.role === 'admin' || conta?.role === 'operator'
}

/**
 * Ajustar o ritmo dos envios automáticos e retomar um número pausado: quem
 * escreve na conta. Quem só lê vê o ritmo e a fila, sem mexer.
 */
export function usePodeAjustarEnvios(): boolean {
  return usePodeEditarLeads()
}
