import { describe, it, expect, vi } from 'vitest'
import { render, screen, fireEvent } from '@testing-library/react'
import { AlternativeCard } from './index'
import '@/internal/i18n/index'

const CARD_DATA = {
  journeyId: 'jrn_alt01234567890',
  timeGainMin: 18,
  eta: '2026-06-11T17:24:00Z',
  transfers: 2,
  minBuffer: 3,
  badges: ['riskant' as const, 'schnellste' as const],
  recommended: true,
}

describe('AlternativeCard', () => {
  it('renders time gain prominently', () => {
    render(<AlternativeCard {...CARD_DATA} onSelect={vi.fn()} />)
    expect(screen.getByText('+18 Min')).toBeTruthy()
  })

  it('shows arrival time and transfer count', () => {
    render(<AlternativeCard {...CARD_DATA} onSelect={vi.fn()} />)
    expect(screen.getByText(/19:24/)).toBeTruthy()
    expect(screen.getByText(/2 Umstiege/)).toBeTruthy()
  })

  it('shows Riskant badge', () => {
    render(<AlternativeCard {...CARD_DATA} onSelect={vi.fn()} />)
    expect(screen.getByText('Riskant')).toBeTruthy()
  })

  it('calls onSelect when tapped', () => {
    const onSelect = vi.fn()
    render(<AlternativeCard {...CARD_DATA} onSelect={onSelect} />)
    fireEvent.click(screen.getByRole('button'))
    expect(onSelect).toHaveBeenCalledWith(CARD_DATA.journeyId)
  })

  it('applies accent border when recommended', () => {
    const { container } = render(<AlternativeCard {...CARD_DATA} onSelect={vi.fn()} />)
    expect(container.querySelector('.border-accent')).toBeTruthy()
  })

  it('renders train chain, transfer station, and expandable stop details when legs are provided', () => {
    const legs = [
      {
        legId: 'l1',
        vehicleNumber: 'ICE 578',
        lineName: 'ICE 578',
        operator: 'DB',
        departureTimePlanned: '2026-06-11T14:12:00Z',
        departureTimeActual: null,
        arrivalTimePlanned: '2026-06-11T15:38:00Z',
        arrivalTimeActual: null,
        delayMinutes: 0,
        platformPlanned: '7',
        platformActual: '7',
        status: 'running' as const,
        isWalkingSegment: false,
        stops: [
          {
            stationId: '8000105',
            stationName: 'Frankfurt (Main) Hbf',
            arrivalTimePlanned: '2026-06-11T14:10:00Z',
            arrivalTimeActual: null,
            departureTimePlanned: '2026-06-11T14:12:00Z',
            departureTimeActual: null,
            delayMinutes: 0,
            platformPlanned: '7',
            platformActual: '7',
            transferBufferMinutes: null,
          },
          {
            stationId: '8000152',
            stationName: 'Hannover Hbf',
            arrivalTimePlanned: '2026-06-11T15:38:00Z',
            arrivalTimeActual: null,
            departureTimePlanned: null,
            departureTimeActual: null,
            delayMinutes: 0,
            platformPlanned: '9',
            platformActual: '9',
            transferBufferMinutes: 10,
          },
        ],
      },
      {
        legId: 'l2',
        vehicleNumber: 'IC 2020',
        lineName: 'IC 2020',
        operator: 'DB',
        departureTimePlanned: '2026-06-11T15:48:00Z',
        departureTimeActual: null,
        arrivalTimePlanned: '2026-06-11T17:24:00Z',
        arrivalTimeActual: null,
        delayMinutes: 0,
        platformPlanned: '12',
        platformActual: '12',
        status: 'planned' as const,
        isWalkingSegment: false,
        stops: [
          {
            stationId: '8000152',
            stationName: 'Hannover Hbf',
            arrivalTimePlanned: '2026-06-11T15:46:00Z',
            arrivalTimeActual: null,
            departureTimePlanned: '2026-06-11T15:48:00Z',
            departureTimeActual: null,
            delayMinutes: 0,
            platformPlanned: '12',
            platformActual: '12',
            transferBufferMinutes: null,
          },
          {
            stationId: '8002549',
            stationName: 'Hamburg Hbf',
            arrivalTimePlanned: '2026-06-11T17:24:00Z',
            arrivalTimeActual: null,
            departureTimePlanned: null,
            departureTimeActual: null,
            delayMinutes: 0,
            platformPlanned: '5',
            platformActual: '5',
            transferBufferMinutes: null,
          },
        ],
      },
    ]

    render(<AlternativeCard {...CARD_DATA} transfers={1} legs={legs} onSelect={vi.fn()} />)
    expect(screen.getByText('ICE 578 → IC 2020')).toBeTruthy()
    expect(screen.getByText(/Umstieg in Hannover Hbf/)).toBeTruthy()

    fireEvent.click(screen.getByRole('button', { name: /Verbindungsdetails/i }))
    expect(screen.getByTestId('alternative-route-details')).toBeTruthy()
    expect(screen.getByText(/Frankfurt \(Main\) Hbf/)).toBeTruthy()
  })

  it('renders recovery label when timeGainMin is non-positive', () => {
    render(<AlternativeCard {...CARD_DATA} timeGainMin={-5} onSelect={vi.fn()} />)
    expect(screen.getByText('Ersatzverbindung')).toBeTruthy()
  })
})
