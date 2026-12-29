import { useTranslation } from 'react-i18next'
import { Sheet, SheetContent, SheetTitle } from '@/internal/components/ui/sheet'
import { Switch } from '@/internal/components/ui/switch'
import { useInstallStore, type JourneyFilters } from '@/internal/store/installStore'

interface FilterSheetProps {
  open: boolean
  onClose: () => void
  resultCount: number
  onApply?: (filters: JourneyFilters) => void
}

const TRANSFER_VALUES: Array<number | null> = [0, 1, 2, 3, null]

const SAFETY_OPTIONS: Array<{
  labelKey: string
  value: JourneyFilters['safetyLevel']
}> = [
  { labelKey: 'filterSheet.safetyAggressiveShort', value: 'aggressive' },
  { labelKey: 'filterSheet.safetyNormalShort', value: 'normal' },
  { labelKey: 'filterSheet.safetyCautiousShort', value: 'cautious' },
]

function GrabHandle() {
  return (
    <div className="flex justify-center pt-[10px]">
      <span className="w-[38px] h-1 rounded-full bg-border-strong" />
    </div>
  )
}

export function FilterSheet({ open, onClose, resultCount, onApply }: FilterSheetProps) {
  const { t } = useTranslation()
  const { filters, setFilters } = useInstallStore()

  const isDefault =
    filters.dbOnly === true && filters.maxTransfers === null && filters.safetyLevel === 'normal'

  function handleReset() {
    setFilters({ dbOnly: true, maxTransfers: null, safetyLevel: 'normal' })
  }

  function handleApply() {
    onApply?.(useInstallStore.getState().filters)
    onClose()
  }

  const modeLabels = [
    t('filterSheet.modeLongDistance'),
    t('filterSheet.modeRegional'),
    t('filterSheet.modeSuburban'),
  ]

  return (
    <Sheet
      open={open}
      onOpenChange={(o) => {
        if (!o) handleApply()
      }}
    >
      <SheetContent
        side="bottom"
        className="bg-bg-card rounded-t-sheet shadow-sheet px-0 pb-0"
        aria-describedby={undefined}
      >
        <GrabHandle />

        {/* Header */}
        <div className="flex items-center justify-between px-[18px] pt-3 pb-0">
          <SheetTitle className="font-display font-semibold text-[20px] text-text-primary">
            {t('alternatives.filterBtn')}
          </SheetTitle>
          <button
            type="button"
            disabled={isDefault}
            onClick={handleReset}
            className="text-accent text-[14px] font-medium disabled:text-text-faint disabled:opacity-50 disabled:cursor-not-allowed"
          >
            {t('alternatives.filterReset')}
          </button>
        </div>

        <div className="px-[18px] pt-[18px] pb-0 flex flex-col gap-[22px] overflow-y-auto max-h-[70vh]">
          {/* Block 1 — Earlier arrivals only */}
          <div className="flex items-start gap-3">
            <div className="flex-1">
              <h3 className="text-[15.5px] font-semibold text-text-primary">
                {t('filterSheet.earlierOnly')}
              </h3>
              <p className="text-text-muted text-[12.5px] mt-[3px] leading-[1.4]">
                {t('filterSheet.earlierOnlySub')}
              </p>
            </div>
            <Switch
              checked={true}
              aria-label={t('filterSheet.earlierOnly')}
              disabled
              className="opacity-100"
            />
          </div>

          <hr className="border-border-subtle" />

          {/* Block 2 — Modes + DB only */}
          <div className="flex flex-col gap-[10px]">
            <h3 className="text-[15.5px] font-semibold text-text-primary">
              {t('filterSheet.modes')}
            </h3>
            <div className="flex gap-[7px] flex-wrap opacity-60">
              {modeLabels.map((m) => (
                <span
                  key={m}
                  className="inline-flex items-center h-9 px-3 rounded-badge border-[1.5px] border-accent bg-accent-soft text-accent text-[13.5px] font-medium"
                >
                  {m}
                </span>
              ))}
            </div>
            <div className="flex items-center gap-3 mt-[2px]">
              <span className="flex-1 text-[14.5px] font-medium text-text-primary">
                {t('settings.dbOnly')}
              </span>
              <Switch
                checked={filters.dbOnly}
                onCheckedChange={(v) => setFilters({ dbOnly: v })}
                aria-label={t('settings.dbOnly')}
              />
            </div>
          </div>

          <hr className="border-border-subtle" />

          {/* Block 3 — Max transfers */}
          <div className="flex flex-col gap-[10px]">
            <h3 className="text-[15.5px] font-semibold text-text-primary">
              {t('settings.maxTransfers')}
            </h3>
            <div className="flex gap-[7px]">
              {TRANSFER_VALUES.map((value) => {
                const active = filters.maxTransfers === value
                const label = value === null ? t('settings.anyTransfers') : String(value)
                return (
                  <button
                    key={String(value)}
                    type="button"
                    aria-pressed={active}
                    onClick={() => setFilters({ maxTransfers: value })}
                    className={`flex-1 h-9 rounded-badge border-[1.5px] text-[13.5px] font-medium transition-colors duration-fast ${
                      active
                        ? 'border-accent bg-accent-soft text-accent'
                        : 'border-border-strong text-text-muted bg-bg-card'
                    }`}
                  >
                    {label}
                  </button>
                )
              })}
            </div>
          </div>

          <hr className="border-border-subtle" />

          {/* Block 4 — Transfer buffer */}
          <div className="flex flex-col gap-[10px]">
            <h3 className="text-[15.5px] font-semibold text-text-primary">
              {t('filterSheet.bufferHeading')}
            </h3>
            <div className="flex gap-[7px]">
              {SAFETY_OPTIONS.map(({ labelKey, value }) => {
                const active = filters.safetyLevel === value
                return (
                  <button
                    key={value}
                    type="button"
                    aria-pressed={active}
                    onClick={() => setFilters({ safetyLevel: value })}
                    className={`flex-1 h-9 rounded-btn border-[1.5px] text-[13.5px] font-medium transition-colors duration-fast ${
                      active
                        ? 'border-accent bg-accent-soft text-accent'
                        : 'border-border-strong text-text-muted bg-bg-card'
                    }`}
                  >
                    {t(labelKey)}
                  </button>
                )
              })}
            </div>
          </div>
        </div>

        {/* Apply button */}
        <div className="p-[18px] pt-[22px]">
          <button
            type="button"
            onClick={handleApply}
            className="w-full h-[50px] bg-accent text-accent-ink rounded-btn
              font-semibold text-[15px] active:scale-[0.97] transition-transform duration-fast"
          >
            {resultCount > 0
              ? t('filterSheet.applyCount', { count: resultCount })
              : t('filterSheet.applyEmpty')}
          </button>
        </div>
      </SheetContent>
    </Sheet>
  )
}
