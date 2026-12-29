import { describe, it, expect, vi, beforeEach } from 'vitest'
import { evaluateJourneyAlerts } from './notifications'
import { buildSummary } from '@/internal/test/factories'
import type { JourneySummary } from '@/internal/api/validation'
import '@/internal/i18n/index'

describe('evaluateJourneyAlerts', () => {
  beforeEach(() => {
    document.title = 'VerspätungsBegleiter'
  })

  it('updates document title warning indicator when status becomes critical or failed', () => {
    const prev = buildSummary({ status: 'ok' }) as JourneySummary
    const critical = buildSummary({ status: 'critical' }) as JourneySummary

    const alert = evaluateJourneyAlerts(prev, critical, true)
    expect(document.title).toBe('⚠ VerspätungsBegleiter')
    expect(alert?.title).toBe('Umstieg kritisch')

    const okAgain = buildSummary({ status: 'ok' }) as JourneySummary
    evaluateJourneyAlerts(critical, okAgain, true)
    expect(document.title).toBe('VerspätungsBegleiter')
  })

  it('alerts when a platform changes on the active nextStep', () => {
    const prev = buildSummary({
      status: 'ok',
      nextStep: {
        type: 'transfer',
        stationId: '8000152',
        stationName: 'Hannover Hbf',
        trainNumber: 'ICE 555',
        platform: '7',
        departureTime: '2026-06-11T15:30:00Z',
        bufferMinutes: 9,
      },
    }) as JourneySummary
    const next = buildSummary({
      status: 'ok',
      nextStep: {
        ...prev.nextStep!,
        platform: '12',
      },
    }) as JourneySummary

    const alert = evaluateJourneyAlerts(prev, next, true)
    expect(alert?.title).toContain('Hannover Hbf')
    expect(alert?.body).toContain('12')
  })

  it('alerts when a faster alternative becomes available', () => {
    const prev = buildSummary({ status: 'ok', alternativeAvailable: false }) as JourneySummary
    const next = buildSummary({ status: 'ok', alternativeAvailable: true }) as JourneySummary

    const alert = evaluateJourneyAlerts(prev, next, true)
    expect(alert?.title).toBe('Schnellere Verbindung verfügbar')
  })

  it('suppresses notification payloads when alertsEnabled is false', () => {
    const prev = buildSummary({ status: 'ok' }) as JourneySummary
    const failed = buildSummary({ status: 'failed' }) as JourneySummary

    const alert = evaluateJourneyAlerts(prev, failed, false)
    expect(alert).toBeNull()
    // Document title badge still updates for passive tab visibility
    expect(document.title).toBe('⚠ VerspätungsBegleiter')
    vi.restoreAllMocks()
  })
})
