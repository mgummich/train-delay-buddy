import { useTranslation } from 'react-i18next'
import { Sheet, SheetContent, SheetTitle } from '@/components/ui/sheet'
import { Switch } from '@/components/ui/switch'
import { useInstallStore, type JourneyFilters } from '@/store/installStore'

interface FilterSheetProps {
  open: boolean
  onClose: () => void
  resultCount: number
  onApply?: (filters: JourneyFilters) => void
}

const TRANSFER_OPTIONS: Array<{ label: string; value: number | null }> = [
  { label: '0', value: 0 },
  { label: '1', value: 1 },
  { label: '2', value: 2 },
  { label: '3', value: 3 },
  { label: 'egal', value: null },
]

const SAFETY_OPTIONS: Array<{ label: string; value: JourneyFilters['safetyLevel'] }> = [
  { label: 'Aggressiv', value: 'aggressive' },
  { label: 'Normal', value: 'normal' },
  { label: 'Vorsichtig', value: 'cautious' },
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
          {/* Block 1 — Nur frühere Ankünfte (always ON except automatic recovery) */}
          <div className="flex items-start gap-3">
            <div className="flex-1">
              <h3 className="text-[15.5px] font-semibold text-text-primary">
                Nur frühere Ankünfte
              </h3>
              <p className="text-text-muted text-[12.5px] mt-[3px] leading-[1.4]">
                Zeigt nur Wege, die vor deinem aktuellen Zug ankommen.
              </p>
            </div>
            <Switch
              checked={true}
              aria-label="Nur frühere Ankünfte"
              disabled
              className="opacity-100"
            />
          </div>

          <hr className="border-border-subtle" />

          {/* Block 2 — Verkehrsmittel + Nur DB-Züge */}
          <div className="flex flex-col gap-[10px]">
            <h3 className="text-[15.5px] font-semibold text-text-primary">Verkehrsmittel</h3>
            <div className="flex gap-[7px] flex-wrap opacity-60">
              {['Fernverkehr', 'Regional', 'S-Bahn'].map((m) => (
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
                Nur DB-Züge
              </span>
              <Switch
                checked={filters.dbOnly}
                onCheckedChange={(v) => setFilters({ dbOnly: v })}
                aria-label="Nur DB-Züge"
              />
            </div>
          </div>

          <hr className="border-border-subtle" />

          {/* Block 3 — Maximale Umstiege */}
          <div className="flex flex-col gap-[10px]">
            <h3 className="text-[15.5px] font-semibold text-text-primary">Maximale Umstiege</h3>
            <div className="flex gap-[7px]">
              {TRANSFER_OPTIONS.map(({ label, value }) => {
                const active = filters.maxTransfers === value
                return (
                  <button
                    key={label}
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

          {/* Block 4 — Puffer beim Umstieg */}
          <div className="flex flex-col gap-[10px]">
            <h3 className="text-[15.5px] font-semibold text-text-primary">Puffer beim Umstieg</h3>
            <div className="flex gap-[7px]">
              {SAFETY_OPTIONS.map(({ label, value }) => {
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
                    {label}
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
              ? `${resultCount} Verbindungen anzeigen`
              : 'Keine Treffer — Suche anpassen'}
          </button>
        </div>
      </SheetContent>
    </Sheet>
  )
}
