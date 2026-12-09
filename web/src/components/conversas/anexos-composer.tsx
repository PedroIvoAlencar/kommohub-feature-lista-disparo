import { FileText, Film, Paperclip, X } from 'lucide-react'
import { useCallback, useRef } from 'react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import { aceitosNoCanal, tamanhoLegivel } from '@/lib/anexos'

/**
 * O clipe da caixa de resposta. O `<input>` fica escondido e o botão o abre:
 * o seletor nativo do sistema é o que a equipe já conhece, e no celular ele
 * oferece câmera e galeria sem nada a mais.
 */
export function BotaoAnexar({
  instagram,
  desabilitado,
  onEscolher,
}: {
  instagram: boolean
  desabilitado: boolean
  onEscolher: (arquivos: File[]) => void
}) {
  const { t } = useTranslation()
  const entrada = useRef<HTMLInputElement>(null)
  return (
    <>
      <input
        ref={entrada}
        type="file"
        multiple
        accept={aceitosNoCanal(instagram)}
        className="sr-only"
        tabIndex={-1}
        aria-hidden
        data-testid="entrada-de-anexos"
        onChange={(e) => {
          onEscolher(Array.from(e.target.files ?? []))
          // Sem zerar, escolher o mesmo arquivo de novo não dispara nada.
          e.target.value = ''
        }}
      />
      <Button
        size="icon"
        variant="outline"
        disabled={desabilitado}
        onClick={() => entrada.current?.click()}
        aria-label={t('pages.conversas.anexar')}
        title={t('pages.conversas.anexar')}
      >
        <Paperclip aria-hidden />
      </Button>
    </>
  )
}

/** As fichas dos arquivos escolhidos, acima da caixa de texto. */
export function FichasDeAnexos({
  anexos,
  desabilitado,
  onRemover,
}: {
  anexos: File[]
  desabilitado: boolean
  onRemover: (indice: number) => void
}) {
  if (anexos.length === 0) return null
  return (
    <ul className="mb-2 flex flex-wrap gap-2" aria-label="Anexos">
      {anexos.map((arquivo, i) => (
        <FichaDeAnexo
          key={`${arquivo.name}-${arquivo.size}-${i}`}
          arquivo={arquivo}
          desabilitado={desabilitado}
          onRemover={() => onRemover(i)}
        />
      ))}
    </ul>
  )
}

function FichaDeAnexo({
  arquivo,
  desabilitado,
  onRemover,
}: {
  arquivo: File
  desabilitado: boolean
  onRemover: () => void
}) {
  const { t } = useTranslation()
  return (
    <li className="flex max-w-60 items-center gap-2 rounded-md border border-border bg-muted/40 py-1 pl-1 pr-1.5">
      {arquivo.type.startsWith('image/') ? (
        <MiniaturaDaImagem arquivo={arquivo} />
      ) : (
        <span className="flex size-9 shrink-0 items-center justify-center rounded bg-muted text-muted-foreground">
          {arquivo.type.startsWith('video/') ? <Film className="size-4" aria-hidden /> : <FileText className="size-4" aria-hidden />}
        </span>
      )}
      <span className="flex min-w-0 flex-col">
        <span className="truncate text-callout" title={arquivo.name}>
          {arquivo.name}
        </span>
        <span className="text-caption text-muted-foreground">{tamanhoLegivel(arquivo.size)}</span>
      </span>
      <Button
        size="icon"
        variant="ghost"
        className="size-7 shrink-0"
        disabled={desabilitado}
        onClick={onRemover}
        aria-label={t('pages.conversas.anexoRemover', { nome: arquivo.name })}
      >
        <X className="size-4" aria-hidden />
      </Button>
    </li>
  )
}

/**
 * A prévia da imagem sai de um endereço local do navegador, que precisa ser
 * devolvido quando a ficha sai da tela — senão cada foto escolhida fica presa
 * na memória da aba. O ref cria e devolve o endereço junto com o elemento.
 */
function MiniaturaDaImagem({ arquivo }: { arquivo: File }) {
  const prender = useCallback(
    (img: HTMLImageElement | null) => {
      if (!img || typeof URL.createObjectURL !== 'function') return
      const endereco = URL.createObjectURL(arquivo)
      img.src = endereco
      return () => URL.revokeObjectURL(endereco)
    },
    [arquivo],
  )
  return <img ref={prender} alt="" className="size-9 shrink-0 rounded bg-muted object-cover" />
}
