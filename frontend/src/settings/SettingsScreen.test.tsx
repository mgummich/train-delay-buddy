import { describe, it, expect, beforeEach } from 'vitest'
import { render, screen, fireEvent } from '@testing-library/react'
import { MemoryRouter } from 'react-router-dom'
import { ThemeProvider } from 'next-themes'
import { SettingsScreen } from './SettingsScreen'
import { useInstallStore } from '@/internal/store/installStore'
import '@/internal/i18n/index'

beforeEach(() => {
  useInstallStore.setState({
    installId: '',
    filters: { dbOnly: true, maxTransfers: null, safetyLevel: 'normal' },
  })
})

describe('SettingsScreen', () => {
  it('renders appearance, routing filter, and language sections', () => {
    render(
      <ThemeProvider attribute="class" defaultTheme="system">
        <MemoryRouter>
          <SettingsScreen />
        </MemoryRouter>
      </ThemeProvider>
    )
    expect(screen.getByTestId('settings-screen')).toBeTruthy()
    expect(screen.getByText('Darstellung')).toBeTruthy()
    expect(screen.getByText('Standard-Suchfilter')).toBeTruthy()
    expect(screen.getByText('Sprache')).toBeTruthy()
  })

  it('updates default transfer buffer and DB-only preference', () => {
    render(
      <ThemeProvider attribute="class" defaultTheme="system">
        <MemoryRouter>
          <SettingsScreen />
        </MemoryRouter>
      </ThemeProvider>
    )
    fireEvent.click(screen.getByRole('button', { name: /Vorsichtig/i }))
    expect(useInstallStore.getState().filters.safetyLevel).toBe('cautious')

    fireEvent.click(screen.getByRole('switch', { name: 'Nur DB-Züge' }))
    expect(useInstallStore.getState().filters.dbOnly).toBe(false)
  })
})
