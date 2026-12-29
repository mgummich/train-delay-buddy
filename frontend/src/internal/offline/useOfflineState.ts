import { loadJourney } from '@/internal/offline/indexeddb'
import { queryClient, queryKeys } from '@/internal/lib/queryClient'
import { useJourneyStore } from '@/internal/store/journeyStore'

/** Promise that resolves once IndexedDB has been read and Zustand + QueryClient hydrated. */
export function createOfflineStatePromise(): Promise<void> {
  return loadJourney().then((cached) => {
    if (cached) {
      useJourneyStore.getState().setJourney(cached.journeyId, cached.etag)
      if (cached.fullJourney && typeof cached.fullJourney === 'object') {
        queryClient.setQueryData(queryKeys.journeyFull(cached.journeyId), cached.fullJourney)
      }
      if (
        cached.summary &&
        typeof cached.summary === 'object' &&
        'eta' in (cached.summary as Record<string, unknown>)
      ) {
        queryClient.setQueryData(queryKeys.journeySummary(cached.journeyId), cached.summary)
      }
    }
  })
}
