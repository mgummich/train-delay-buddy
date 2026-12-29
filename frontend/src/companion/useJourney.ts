import { useQuery, useQueryClient } from '@tanstack/react-query'
import { apiClient, apiError } from '@/internal/api/client'
import { queryKeys } from '@/internal/lib/queryClient'
import { saveJourney } from '@/internal/offline/indexeddb'
import { evaluateJourneyAlerts } from '@/companion/notifications'
import { useInstallStore } from '@/internal/store/installStore'
import { useJourneyStore } from '@/internal/store/journeyStore'
import { journeySummarySchema, safeParse, type JourneySummary } from '@/internal/api/validation'

type NetworkInformation = { saveData?: boolean; effectiveType?: string }

// 90s on saveData, 10s when critical or buffer < 5 min, 30s otherwise
function getRefetchInterval(
  status: string | undefined,
  minBuffer: number | undefined | null
): number | false {
  const nav = navigator as Navigator & { connection?: NetworkInformation }
  if (nav.connection?.saveData) return 90_000
  if (status === 'critical' || (minBuffer !== undefined && minBuffer !== null && minBuffer < 5))
    return 10_000
  return 30_000
}

// Returns null on 304 (no new data), throws on error, returns { data, newEtag } on 200.
async function fetchSummary(journeyId: string, etag: string | null) {
  const headers: Record<string, string> = {}
  if (etag) headers['If-None-Match'] = etag

  const { data, response, error } = await apiClient.GET('/journeys/{id}/summary', {
    params: { path: { id: journeyId } },
    headers,
  })

  if (!response.ok && response.status !== 304) throw apiError(response, error)

  if (response.status === 304) return null

  return { data: data!, newEtag: response.headers.get('ETag') }
}

/**
 * Polls the journey summary with ETag-conditional requests and adaptive refetch interval.
 * Invalidates the full journey query (legs & stops) whenever a new ETag arrives so
 * CompanionScreen timeline platforms/delays update live, and triggers opt-in disruption alerts.
 */
export function useJourney(journeyId: string, currentEtag?: string | null) {
  const { setStatus, setEtag } = useJourneyStore()
  const qc = useQueryClient()

  return useQuery({
    queryKey: queryKeys.journeySummary(journeyId),
    queryFn: async (): Promise<JourneySummary> => {
      const prevEtag = currentEtag ?? useJourneyStore.getState().etag
      const prevSummary = qc.getQueryData<JourneySummary>(queryKeys.journeySummary(journeyId))
      const result = await fetchSummary(journeyId, prevEtag)

      if (!result) {
        if (prevSummary) {
          // A 304 confirms backend reachability and current data validity; refresh dataFetchedAt
          // so steady on-time journeys do not trigger false "no network" staleness warnings.
          return { ...prevSummary, dataFetchedAt: new Date().toISOString() }
        }
        // Stale ETag caused a 304 against an empty cache — clear it so the
        // next poll sends no conditional header and gets a fresh 200.
        useJourneyStore.setState({ etag: null })
        throw new Error('304 with no prior cache — will retry')
      }

      const { data, newEtag } = result
      const parsed = safeParse(journeySummarySchema, data)

      setStatus(parsed.status, parsed.alternativeAvailable)
      if (newEtag) setEtag(newEtag)

      // Refresh full legs/stops timeline whenever the backend version advances past an earlier snapshot.
      if (prevEtag && newEtag && prevEtag !== newEtag) {
        void qc.invalidateQueries({ queryKey: queryKeys.journeyFull(journeyId) })
      }

      evaluateJourneyAlerts(prevSummary, parsed, useInstallStore.getState().alertsEnabled)

      void saveJourney({
        journeyId,
        etag: newEtag,
        summary: data,
        savedAt: new Date().toISOString(),
      })

      return parsed
    },
    refetchInterval: (query) => {
      const d = query.state.data
      return getRefetchInterval(d?.status, d?.minTransferBufferMinutes)
    },
    refetchIntervalInBackground: false,
    staleTime: 0,
    gcTime: 5 * 60_000,
  })
}
