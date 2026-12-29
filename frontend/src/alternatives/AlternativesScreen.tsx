import { useState, useMemo, useCallback, useRef, useEffect } from 'react'
import { useParams, useNavigate } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { useQueryClient } from '@tanstack/react-query'
import { useJourneyFull } from '@/companion/useJourneyFull'
import {
  useJourneyAlternatives,
  triggerAndPollAlternatives,
} from '@/alternatives/useJourneyAlternatives'
import { queryKeys } from '@/internal/lib/queryClient'
import { saveFullJourney } from '@/internal/offline/indexeddb'
import { requestAlertPermission } from '@/companion/notifications'
import { SubAppBar } from '@/internal/components/SubAppBar'
import { AlternativeCard } from '@/alternatives/AlternativeCard'
import { FilterRow } from '@/alternatives/FilterRow'
import { FilterSheet } from '@/alternatives/FilterSheet'
import { SkeletonCard } from '@/internal/components/Skeleton'
import { ErrorBanner } from '@/internal/components/ErrorBanner'
import { Switch } from '@/internal/components/ui/switch'
import { useInstallStore, type JourneyFilters } from '@/internal/store/installStore'
import { useJourneyStore } from '@/internal/store/journeyStore'
import { formatTime } from '@/internal/lib/datetime'
import { apiClient } from '@/internal/api/client'
import { IconClock } from '@/internal/components/icons/IconClock'

function IconShield({ size = 30 }: { size?: number }) {
  return (
    <svg
      width={size}
      height={size}
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.75"
      strokeLinecap="round"
      strokeLinejoin="round"
    >
      <path d="M12 22s8-4 8-10V5l-8-3-8 3v7c0 6 8 10 8 10z" />
    </svg>
  )
}

function countTransitTransfers(legs: Array<{ isWalkingSegment?: boolean }>): number {
  const transitCount = legs.filter((l) => !l.isWalkingSegment).length
  return Math.max(0, transitCount - 1)
}

export function AlternativesScreen() {
  const { journeyId } = useParams<{ journeyId: string }>()
  const navigate = useNavigate()
  const { t } = useTranslation()
  const { filters, setFilters, alertsEnabled, setAlertsEnabled } = useInstallStore()
  const { setJourney } = useJourneyStore()
  const [filterOpen, setFilterOpen] = useState(false)
  const [isRecalculating, setIsRecalculating] = useState(false)
  const [isAdopting, setIsAdopting] = useState(false)
  const [adoptError, setAdoptError] = useState<string | null>(null)
  const [selectedAltId, setSelectedAltId] = useState<string | null>(null)
  const recalcAbortRef = useRef<AbortController | null>(null)

  useEffect(() => {
    return () => {
      recalcAbortRef.current?.abort()
    }
  }, [])

  const { data: journeyData } = useJourneyFull(journeyId!)
  const { data: altsData, isLoading, isError } = useJourneyAlternatives(journeyId!)
  const qc = useQueryClient()

  const activeFilters = useMemo(() => {
    const chips: Array<{ key: string; label: string }> = []
    if (filters.dbOnly) chips.push({ key: 'dbOnly', label: t('alternatives.chips.dbOnly') })
    if (filters.maxTransfers !== null) {
      chips.push({
        key: 'maxTransfers',
        label: t('alternatives.chips.maxTransfers', { count: filters.maxTransfers }),
      })
    }
    if (filters.safetyLevel !== 'normal') {
      chips.push({
        key: 'safetyLevel',
        label:
          filters.safetyLevel === 'aggressive'
            ? t('alternatives.chips.safetyAggressive')
            : t('alternatives.chips.safetyCautious'),
      })
    }
    return chips
  }, [filters.dbOnly, filters.maxTransfers, filters.safetyLevel, t])

  const handleSelectCard = useCallback((altJourneyId: string) => {
    setAdoptError(null)
    setSelectedAltId((prev) => (prev === altJourneyId ? null : altJourneyId))
  }, [])

  const runRecalculate = useCallback(
    async (nextFilters: JourneyFilters) => {
      if (!journeyId) return
      recalcAbortRef.current?.abort()
      const controller = new AbortController()
      recalcAbortRef.current = controller
      setIsRecalculating(true)
      try {
        await triggerAndPollAlternatives(journeyId, nextFilters, qc, controller.signal)
      } catch {
        // Leave existing alternatives visible on transient recompute errors
      } finally {
        if (recalcAbortRef.current === controller) {
          setIsRecalculating(false)
        }
      }
    },
    [journeyId, qc]
  )

  const alternatives = useMemo(() => altsData?.data ?? [], [altsData?.data])
  const activeSelectedAltId = useMemo(
    () => (alternatives.some((a) => a.journeyId === selectedAltId) ? selectedAltId : null),
    [alternatives, selectedAltId]
  )

  const handleConfirmRoute = useCallback(async () => {
    if (!activeSelectedAltId || !journeyId || isAdopting) return
    setIsAdopting(true)
    setAdoptError(null)
    try {
      const { data, response } = await apiClient.POST('/journeys/{id}/adopt', {
        params: { path: { id: journeyId } },
        body: { alternativeId: activeSelectedAltId },
      })
      if (response.ok && data) {
        qc.setQueryData(queryKeys.journeyFull(data.journeyId), data)
        void saveFullJourney(data.journeyId, data)
        setJourney(data.journeyId, null)
        void navigate(`/journey/${data.journeyId}/companion`)
        return
      }
      setAdoptError(t('alternatives.adoptError'))
    } catch {
      setAdoptError(t('alternatives.adoptError'))
    } finally {
      setIsAdopting(false)
    }
  }, [activeSelectedAltId, journeyId, isAdopting, qc, setJourney, navigate, t])

  function handleAlertsToggle(enabled: boolean) {
    setAlertsEnabled(enabled)
    if (enabled) {
      void requestAlertPermission()
    }
  }

  const isEmpty = !isLoading && !isError && alternatives.length === 0

  return (
    <div className="min-h-screen bg-bg-app pb-8">
      <SubAppBar eyebrow={t('alternatives.eyebrow')} />

      {/* Reference strip */}
      {journeyData?.summary && (
        <div
          className="mx-4 mt-2 bg-bg-subtle rounded-card px-[15px] py-[13px]
          flex gap-[11px] items-start"
        >
          <IconClock size={17} className="text-text-muted flex-shrink-0 mt-[1px]" />
          <p className="text-text-muted text-[14px] leading-[1.45]">
            {t('alternatives.currentTrain', {
              time: formatTime(journeyData.summary.eta),
            })}
          </p>
        </div>
      )}

      <div className="px-4 mt-[18px] flex flex-col gap-[18px]">
        {!isEmpty && !isError && (
          <h2 className="font-display font-semibold text-[20px] text-text-primary">
            {t('alternatives.heading')}
          </h2>
        )}

        {/* Error state */}
        {isError && <ErrorBanner type="upstream" />}

        {/* Filter row */}
        {!isEmpty && !isError && (
          <FilterRow
            activeFilters={activeFilters}
            onOpenFilter={() => setFilterOpen(true)}
            onRemoveFilter={(key) => {
              let patch: Partial<JourneyFilters> = {}
              if (key === 'dbOnly') patch = { dbOnly: false }
              if (key === 'maxTransfers') patch = { maxTransfers: null }
              if (key === 'safetyLevel') patch = { safetyLevel: 'normal' }
              const nextFilters = { ...filters, ...patch }
              setFilters(patch)
              void runRecalculate(nextFilters)
            }}
          />
        )}

        {/* Loading — 3 skeleton cards */}
        {isLoading && (
          <div
            className="flex flex-col gap-3"
            role="status"
            aria-label={t('alternatives.loadingAria')}
          >
            <SkeletonCard />
            <SkeletonCard />
            <SkeletonCard />
          </div>
        )}

        {/* Empty state */}
        {isEmpty && (
          <div className="flex flex-col gap-[18px]">
            <div className="flex flex-col items-center text-center gap-[14px] pt-6 px-3 pb-2">
              <span
                className="w-16 h-16 rounded-[18px] bg-accent-soft text-accent
                flex items-center justify-center"
              >
                <IconShield />
              </span>
              <h2 className="font-display font-semibold text-[21px] text-text-primary max-w-[18ch]">
                {t('alternatives.empty.heading')}
              </h2>
              <p className="text-text-muted text-[14.5px] leading-[1.55] max-w-[32ch]">
                {t('alternatives.empty.body')}
              </p>
              <span
                className="inline-flex items-center gap-2 h-7 px-3 rounded-badge
                bg-accent-soft text-accent text-[13px] font-semibold"
              >
                <span className="w-[7px] h-[7px] rounded-full bg-accent vb-blink" />
                {t('alternatives.empty.liveBadge')}
              </span>
            </div>

            <div className="bg-bg-card rounded-card shadow-card p-4 flex flex-col gap-3">
              <div className="flex items-start gap-3 pb-2 border-b border-border-subtle">
                <div className="flex-1">
                  <div className="text-[14px] font-semibold text-text-primary">
                    {t('alternatives.empty.notifyToggle')}
                  </div>
                  <p className="text-text-muted text-[12.5px] leading-[1.4] mt-[2px]">
                    {t('alternatives.empty.notifySub')}
                  </p>
                </div>
                <Switch
                  checked={alertsEnabled}
                  onCheckedChange={handleAlertsToggle}
                  aria-label={t('alternatives.empty.notifyToggle')}
                />
              </div>

              {journeyId && (
                <button
                  type="button"
                  onClick={() => void navigate(`/journey/${journeyId}/companion`)}
                  className="w-full h-[50px] bg-accent text-accent-ink rounded-btn
                    font-semibold text-[14.5px] flex items-center justify-center
                    active:scale-[0.97] transition-transform duration-fast"
                >
                  {t('alternatives.monitorCurrentBtn')}
                </button>
              )}
              <button
                type="button"
                onClick={() => setFilterOpen(true)}
                className="w-full h-[50px] border-[1.5px] border-border-strong rounded-btn
                  text-text-primary font-semibold text-[14.5px] flex items-center justify-center gap-2
                  active:scale-[0.97] transition-transform duration-fast"
              >
                <svg
                  width="17"
                  height="17"
                  viewBox="0 0 24 24"
                  fill="none"
                  stroke="currentColor"
                  strokeWidth="2"
                  strokeLinecap="round"
                >
                  <polygon points="22 3 2 3 10 12.46 10 19 14 21 14 12.46 22 3" />
                </svg>
                {t('alternatives.empty.loosFilters')}
              </button>
            </div>
          </div>
        )}

        {/* Alternatives list */}
        {!isLoading && !isEmpty && (
          <div className="flex flex-col gap-3">
            {alternatives.map((alt, i) => (
              <AlternativeCard
                key={alt.journeyId}
                journeyId={alt.journeyId}
                timeGainMin={alt.summary.timeGainVsOriginalMinutes ?? 0}
                eta={alt.summary.eta}
                transfers={countTransitTransfers(alt.legs)}
                minBuffer={alt.summary.minTransferBufferMinutes ?? 0}
                legs={alt.legs}
                badges={[
                  ...(alt.summary.minTransferBufferMinutes != null &&
                  alt.summary.minTransferBufferMinutes < 5
                    ? ['riskant' as const]
                    : []),
                  ...(i === 0 ? ['schnellste' as const] : []),
                ]}
                recommended={i === 0}
                selected={alt.journeyId === activeSelectedAltId}
                onSelect={handleSelectCard}
              />
            ))}
          </div>
        )}

        {/* Neu berechnen */}
        {!isLoading && !isEmpty && (
          <button
            type="button"
            onClick={() => void runRecalculate(filters)}
            disabled={isRecalculating}
            className="self-center h-9 px-5 rounded-badge border-[1.5px] border-border-strong
              text-text-muted text-[13.5px] font-medium flex items-center gap-2
              active:scale-[0.97] transition-transform duration-fast disabled:opacity-50"
          >
            {isRecalculating ? (
              <span
                className="w-3 h-3 border-2 border-text-muted border-t-transparent
                rounded-full animate-spin"
              />
            ) : null}
            {t('alternatives.recalcBtn')}
          </button>
        )}

        {/* Footer */}
        {!isEmpty && !isLoading && !isError && (
          <p className="text-text-faint text-[12.5px] text-center leading-[1.4]">
            {t('alternatives.footer')}
          </p>
        )}
      </div>

      {activeSelectedAltId && (
        <div className="fixed bottom-0 left-0 right-0 p-4 safe-bottom bg-bg-app border-t border-border-subtle">
          {adoptError && (
            <p role="alert" className="text-warn text-[13px] text-center mb-2">
              {adoptError}
            </p>
          )}
          <button
            type="button"
            disabled={isAdopting}
            onClick={() => void handleConfirmRoute()}
            className="w-full h-[50px] bg-accent text-accent-ink rounded-btn font-semibold
              text-[15px] active:scale-[0.97] transition-transform duration-fast disabled:opacity-50"
          >
            {isAdopting ? '…' : t('alternatives.selectRoute')}
          </button>
        </div>
      )}

      <FilterSheet
        open={filterOpen}
        onClose={() => setFilterOpen(false)}
        onApply={(appliedFilters) => void runRecalculate(appliedFilters)}
        resultCount={alternatives.length}
      />
    </div>
  )
}
