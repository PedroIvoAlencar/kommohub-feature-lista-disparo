/**
 * Telefone como a pessoa lê: "(31) 98888-7777" para os números brasileiros
 * que o servidor guarda (55 + DDD + número); os demais com o "+" na frente. É
 * só exibição — quem normaliza e valida é o servidor.
 */
export function formatarTelefone(digitos: string): string {
  const d = digitos.replace(/\D/g, '')
  if (d.startsWith('55') && (d.length === 12 || d.length === 13)) {
    const ddd = d.slice(2, 4)
    const n = d.slice(4)
    const corte = n.length === 9 ? 5 : 4
    return `(${ddd}) ${n.slice(0, corte)}-${n.slice(corte)}`
  }
  return d ? `+${d}` : ''
}
