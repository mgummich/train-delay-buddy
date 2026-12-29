import { useState, useCallback, useRef, useEffect } from 'react'
import { apiClient } from '@/internal/api/client'

interface Station {
  id: string
  name: string
}

interface UseStationSearchResult {
  search: (query: string) => void
  stations: Station[]
  isLoading: boolean
  clear: () => void
}

/**
 * Searches stations via `GET /stations` with 200 ms debounce, AbortController cancellation
 * for superseded requests, and monotonic sequence guard.
 */
export function useStationSearch(): UseStationSearchResult {
  const [stations, setStations] = useState<Station[]>([])
  const [isLoading, setIsLoading] = useState(false)
  const debounceRef = useRef<ReturnType<typeof setTimeout> | null>(null)
  const abortRef = useRef<AbortController | null>(null)
  const seqRef = useRef(0)

  useEffect(() => {
    return () => {
      if (debounceRef.current) clearTimeout(debounceRef.current)
      abortRef.current?.abort()
    }
  }, [])

  const search = useCallback((query: string) => {
    if (debounceRef.current) clearTimeout(debounceRef.current)
    abortRef.current?.abort()

    const trimmed = query.trim()
    if (trimmed.length < 2) {
      setStations([])
      setIsLoading(false)
      return
    }

    const seq = ++seqRef.current

    debounceRef.current = setTimeout(() => {
      const controller = new AbortController()
      abortRef.current = controller
      setIsLoading(true)

      void apiClient
        .GET('/stations', {
          params: { query: { q: trimmed } },
          signal: controller.signal,
        })
        .then(({ data, error }) => {
          if (seq !== seqRef.current) return
          if (error) {
            setStations([])
            return
          }
          if (data) setStations(data.stations ?? [])
        })
        .catch(() => {
          if (seq === seqRef.current && !controller.signal.aborted) {
            setStations([])
          }
        })
        .finally(() => {
          if (seq === seqRef.current) setIsLoading(false)
        })
    }, 200)
  }, [])

  const clear = useCallback(() => {
    seqRef.current++
    if (debounceRef.current) clearTimeout(debounceRef.current)
    abortRef.current?.abort()
    setStations([])
    setIsLoading(false)
  }, [])

  return { search, stations, isLoading, clear }
}
