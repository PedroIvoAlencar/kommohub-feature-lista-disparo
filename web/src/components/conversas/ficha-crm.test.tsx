import { QueryClientProvider } from '@tanstack/react-query'
import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { I18nextProvider } from 'react-i18next'
import { describe, expect, it } from 'vitest'

import type { LeadCardField } from '@/api/gen/model'
import { ToastProvider } from '@/components/ui/toast'
import i18n from '@/i18n'
import { queryClient } from '@/lib/queryClient'

import { CampoDaFicha } from './ficha-crm'

function campo(extra: Partial<LeadCardField>): LeadCardField {
  return {
    field_id: '33333333-3333-3333-3333-333333333333',
    name: 'Endereço',
    field_type: 'text',
    filled: true,
    filled_by: 'ai',
    ...extra,
  }
}

function arvore(c: LeadCardField) {
  return (
    <QueryClientProvider client={queryClient}>
      <I18nextProvider i18n={i18n}>
        <ToastProvider>
          <CampoDaFicha accountId="conta-1" conversaId="conversa-1" campo={c} onSalvo={() => {}} />
        </ToastProvider>
      </I18nextProvider>
    </QueryClientProvider>
  )
}

const caixa = () => screen.getByRole('textbox') as HTMLInputElement

describe('campo da ficha do CRM', () => {
  // A IA preenche a ficha no meio da conversa: o valor novo do servidor tem de
  // aparecer no campo aberto na tela, sem recarregar.
  it('acompanha o valor que chega do servidor', () => {
    const { rerender } = render(arvore(campo({ value: 'Rua A' })))
    expect(caixa().value).toBe('Rua A')

    rerender(arvore(campo({ value: 'Rua das Flores, 10' })))
    expect(caixa().value).toBe('Rua das Flores, 10')
  })

  // Uma nova leitura da conversa traz o mesmo valor num objeto novo. Isso não
  // pode apagar o que o operador está digitando.
  it('não apaga a edição quando o servidor repete o mesmo valor', async () => {
    const { rerender } = render(arvore(campo({ value: 'Rua A' })))
    await userEvent.clear(caixa())
    await userEvent.type(caixa(), 'Rua B')
    expect(screen.getByRole('button', { name: i18n.t('common.save') })).toBeTruthy()

    rerender(arvore(campo({ value: 'Rua A', filled_at: '2026-10-01T20:00:00Z' })))
    expect(caixa().value).toBe('Rua B')
  })
})
