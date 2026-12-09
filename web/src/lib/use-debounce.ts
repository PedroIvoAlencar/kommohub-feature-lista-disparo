import { useEffect, useState } from 'react'

/**
 * Atrasa um valor até ele parar de mudar por `atrasoMs`.
 *
 * Existe por um motivo concreto: a busca de leads e contatos vai ao Kommo ao
 * vivo, e o Kommo tem limite de requisições por conta. Sem o debounce, cada
 * tecla dispararia uma chamada ao CRM — e um nome de dez letras viraria dez
 * requisições, das quais só a última interessa.
 */
export function useDebounce<T>(valor: T, atrasoMs = 400): T {
  const [atrasado, setAtrasado] = useState(valor)

  useEffect(() => {
    const id = setTimeout(() => setAtrasado(valor), atrasoMs)
    return () => clearTimeout(id)
  }, [valor, atrasoMs])

  return atrasado
}
