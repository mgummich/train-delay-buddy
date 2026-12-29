import { create } from 'zustand'
import { persist } from 'zustand/middleware'

/** User-controlled routing constraints, mirrored to the backend on journey creation. */
export interface JourneyFilters {
  dbOnly: boolean
  maxTransfers: number | null
  safetyLevel: 'aggressive' | 'normal' | 'cautious'
}

/** Locally remembered train + destination pair for one-tap repeat searches. */
export interface RecentSearch {
  trainNumber: string
  destination: {
    id: string
    name: string
  }
}

const MAX_RECENT_SEARCHES = 3

const defaultFilters: JourneyFilters = {
  dbOnly: true,
  maxTransfers: null,
  safetyLevel: 'normal',
}

interface InstallState {
  installId: string
  filters: JourneyFilters
  alertsEnabled: boolean
  recentSearches: RecentSearch[]
  setInstallId: (id: string) => void
  setFilters: (filters: Partial<JourneyFilters>) => void
  setAlertsEnabled: (enabled: boolean) => void
  addRecentSearch: (entry: RecentSearch) => void
}

/**
 * Zustand store for device identity, routing defaults, alert opt-in, and recent searches.
 * Persisted to localStorage under key `"vb-install"`.
 */
export const useInstallStore = create<InstallState>()(
  persist(
    (set) => ({
      installId: '',
      filters: defaultFilters,
      alertsEnabled: false,
      recentSearches: [],
      setInstallId: (installId) => set({ installId }),
      setFilters: (partial) => set((state) => ({ filters: { ...state.filters, ...partial } })),
      setAlertsEnabled: (alertsEnabled) => set({ alertsEnabled }),
      addRecentSearch: (entry) =>
        set((state) => {
          const deduped = state.recentSearches.filter(
            (r) =>
              !(r.trainNumber === entry.trainNumber && r.destination.id === entry.destination.id)
          )
          return { recentSearches: [entry, ...deduped].slice(0, MAX_RECENT_SEARCHES) }
        }),
    }),
    {
      name: 'vb-install',
      partialize: (state) => ({
        installId: state.installId,
        filters: state.filters,
        alertsEnabled: state.alertsEnabled,
        recentSearches: state.recentSearches,
      }),
    }
  )
)
