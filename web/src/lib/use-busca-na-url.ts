import { useEffect, useRef, useState } from 'react'

/**
 * A busca única do painel: o que a pessoa digita fica em estado local e vai
 * para a URL com atraso e já aparado.
 *
 * Antes cada tela fazia de um jeito — e três delas gravavam o valor APARADO
 * na URL a cada tecla, o que engolia o espaço entre duas palavras enquanto a
 * pessoa digitava. Aqui o trim só acontece no valor publicado, nunca no que
 * está no campo.
 */
export function useBuscaNaUrl(
  valorNaUrl: string,
  publicar: (valor: string) => void,
  atrasoMs = 300,
): [string, (valor: string) => void] {
  const [texto, setTexto] = useState(valorNaUrl)

  // A ref guarda sempre o `publicar` mais recente sem entrar nas dependências
  // do debounce — senão cada render reiniciaria o timer. A escrita fica num
  // efeito porque mexer em ref durante o render viola as regras do compilador.
  const publicarRef = useRef(publicar)
  useEffect(() => {
    publicarRef.current = publicar
  })

  // Navegação externa (voltar do histórico, deep link) atualiza o campo.
  const urlAnterior = useRef(valorNaUrl)
  useEffect(() => {
    if (valorNaUrl !== urlAnterior.current) {
      urlAnterior.current = valorNaUrl
      setTexto(valorNaUrl)
    }
  }, [valorNaUrl])

  useEffect(() => {
    const aparado = texto.trim()
    if (aparado === valorNaUrl) return
    const timer = setTimeout(() => {
      urlAnterior.current = aparado
      publicarRef.current(aparado)
    }, atrasoMs)
    return () => clearTimeout(timer)
  }, [texto, valorNaUrl, atrasoMs])

  return [texto, setTexto]
}
