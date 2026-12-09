/**
 * Estreitamento das respostas do orval.
 *
 * Há um descasamento entre o que o tipo gerado promete e o que o mutator
 * devolve. O orval tipa cada hook com a união de TODAS as respostas do
 * contrato — `{data: Account[], status: 200}` junto de `{data: Error, status:
 * 401}` e companhia. Mas o nosso `apiFetch` (src/api/http.ts) faz duas coisas:
 * lança `ApiError` em qualquer status fora do 2xx, e devolve o CORPO CRU, não o
 * envelope `{status, data}`. Então, em runtime, o componente recebe
 * `Account[]` direto — enquanto o compilador ainda enxerga o envelope.
 *
 * `dados()` reconcilia os dois. Aceita tanto o corpo cru (o que de fato chega)
 * quanto o envelope (o que o tipo diz), e devolve o corpo de sucesso nos dois
 * casos. Sem um lugar único para isso, cada tela repetiria a checagem — ou,
 * pior, resolveria com `as` no meio do JSX, que é onde um dia o shape muda e
 * ninguém percebe.
 */

/** Formato de envelope que o TIPO gerado promete. */
export interface RespostaComStatus {
  status: number
  data: unknown
}

function pareceEnvelope(v: unknown): v is RespostaComStatus {
  return (
    typeof v === 'object' &&
    v !== null &&
    !Array.isArray(v) &&
    'status' in v &&
    'data' in v &&
    typeof (v as { status: unknown }).status === 'number'
  )
}

/**
 * Corpo da resposta de sucesso, ou `undefined` enquanto ela não chegou.
 *
 * O tipo de retorno segue a promessa do orval (o `data` da variante 200), mas a
 * implementação lida com a realidade: se vier o corpo cru, devolve ele; se vier
 * o envelope, desembrulha; enquanto está pendente (`undefined`), devolve
 * `undefined`.
 */
export function dados<T extends RespostaComStatus>(
  resposta: T | undefined,
): Extract<T, { status: 200 } | { status: 201 } | { status: 202 }>['data'] | undefined {
  if (resposta === undefined || resposta === null) return undefined

  // Sucesso é qualquer 2xx com corpo: 200, e também 201/202 dos creates — sem
  // eles, `dados()` de um POST /accounts seria `never` e a tela não compilaria.
  type Sucesso = Extract<T, { status: 200 } | { status: 201 } | { status: 202 }>['data']

  // O caminho real: o apiFetch já entregou o corpo cru.
  if (!pareceEnvelope(resposta)) {
    return resposta as unknown as Sucesso
  }

  // O caminho que o tipo prevê: envelope. Só o 2xx tem corpo útil.
  if (resposta.status < 200 || resposta.status >= 300) return undefined
  return resposta.data as Sucesso
}
