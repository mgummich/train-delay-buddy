import { useQuery, type QueryClient, type UseQueryOptions } from '@tanstack/react-query'
import { apiClient, apiError } from '@/api/client'
import { queryKeys } from '@/lib/queryClient'
import type { JourneyFilters } from '@/store/installStore'

type AlternativesData = Awaited<ReturnType<typeof fetchAlternatives>>

async function fetchAlternativesWithEtag(journeyId: string) {
  const { data, error, response } = await apiClient.GET('/journeys/{id}/alternatives', {
    params: { path: { id: journeyId } },
  })
  if (!response.ok) throw apiError(response, error)
  return { data: data!, etag: response.headers.get('ETag') }
}

async function fetchAlternatives(journeyId: string) {
  const res = await fetchAlternativesWithEtag(journeyId)
  return res.data
}

/**
 * Triggers asynchronous backend alternative recomputation (passing current filters)
 * and polls GET /journeys/{id}/alternatives until the ETag advances or polling budget expires.
 */
export async function triggerAndPollAlternatives(
  journeyId: string,
  filters: JourneyFilters,
  qc: QueryClient
): Promise<void> {
  const before = await fetchAlternativesWithEtag(journeyId).catch(() => null)
  const prevEtag = before?.etag ?? null

  const { error, response } = await apiClient.POST('/journeys/{id}/alternatives', {
    params: { path: { id: journeyId } },
    body: { filters },
  })
  if (!response.ok) throw apiError(response, error)

  // Poll up to 4 times (250ms, 500ms, 750ms, 1000ms) for the async worker task to publish a new ETag.
  for (let attempt = 0; attempt < 4; attempt++) {
    await new Promise((r) => setTimeout(r, 250 * (attempt + 1)))
    const next = await fetchAlternativesWithEtag(journeyId).catch(() => null)
    if (!next) continue
    qc.setQueryData(queryKeys.journeyAlternatives(journeyId), next.data)
    if (!prevEtag || !next.etag || next.etag !== prevEtag) {
      return
    }
  }
  await qc.invalidateQueries({ queryKey: queryKeys.journeyAlternatives(journeyId) })
}

/** Query options for GET /journeys/{id}/alternatives. Exported for use in router loaders. */
export function journeyAlternativesQuery(journeyId: string): UseQueryOptions<AlternativesData> {
  return {
    queryKey: queryKeys.journeyAlternatives(journeyId),
    queryFn: () => fetchAlternatives(journeyId),
    staleTime: 0,
    gcTime: 2 * 60_000,
  }
}

/** Fetches the ranked alternatives list for the given journey ID. Always refetches on mount. */
export function useJourneyAlternatives(journeyId: string) {
  return useQuery(journeyAlternativesQuery(journeyId))
}
