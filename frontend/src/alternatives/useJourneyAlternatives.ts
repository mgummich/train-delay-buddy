import { useQuery, type QueryClient, type UseQueryOptions } from '@tanstack/react-query'
import { apiClient, apiError } from '@/internal/api/client'
import { queryKeys } from '@/internal/lib/queryClient'
import type { JourneyFilters } from '@/internal/store/installStore'

type AlternativesData = Awaited<ReturnType<typeof fetchAlternatives>>

const lastKnownEtags = new Map<string, string>()

async function fetchAlternatives(journeyId: string, signal?: AbortSignal) {
  const { data, error, response } = await apiClient.GET('/journeys/{id}/alternatives', {
    params: { path: { id: journeyId } },
    ...(signal ? { signal } : {}),
  })
  if (!response.ok) throw apiError(response, error)
  const etag = response.headers.get('ETag')
  if (etag) lastKnownEtags.set(journeyId, etag)
  return data!
}

/**
 * Triggers asynchronous backend alternative recomputation (passing current filters)
 * and polls conditionally with If-None-Match until the ETag advances or budget expires.
 */
export async function triggerAndPollAlternatives(
  journeyId: string,
  filters: JourneyFilters,
  qc: QueryClient,
  signal?: AbortSignal
): Promise<void> {
  const prevEtag = lastKnownEtags.get(journeyId) ?? null

  const { error, response } = await apiClient.POST('/journeys/{id}/alternatives', {
    params: { path: { id: journeyId } },
    body: { filters },
    ...(signal ? { signal } : {}),
  })
  if (!response.ok) throw apiError(response, error)

  const delaysMs = [400, 800, 1500, 2500, 4000]
  for (const delayMs of delaysMs) {
    if (signal?.aborted) return
    await new Promise<void>((resolve) => {
      const timer = setTimeout(resolve, delayMs)
      signal?.addEventListener(
        'abort',
        () => {
          clearTimeout(timer)
          resolve()
        },
        { once: true }
      )
    })
    if (signal?.aborted) return

    const headers: Record<string, string> = {}
    if (prevEtag) headers['If-None-Match'] = prevEtag

    const poll = await apiClient
      .GET('/journeys/{id}/alternatives', {
        params: { path: { id: journeyId } },
        headers,
        ...(signal ? { signal } : {}),
      })
      .catch(() => null)

    if (!poll) continue
    if (poll.response.status === 304) continue
    if (poll.response.ok && poll.data) {
      const nextEtag = poll.response.headers.get('ETag')
      if (nextEtag) lastKnownEtags.set(journeyId, nextEtag)
      qc.setQueryData(queryKeys.journeyAlternatives(journeyId), poll.data)
      if (!prevEtag || !nextEtag || nextEtag !== prevEtag) {
        return
      }
    }
  }
  if (!signal?.aborted) {
    await qc.invalidateQueries({ queryKey: queryKeys.journeyAlternatives(journeyId) })
  }
}

/** Query options for GET /journeys/{id}/alternatives. Exported for use in router loaders. */
export function journeyAlternativesQuery(journeyId: string): UseQueryOptions<AlternativesData> {
  return {
    queryKey: queryKeys.journeyAlternatives(journeyId),
    queryFn: ({ signal }) => fetchAlternatives(journeyId, signal),
    staleTime: 0,
    gcTime: 2 * 60_000,
  }
}

/** Fetches the ranked alternatives list for the given journey ID. Always refetches on mount. */
export function useJourneyAlternatives(journeyId: string) {
  return useQuery(journeyAlternativesQuery(journeyId))
}
