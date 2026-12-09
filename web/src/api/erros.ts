import { ApiError } from '@/api/http'

/**
 * O endpoint existe no contrato mas o servidor ainda não o implementou.
 *
 * Enquanto a API e o painel são escritos em paralelo, isto acontece o tempo
 * todo — e é diferente de "deu erro": não há o que tentar de novo, nem o que
 * pedir para o operador fazer. A tela precisa dizer isso com todas as letras em
 * vez de mostrar o mesmo "algo deu errado" de uma falha real.
 */
export function naoImplementado(erro: unknown): boolean {
  return erro instanceof ApiError && erro.status === 501
}

/**
 * Política de retry das telas que consomem endpoints em construção.
 *
 * Igual à global (`src/lib/queryClient.ts`), menos o 501: insistir três vezes
 * num endpoint que o servidor declarou não ter só atrasa a mensagem certa.
 */
export function tentarSalvoNaoImplementado(
  contagem: number,
  erro: unknown,
): boolean {
  if (naoImplementado(erro)) return false
  if (erro instanceof ApiError && erro.status < 500) return false
  return contagem < 2
}

/**
 * Corpo padronizado de erro da API (`{error, code, details?}`), quando o erro é
 * um `ApiError` e o corpo é um objeto. Devolve `null` para qualquer outra coisa
 * — assim quem chama classifica pelo `code` sem repetir a checagem de forma.
 */
function corpoDeErro(erro: unknown): { code?: unknown; error?: unknown } | null {
  if (!(erro instanceof ApiError)) return null
  if (typeof erro.body !== 'object' || erro.body === null) return null
  return erro.body as { code?: unknown; error?: unknown }
}

/**
 * A conta não tem Kommo conectado (só WhatsApp): 409 com `kommo_not_connected`.
 *
 * É um estado **esperado**, não uma falha. As telas de CRM (leads, contatos)
 * respondem com um vazio explicativo e link para Configurações — nunca o "algo
 * deu errado" genérico. Mostrar o erro genérico aqui foi exatamente o bug que
 * tivemos em Conversas.
 */
export function kommoNaoConectado(erro: unknown): boolean {
  if (!(erro instanceof ApiError) || erro.status !== 409) return false
  return corpoDeErro(erro)?.code === 'kommo_not_connected'
}

/**
 * O CRM recusou o token (revogado/expirado) ou o dono do token perdeu a
 * permissão: 409 com `kommo_token_rejected` ou `kommo_sem_permissao`. A ação é
 * do usuário (reconectar/liberar acesso), então a tela orienta em vez do
 * genérico.
 */
export function kommoTokenRecusado(erro: unknown): boolean {
  if (!(erro instanceof ApiError) || erro.status !== 409) return false
  const code = corpoDeErro(erro)?.code
  return code === 'kommo_token_rejected' || code === 'kommo_sem_permissao'
}

/**
 * O Kommo não respondeu à busca ao vivo: 503 com `kommo_unavailable`.
 *
 * Diferente de não-conectado: aqui o caminho é tentar de novo em instantes, e é
 * por isso que a tela oferece o botão de retry em vez de mandar para as
 * Configurações.
 */
export function kommoIndisponivel(erro: unknown): boolean {
  if (!(erro instanceof ApiError) || erro.status !== 503) return false
  return corpoDeErro(erro)?.code === 'kommo_unavailable'
}

/**
 * Mensagem legível que o servidor mandou no corpo do erro, se houver.
 *
 * O contrato promete `error` como texto em português pronto para exibir; quando
 * ele existe, mostrá-lo é melhor que qualquer fallback do catálogo — é a
 * explicação específica daquela conta.
 */
export function mensagemDoErro(erro: unknown): string | undefined {
  const msg = corpoDeErro(erro)?.error
  return typeof msg === 'string' && msg.trim() !== '' ? msg : undefined
}
