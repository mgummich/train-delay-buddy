import i18n from '@/internal/i18n'
import type { JourneySummary } from '@/internal/api/validation'

const APP_TITLE = 'VerspätungsBegleiter'

/** Requests browser notification permission when supported; returns whether permission is granted. */
export async function requestAlertPermission(): Promise<boolean> {
  if (typeof window === 'undefined' || !('Notification' in window)) return false
  if (Notification.permission === 'granted') return true
  if (Notification.permission === 'denied') return false
  try {
    const result = await Notification.requestPermission()
    return result === 'granted'
  } catch {
    return false
  }
}

export function isNotificationBlocked(): boolean {
  return (
    typeof window !== 'undefined' &&
    'Notification' in window &&
    Notification.permission === 'denied'
  )
}

/**
 * Evaluates live summary transitions to update the document title badge and, when
 * opted-in, fire a browser/service-worker notification for critical events.
 */
export function evaluateJourneyAlerts(
  prev: JourneySummary | undefined,
  next: JourneySummary,
  alertsEnabled: boolean
): { title: string; body: string } | null {
  if (typeof document !== 'undefined') {
    document.title =
      next.status === 'critical' || next.status === 'failed' ? `⚠ ${APP_TITLE}` : APP_TITLE
  }

  if (!alertsEnabled || !prev) return null

  let payload: { title: string; body: string } | null = null

  if (prev.status !== 'failed' && next.status === 'failed') {
    payload = {
      title: i18n.t('alerts.failedTitle'),
      body: i18n.t('alerts.failedBody'),
    }
  } else if (prev.status === 'ok' && (next.status === 'critical' || next.criticalTransfer)) {
    payload = {
      title: i18n.t('alerts.criticalTitle'),
      body: i18n.t('alerts.criticalBody'),
    }
  } else if (
    prev.nextStep?.platform &&
    next.nextStep?.platform &&
    prev.nextStep.stationId === next.nextStep.stationId &&
    prev.nextStep.platform !== next.nextStep.platform
  ) {
    payload = {
      title: i18n.t('alerts.platformTitle', { station: next.nextStep.stationName }),
      body: i18n.t('alerts.platformBody', {
        platform: next.nextStep.platform,
        prev: prev.nextStep.platform,
      }),
    }
  } else if (!prev.alternativeAvailable && next.alternativeAvailable) {
    payload = {
      title: i18n.t('alerts.alternativeTitle'),
      body: i18n.t('alerts.alternativeBody'),
    }
  }

  if (payload) {
    dispatchBrowserNotification(payload.title, payload.body)
  }
  return payload
}

function dispatchBrowserNotification(title: string, body: string): void {
  if (typeof window === 'undefined' || !('Notification' in window)) return
  if (Notification.permission !== 'granted') return

  if ('serviceWorker' in navigator && typeof navigator.serviceWorker?.ready === 'object') {
    void navigator.serviceWorker.ready
      .then((reg) => reg.showNotification(title, { body, tag: 'vb-live-alert' }))
      .catch(() => {
        try {
          new Notification(title, { body, tag: 'vb-live-alert' })
        } catch {
          // Ignore environments where direct Notification constructor is disallowed
        }
      })
    return
  }

  try {
    new Notification(title, { body, tag: 'vb-live-alert' })
  } catch {
    // Ignore unsupported constructors on mobile webviews without SW registration
  }
}
