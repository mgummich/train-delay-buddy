import { useState, useRef, useMemo, useCallback, useEffect } from 'react'
import { useParams, useNavigate } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { useQuery } from '@tanstack/react-query'
import { SubAppBar } from '@/internal/components/SubAppBar'
import { SummaryHeader } from '@/companion/SummaryHeader'
import { MapView } from '@/companion/MapView'
import { Node, type NodeKind } from '@/companion/Timeline/Node'
import { IconClock } from '@/internal/components/icons/IconClock'
import { LegBlock } from '@/companion/Timeline/LegBlock'
import { TransferBlock } from '@/companion/Timeline/TransferBlock'
import { journeyFullQuery } from '@/companion/useJourneyFull'
import { useJourney } from '@/companion/useJourney'
import { useJourneyStore } from '@/internal/store/journeyStore'
import { apiClient, isDeleteNotFound } from '@/internal/api/client'
import { formatTime } from '@/internal/lib/datetime'
import { clearJourney } from '@/internal/offline/indexeddb'
import { journeySummarySchema, safeParse, type JourneySummary } from '@/internal/api/validation'
import type { components } from '@/internal/api/types.gen'

const RAIL_WIDTH = 44 // px — left column for timeline nodes + rail

type ApiLeg = components['schemas']['Leg']
type ApiStop = components['schemas']['Stop']

interface TimelineEntry {
  stop: ApiStop
  /** Leg carrying the passenger forward from this stop to the next stop (undefined on final destination). */
  departingLeg: ApiLeg | undefined
  /** Transfer details when this stop is an inter-leg transfer station. */
  transfer:
    | {
        bufferMinutes: number
        nextTrain: string
        nextPlatform: string
      }
    | undefined
}

/**
 * Associates each stop in the journey with the actual Leg departing from it and
 * surfaces TransferBlock metadata at leg boundaries — fixing flat stops[i] ↔ legs[i] mismatch.
 */
function buildTimelineEntries(stops: ApiStop[], legs: ApiLeg[]): TimelineEntry[] {
  if (stops.length === 0) return []

  // When legs include nested stop lists (live backend responses), build exact segment ownership.
  const hasNestedStops = legs.some((l) => (l.stops?.length ?? 0) >= 2)
  if (hasNestedStops) {
    const entries: TimelineEntry[] = []
    legs.forEach((leg, legIdx) => {
      const legStops = leg.stops ?? []
      legStops.forEach((s, sIdx) => {
        const isLastOfLeg = sIdx === legStops.length - 1
        const nextLeg = legIdx + 1 < legs.length ? legs[legIdx + 1] : undefined
        const mergedWithPrev =
          entries.length > 0 && entries[entries.length - 1]!.stop.stationId === s.stationId

        if (mergedWithPrev) {
          // Update the transfer boundary stop's departing leg to the connecting service.
          const prev = entries[entries.length - 1]!
          prev.departingLeg = isLastOfLeg ? nextLeg : leg
          return
        }

        let transfer: TimelineEntry['transfer']
        if (isLastOfLeg && nextLeg) {
          const buf =
            s.transferBufferMinutes ??
            computeBufferMinutes(
              leg.arrivalTimeActual ?? leg.arrivalTimePlanned,
              nextLeg.departureTimeActual ?? nextLeg.departureTimePlanned
            )
          if (buf !== null) {
            transfer = {
              bufferMinutes: buf,
              nextTrain: nextLeg.lineName,
              nextPlatform: nextLeg.platformActual ?? nextLeg.platformPlanned ?? '?',
            }
          }
        }

        entries.push({
          stop: s,
          departingLeg: isLastOfLeg ? nextLeg : leg,
          transfer,
        })
      })
    })
    if (entries.length > 0) {
      entries[entries.length - 1]!.departingLeg = undefined
      return entries
    }
  }

  // Fallback for flat journey.stops fixtures (e.g. unit tests where leg.stops is omitted):
  // map every segment to its covering leg by timestamp or single-leg default.
  return stops.map((stop, idx) => {
    const isDest = idx === stops.length - 1
    const departingLeg = isDest
      ? undefined
      : (legs[Math.min(idx, Math.max(legs.length - 1, 0))] ?? legs[0])
    const nextLeg = idx + 1 < legs.length ? legs[idx + 1] : undefined
    const transfer =
      stop.transferBufferMinutes !== null &&
      stop.transferBufferMinutes !== undefined &&
      (nextLeg ?? departingLeg)
        ? {
            bufferMinutes: stop.transferBufferMinutes,
            nextTrain: (nextLeg ?? departingLeg)!.lineName,
            nextPlatform:
              (nextLeg ?? departingLeg)!.platformActual ??
              (nextLeg ?? departingLeg)!.platformPlanned ??
              '?',
          }
        : undefined
    return { stop, departingLeg, transfer }
  })
}

function computeBufferMinutes(arrIso: string, depIso: string): number | null {
  const arr = Date.parse(arrIso)
  const dep = Date.parse(depIso)
  if (Number.isNaN(arr) || Number.isNaN(dep)) return null
  return Math.round((dep - arr) / 60_000)
}

/**
 * Projects WGS84 coordinates into the 0–100% MapView box (north-up, aspect-adjusted),
 * falling back to a clean schematic diagonal when HAFAS coordinates are absent.
 */
function projectMapCoordinates(stops: ApiStop[]): Array<{ x: number; y: number }> {
  const withCoords = stops.filter(
    (s) =>
      typeof s.latitude === 'number' &&
      typeof s.longitude === 'number' &&
      Number.isFinite(s.latitude) &&
      Number.isFinite(s.longitude)
  )

  if (withCoords.length >= 2 && withCoords.length === stops.length) {
    const lats = stops.map((s) => s.latitude!)
    const lons = stops.map((s) => s.longitude!)
    const minLat = Math.min(...lats)
    const maxLat = Math.max(...lats)
    const minLon = Math.min(...lons)
    const maxLon = Math.max(...lons)
    const meanLatRad = (((minLat + maxLat) / 2) * Math.PI) / 180
    const cosLat = Math.max(0.4, Math.cos(meanLatRad))

    const dLat = Math.max(maxLat - minLat, 0.02)
    const dLonScaled = Math.max((maxLon - minLon) * cosLat, 0.02)
    const span = Math.max(dLat, dLonScaled)

    return stops.map((s) => {
      const normX = ((s.longitude! - minLon) * cosLat) / span - dLonScaled / (2 * span) + 0.5
      const normY = (s.latitude! - minLat) / span - dLat / (2 * span) + 0.5
      return {
        x: Math.min(86, Math.max(14, 14 + normX * 72)),
        y: Math.min(86, Math.max(15, 86 - normY * 71)),
      }
    })
  }

  return stops.map((_, i) => ({
    x: 14 + (i / Math.max(stops.length - 1, 1)) * 72,
    y: 86 - (i / Math.max(stops.length - 1, 1)) * 71,
  }))
}

function PlatformBadge({ platform }: { platform: string }) {
  const { t } = useTranslation()
  return (
    <span className="inline-flex items-center gap-[4px] h-[22px] px-2 rounded-badge bg-bg-subtle text-text-muted text-[12.5px] font-semibold ml-auto">
      {t('companion.platform', { n: platform })}
    </span>
  )
}

function TimelineRow({
  real,
  delay,
  planTime,
  platform,
}: {
  real: string
  delay: number | null | undefined
  planTime?: string
  platform?: string
}) {
  const { t } = useTranslation()
  return (
    <div className="flex items-center gap-[10px] flex-wrap mt-[3px]">
      <span className="tnum text-[15px] font-semibold text-text-primary">{real}</span>
      {delay !== null && delay !== undefined && (
        <span
          className={`tnum text-[13px] font-semibold ${delay > 0 ? 'text-warn' : 'text-accent'}`}
        >
          {delay > 0 ? `+${delay}` : t('companion.punctual')}
        </span>
      )}
      {planTime && (
        <span className="tnum text-[13px] text-text-faint line-through">{planTime}</span>
      )}
      {platform && <PlatformBadge platform={platform} />}
    </div>
  )
}

function FAB({ onPress }: { onPress: () => void }) {
  const { t } = useTranslation()
  return (
    <button
      type="button"
      onClick={onPress}
      aria-label={t('companion.jumpToNowLabel')}
      className="fixed bottom-6 right-4 z-10 h-[44px] px-4 rounded-badge bg-accent text-accent-ink font-semibold text-[14px] flex items-center gap-2 active:scale-[0.97] transition-transform duration-fast"
      style={{ boxShadow: '0 4px 14px color-mix(in srgb, var(--accent) 40%, transparent)' }}
    >
      <IconClock size={17} />
      {t('companion.jumpToNow')}
    </button>
  )
}

export function CompanionScreen() {
  const { journeyId } = useParams<{ journeyId: string }>()
  const navigate = useNavigate()
  const { t } = useTranslation()
  const { journeyId: activeStoreId, clearJourney: clearStore } = useJourneyStore()
  const [tab, setTab] = useState<'timeline' | 'karte'>('timeline')
  const [finishError, setFinishError] = useState<string | null>(null)
  const currentNodeRef = useRef<HTMLDivElement>(null)

  const {
    data: journey,
    isError: journeyError,
    error: journeyFetchError,
  } = useQuery({
    ...journeyFullQuery(journeyId!),
    enabled: !!journeyId,
  })
  const { data: liveSummary } = useJourney(journeyId!)

  useEffect(() => {
    const errStatus = (journeyFetchError as { status?: number } | null)?.status
    if (errStatus === 404 && activeStoreId === journeyId) {
      // Evict expired journey ID so StartScreen does not render a dead "Resume" loop.
      clearStore()
      void clearJourney()
    }
    // Only navigate away when neither live fetch nor IndexedDB hydration holds the journey.
    if (journeyError && !journey) void navigate('/')
  }, [journeyError, journeyFetchError, journey, activeStoreId, journeyId, clearStore, navigate])

  const rawSummary = journey?.summary
  const fallbackSummary = useMemo(
    () => (rawSummary ? safeParse(journeySummarySchema, rawSummary) : undefined),
    [rawSummary]
  )
  const summary: JourneySummary | undefined = liveSummary ?? fallbackSummary

  const legs = useMemo(() => journey?.legs ?? [], [journey?.legs])
  const timelineEntries = useMemo(
    () => buildTimelineEntries(journey?.stops ?? [], legs),
    [journey?.stops, legs]
  )
  const stops = useMemo(() => timelineEntries.map((e) => e.stop), [timelineEntries])

  const handleFinish = useCallback(async () => {
    try {
      const { response } = await apiClient.DELETE('/journeys/{id}', {
        params: { path: { id: journeyId! } },
      })
      if (response.ok || isDeleteNotFound(response.status, response.url)) {
        clearStore()
        await clearJourney()
        void navigate('/')
      } else {
        setFinishError(t('companion.finishError'))
      }
    } catch {
      setFinishError(t('companion.finishError'))
    }
  }, [journeyId, t, clearStore, navigate])

  const scrollToCurrent = useCallback(() => {
    currentNodeRef.current?.scrollIntoView({ behavior: 'smooth', block: 'center' })
  }, [])

  const nextStep = summary?.nextStep
  const currentStopIndex = useMemo(() => {
    if (stops.length === 0) return 0
    if (!nextStep) return Math.min(1, stops.length - 1)
    const { type, stationId } = nextStep
    const idx = stops.findIndex((s) => s.stationId === stationId)
    if (idx < 0) return Math.min(1, stops.length - 1)
    return type === 'transfer' ? idx : Math.max(0, idx - 1)
  }, [nextStep, stops])

  const mapStations = useMemo(() => {
    const projected = projectMapCoordinates(stops)
    return stops.map((s, i) => ({
      x: projected[i]!.x,
      y: projected[i]!.y,
      label: s.stationName,
      ...(s.arrivalTimeActual ? { sub: formatTime(s.arrivalTimeActual) } : {}),
      variant:
        i === 0
          ? ('dot' as const)
          : i === stops.length - 1
            ? ('dest' as const)
            : i === currentStopIndex
              ? ('current' as const)
              : ('accent' as const),
      side: i % 2 === 0 ? ('right' as const) : ('left' as const),
    }))
  }, [stops, currentStopIndex])

  return (
    <div data-testid="companion-screen" className="min-h-screen bg-bg-app">
      {journeyError && (
        <div data-testid="companion-error" className="p-6 text-center text-warn">
          {t('companion.loadError')}
        </div>
      )}
      <SubAppBar eyebrow={t('companion.eyebrow')} />

      {summary && (
        <SummaryHeader
          summary={summary}
          {...(journeyId ? { journeyId } : {})}
          tab={tab}
          onTabChange={setTab}
        />
      )}

      {tab === 'karte' && <MapView stations={mapStations} traveledTo={currentStopIndex} />}

      {tab === 'timeline' && (
        <div
          data-testid="timeline"
          role="list"
          aria-label={t('companion.stationsAria')}
          className="px-4 pt-[6px] pb-[90px]"
        >
          {timelineEntries.map(({ stop, departingLeg, transfer }, i) => {
            const isCurrent = i === currentStopIndex
            const isPast = i < currentStopIndex
            const isDest = i === timelineEntries.length - 1
            const kind: NodeKind = isDest
              ? 'dest'
              : isCurrent
                ? 'current'
                : isPast
                  ? 'past'
                  : 'future'

            return (
              <div key={`${stop.stationId}-${i}`} role="listitem">
                {/* Stop row */}
                <div
                  ref={isCurrent ? currentNodeRef : undefined}
                  className="flex gap-[14px] relative"
                >
                  {/* Rail column */}
                  <div
                    className="flex-shrink-0 relative flex justify-center"
                    style={{ width: RAIL_WIDTH }}
                  >
                    {i > 0 && (
                      <div
                        className="absolute left-1/2 -translate-x-1/2 top-0 bottom-1/2"
                        style={{
                          width: isPast || isCurrent ? 3 : 2.5,
                          background:
                            isPast || isCurrent ? 'var(--accent)' : 'var(--border-strong)',
                          borderRadius: 2,
                        }}
                      />
                    )}
                    <div className="absolute top-[11px] left-1/2 -translate-x-1/2">
                      <Node kind={kind} />
                    </div>
                    {!isDest && (
                      <div
                        className="absolute left-1/2 -translate-x-1/2 top-1/2 bottom-0"
                        style={{
                          width: isPast ? 3 : 2.5,
                          background: isPast ? 'var(--accent)' : 'var(--border-strong)',
                          borderRadius: 2,
                        }}
                      />
                    )}
                  </div>

                  {/* Stop content */}
                  <div className="flex-1 min-w-0 pb-1">
                    <h3
                      className={`font-display font-semibold text-[17px] ${isCurrent ? 'text-accent' : 'text-text-primary'}`}
                    >
                      {stop.stationName}
                    </h3>
                    <TimelineRow
                      real={
                        stop.arrivalTimeActual
                          ? formatTime(stop.arrivalTimeActual)
                          : stop.departureTimeActual
                            ? formatTime(stop.departureTimeActual)
                            : stop.departureTimePlanned
                              ? formatTime(stop.departureTimePlanned)
                              : formatTime(stop.arrivalTimePlanned)
                      }
                      delay={stop.delayMinutes}
                      {...(stop.arrivalTimeActual && stop.arrivalTimePlanned
                        ? { planTime: formatTime(stop.arrivalTimePlanned) }
                        : {})}
                      {...((stop.platformActual ?? stop.platformPlanned)
                        ? { platform: (stop.platformActual ?? stop.platformPlanned)! }
                        : {})}
                    />
                    {transfer && (
                      <TransferBlock
                        bufferMinutes={transfer.bufferMinutes}
                        nextTrain={transfer.nextTrain}
                        nextPlatform={transfer.nextPlatform}
                        critical={transfer.bufferMinutes < 5}
                      />
                    )}
                  </div>
                </div>

                {/* Leg connector & vehicle block between stops */}
                {!isDest && (
                  <div className="flex gap-[14px]">
                    <div
                      className="flex-shrink-0 relative min-h-[28px]"
                      style={{ width: RAIL_WIDTH }}
                    >
                      {isCurrent ? (
                        <>
                          <div
                            className="absolute left-1/2 -translate-x-1/2 inset-y-0"
                            style={{
                              width: 3,
                              backgroundImage:
                                'repeating-linear-gradient(180deg, var(--accent) 0 7px, transparent 7px 13px)',
                              borderRadius: 2,
                            }}
                          />
                          <div
                            className="vb-train absolute left-1/2 -translate-x-1/2 w-6 h-6 rounded-full bg-accent text-accent-ink flex items-center justify-center z-[3]"
                            style={{ boxShadow: '0 0 0 4px var(--bg-app)' }}
                          >
                            <svg
                              width="14"
                              height="14"
                              viewBox="0 0 24 24"
                              fill="none"
                              stroke="currentColor"
                              strokeWidth="1.75"
                              strokeLinecap="round"
                            >
                              <rect x="4" y="3" width="16" height="13" rx="3" />
                              <path d="M4 13h16" />
                              <circle cx="8.5" cy="8.5" r="1.5" fill="currentColor" />
                              <circle cx="15.5" cy="8.5" r="1.5" fill="currentColor" />
                            </svg>
                          </div>
                        </>
                      ) : (
                        <div
                          className="absolute left-1/2 -translate-x-1/2 inset-y-0"
                          style={{
                            width: isPast ? 3 : 2.5,
                            background: isPast ? 'var(--accent)' : 'var(--border-strong)',
                            borderRadius: 2,
                          }}
                        />
                      )}
                    </div>
                    {departingLeg && (
                      <LegBlock
                        line={departingLeg.lineName}
                        current={isCurrent}
                        delayMin={departingLeg.delayMinutes ?? 0}
                      />
                    )}
                  </div>
                )}
              </div>
            )
          })}
        </div>
      )}

      {tab === 'timeline' && <FAB onPress={scrollToCurrent} />}

      {/* Finish journey */}
      <div className="fixed bottom-0 left-0 right-0 p-4 safe-bottom bg-bg-app border-t border-border-subtle">
        {finishError && (
          <p data-testid="finish-error" className="text-warn text-[13px] text-center mb-2">
            {finishError}
          </p>
        )}
        <button
          type="button"
          onClick={() => void handleFinish()}
          className="w-full h-[50px] border-[1.5px] border-border-strong rounded-btn text-text-primary font-semibold text-[14.5px] active:scale-[0.97] transition-transform duration-fast"
        >
          {t('companion.finishBtn')}
        </button>
      </div>
    </div>
  )
}
