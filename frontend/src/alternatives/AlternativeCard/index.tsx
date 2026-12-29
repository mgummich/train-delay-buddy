import { memo, useState, useMemo } from 'react'
import { useTranslation } from 'react-i18next'
import { cn } from '@/internal/lib/utils'
import { RiskBadge } from '@/alternatives/RiskBadge'
import { IconClock } from '@/internal/components/icons/IconClock'
import { formatTime } from '@/internal/lib/datetime'
import type { components } from '@/internal/api/types.gen'

type BadgeVariant = 'riskant' | 'schnellste' | 'stabilste' | 'nur-db'
type ApiLeg = components['schemas']['Leg']

interface AlternativeCardProps {
  journeyId: string
  timeGainMin: number
  eta: string // UTC ISO
  transfers: number
  minBuffer: number
  badges: BadgeVariant[]
  legs?: ApiLeg[] | undefined
  recommended?: boolean
  selected?: boolean
  onSelect: (journeyId: string) => void
}

function getLegOriginName(leg: ApiLeg): string {
  const first = leg.stops?.[0]
  return first?.stationName ?? ''
}

function getLegDestinationName(leg: ApiLeg): string {
  const stops = leg.stops
  if (!stops || stops.length === 0) return ''
  return stops[stops.length - 1]?.stationName ?? ''
}

export const AlternativeCard = memo(function AlternativeCard({
  journeyId,
  timeGainMin,
  eta,
  transfers,
  minBuffer,
  badges,
  legs,
  recommended = false,
  selected = false,
  onSelect,
}: AlternativeCardProps) {
  const { t } = useTranslation()
  const [expanded, setExpanded] = useState(false)

  const transitLegs = useMemo(() => (legs ?? []).filter((l) => !l.isWalkingSegment), [legs])

  const hasLegs = transitLegs.length > 0
  const firstLeg = transitLegs[0]
  const firstDepIso = firstLeg
    ? (firstLeg.departureTimeActual ?? firstLeg.departureTimePlanned)
    : null
  const firstPlatform = firstLeg
    ? (firstLeg.platformActual ?? firstLeg.platformPlanned ?? null)
    : null
  const trainChain = useMemo(
    () => transitLegs.map((l) => l.lineName || l.vehicleNumber).join(' → '),
    [transitLegs]
  )
  const firstTransferStation = useMemo(() => {
    if (transitLegs.length < 2) return ''
    return getLegDestinationName(transitLegs[0]!) || getLegOriginName(transitLegs[1]!)
  }, [transitLegs])

  const transferText =
    transfers === 1
      ? t('alternatives.card.transfersOne')
      : t('alternatives.card.transfersMany', { count: transfers })

  const cardBody = (
    <>
      {/* Time gain row */}
      <div className="flex items-end justify-between gap-2">
        <div className="flex items-baseline gap-[7px]">
          {timeGainMin > 0 ? (
            <>
              <span className="font-display font-bold text-[26px] text-accent tnum tracking-[-0.02em]">
                {t('alternatives.card.gain', { min: timeGainMin })}
              </span>
              <span className="text-text-muted text-[15px] font-medium whitespace-nowrap">
                {t('alternatives.card.earlier')}
              </span>
            </>
          ) : (
            <span className="font-display font-bold text-[22px] text-accent tracking-[-0.01em]">
              {t('alternatives.card.recovery')}
            </span>
          )}
        </div>
        <svg
          aria-hidden="true"
          className="text-text-faint flex-shrink-0"
          width="20"
          height="20"
          viewBox="0 0 24 24"
          fill="none"
          stroke="currentColor"
          strokeWidth="2"
          strokeLinecap="round"
        >
          <path d="M9 18l6-6-6-6" />
        </svg>
      </div>

      {/* Inline route chain (train numbers, boarding time/platform, transfer station) */}
      {hasLegs && (
        <div
          data-testid="alternative-route-summary"
          className="bg-bg-subtle rounded-[10px] px-3 py-2 flex flex-col gap-1"
        >
          <div className="flex items-center justify-between gap-2 flex-wrap">
            <span className="text-[13.5px] font-semibold text-text-primary truncate">
              {trainChain}
            </span>
            <div className="flex items-center gap-2 text-[12.5px] tnum text-text-muted">
              {firstDepIso && (
                <span>{t('alternatives.card.departAt', { time: formatTime(firstDepIso) })}</span>
              )}
              {firstPlatform && (
                <span className="px-1.5 py-0.5 rounded-badge bg-bg-card text-text-primary font-semibold">
                  {t('companion.platform', { n: firstPlatform })}
                </span>
              )}
            </div>
          </div>
          <span className="text-[12.5px] text-text-muted truncate">
            {transitLegs.length === 1
              ? t('alternatives.card.directRoute')
              : firstTransferStation
                ? t('alternatives.card.viaTransfer', { station: firstTransferStation })
                : transferText}
          </span>
        </div>
      )}

      {/* Sub-line */}
      <div className="text-text-muted tnum text-[14.5px] flex items-center gap-2 flex-wrap">
        <span className="flex items-center gap-[5px] whitespace-nowrap">
          <IconClock />
          {t('alternatives.card.arrival')}{' '}
          <strong className="text-text-primary font-semibold">{formatTime(eta)}</strong>
        </span>
        <span className="text-text-faint">·</span>
        <span className="whitespace-nowrap">{transferText}</span>
        {transfers > 0 && (
          <>
            <span className="text-text-faint">·</span>
            <span className="whitespace-nowrap">
              {t('alternatives.card.minBuffer', { min: minBuffer })}
            </span>
          </>
        )}
      </div>

      {/* Badges */}
      {badges.length > 0 && (
        <div className="flex gap-[6px] flex-wrap">
          {badges.map((b) => (
            <RiskBadge
              key={b}
              variant={b}
              {...(b === 'riskant' ? { 'aria-label': t('alternatives.badges.riskantAria') } : {})}
            />
          ))}
        </div>
      )}
    </>
  )

  const frameClasses = cn(
    'w-full bg-bg-card rounded-card shadow-card border',
    selected
      ? 'border-accent shadow-lift ring-2 ring-accent'
      : recommended
        ? 'border-accent shadow-lift'
        : 'border-border-subtle'
  )

  if (!hasLegs) {
    return (
      <button
        data-testid="alternative-card"
        type="button"
        onClick={() => onSelect(journeyId)}
        aria-pressed={selected}
        className={cn(
          frameClasses,
          'text-left p-4 flex flex-col gap-3',
          'active:scale-[0.97] transition-transform duration-fast'
        )}
      >
        {cardBody}
      </button>
    )
  }

  return (
    <div className={frameClasses}>
      <button
        data-testid="alternative-card"
        type="button"
        onClick={() => onSelect(journeyId)}
        aria-pressed={selected}
        className="w-full text-left p-4 flex flex-col gap-3 active:scale-[0.99] transition-transform duration-fast"
      >
        {cardBody}
      </button>

      <div className="border-t border-border-subtle px-4 py-2">
        <button
          type="button"
          aria-expanded={expanded}
          onClick={() => setExpanded((v) => !v)}
          className="w-full flex items-center justify-between text-[12.5px] font-semibold text-accent py-0.5"
        >
          <span>
            {expanded ? t('alternatives.card.hideDetails') : t('alternatives.card.showDetails')}
          </span>
          <svg
            aria-hidden="true"
            width="15"
            height="15"
            viewBox="0 0 24 24"
            fill="none"
            stroke="currentColor"
            strokeWidth="2"
            strokeLinecap="round"
            className={cn('transition-transform duration-fast', expanded && 'rotate-180')}
          >
            <path d="M6 9l6 6 6-6" />
          </svg>
        </button>

        {expanded && (
          <div
            data-testid="alternative-route-details"
            className="mt-2 pt-2 border-t border-border-subtle flex flex-col gap-2.5 pb-1"
          >
            {transitLegs.map((leg) => {
              const dep = formatTime(leg.departureTimeActual ?? leg.departureTimePlanned)
              const arr = formatTime(leg.arrivalTimeActual ?? leg.arrivalTimePlanned)
              const orig = getLegOriginName(leg)
              const dest = getLegDestinationName(leg)
              const depPlat = leg.platformActual ?? leg.platformPlanned
              const arrPlat = leg.arrivalPlatformActual ?? leg.arrivalPlatformPlanned
              return (
                <div key={leg.legId} className="text-[12.5px] flex flex-col gap-0.5">
                  <div className="font-semibold text-text-primary">
                    {leg.lineName || leg.vehicleNumber}
                  </div>
                  <div className="text-text-muted tnum flex items-center justify-between gap-2">
                    <span className="truncate">
                      {dep} {orig}
                    </span>
                    {depPlat && (
                      <span className="flex-shrink-0">
                        {t('companion.platform', { n: depPlat })}
                      </span>
                    )}
                  </div>
                  <div className="text-text-muted tnum flex items-center justify-between gap-2">
                    <span className="truncate">
                      {arr} {dest}
                    </span>
                    {arrPlat && (
                      <span className="flex-shrink-0">
                        {t('companion.platform', { n: arrPlat })}
                      </span>
                    )}
                  </div>
                </div>
              )
            })}
          </div>
        )}
      </div>
    </div>
  )
})
