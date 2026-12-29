import { describe, it, expect, vi } from 'vitest'
import { render, screen, fireEvent } from '@testing-library/react'
import { FilterSheet } from './index'
import { useInstallStore } from '@/internal/store/installStore'
import '@/internal/i18n/index'

beforeEach(() => {
  useInstallStore.setState({
    installId: '',
    filters: { dbOnly: true, maxTransfers: null, safetyLevel: 'normal' },
  })
})

describe('FilterSheet', () => {
  it('renders nothing when closed', () => {
    render(<FilterSheet open={false} onClose={vi.fn()} resultCount={3} />)
    expect(screen.queryByText('Filter')).toBeNull()
  })

  it('shows all 4 filter blocks when open', () => {
    render(<FilterSheet open={true} onClose={vi.fn()} resultCount={3} />)
    expect(screen.getByText('Nur frühere Ankünfte')).toBeTruthy()
    expect(screen.getByText('Verkehrsmittel')).toBeTruthy()
    expect(screen.getByText('Maximale Umstiege')).toBeTruthy()
    expect(screen.getByText('Puffer beim Umstieg')).toBeTruthy()
  })

  it('shows result count on apply button', () => {
    render(<FilterSheet open={true} onClose={vi.fn()} resultCount={5} />)
    expect(screen.getByText('5 Verbindungen anzeigen')).toBeTruthy()
  })

  it('shows no-results message when count is 0', () => {
    render(<FilterSheet open={true} onClose={vi.fn()} resultCount={0} />)
    expect(screen.getByText('Keine Treffer — Suche anpassen')).toBeTruthy()
  })

  it('Nur DB toggle is functional (V1)', () => {
    render(<FilterSheet open={true} onClose={vi.fn()} resultCount={3} />)
    const dbToggle = screen.getByLabelText('Nur DB-Züge')
    expect(dbToggle).not.toBeDisabled()
  })

  it('updates Maximale Umstiege, Puffer, and resets to defaults', () => {
    render(<FilterSheet open={true} onClose={vi.fn()} resultCount={3} />)
    fireEvent.click(screen.getByRole('button', { name: '1' }))
    expect(useInstallStore.getState().filters.maxTransfers).toBe(1)

    fireEvent.click(screen.getByRole('button', { name: 'Vorsichtig' }))
    expect(useInstallStore.getState().filters.safetyLevel).toBe('cautious')

    fireEvent.click(screen.getByRole('button', { name: 'Zurücksetzen' }))
    expect(useInstallStore.getState().filters).toEqual({
      dbOnly: true,
      maxTransfers: null,
      safetyLevel: 'normal',
    })
  })
})
