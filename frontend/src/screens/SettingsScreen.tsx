import { useTranslation } from 'react-i18next'
import { useNavigate } from 'react-router-dom'
import { useTheme } from 'next-themes'
import { SubAppBar } from '@/components/SubAppBar'
import { Switch } from '@/components/ui/switch'
import { useInstallStore, type JourneyFilters } from '@/store/installStore'

const THEME_OPTIONS = [
  { key: 'system', labelKey: 'settings.themeSystem' },
  { key: 'light', labelKey: 'settings.themeLight' },
  { key: 'dark', labelKey: 'settings.themeDark' },
] as const

const TRANSFER_OPTIONS: Array<{ label: string; value: number | null }> = [
  { label: '0', value: 0 },
  { label: '1', value: 1 },
  { label: '2', value: 2 },
  { label: '3', value: 3 },
  { label: 'egal', value: null },
]

const SAFETY_OPTIONS: Array<{ labelKey: string; value: JourneyFilters['safetyLevel'] }> = [
  { labelKey: 'settings.safetyAggressive', value: 'aggressive' },
  { labelKey: 'settings.safetyNormal', value: 'normal' },
  { labelKey: 'settings.safetyCautious', value: 'cautious' },
]

const LANGUAGES = [
  { code: 'de', label: 'Deutsch' },
  { code: 'en', label: 'English' },
] as const

export function SettingsScreen() {
  const { t, i18n } = useTranslation()
  const navigate = useNavigate()
  const { theme = 'system', setTheme } = useTheme()
  const { filters, setFilters } = useInstallStore()

  function handleLanguageChange(code: 'de' | 'en') {
    void i18n.changeLanguage(code)
    try {
      localStorage.setItem('vb-lang', code)
    } catch {
      // Ignore storage access errors
    }
  }

  return (
    <div data-testid="settings-screen" className="min-h-screen bg-bg-app pb-10">
      <SubAppBar eyebrow={t('settings.eyebrow')} showSettings={false} />

      <div className="px-4 mt-3 flex flex-col gap-5">
        {/* Appearance */}
        <section className="bg-bg-card rounded-card border border-border-subtle shadow-card p-4 flex flex-col gap-3">
          <h2 className="font-display font-semibold text-[16px] text-text-primary">
            {t('settings.appearance')}
          </h2>
          <div className="flex gap-2">
            {THEME_OPTIONS.map(({ key, labelKey }) => {
              const active = theme === key
              return (
                <button
                  key={key}
                  type="button"
                  aria-pressed={active}
                  onClick={() => setTheme(key)}
                  className={`flex-1 h-10 rounded-btn border-[1.5px] text-[13.5px] font-semibold transition-colors duration-fast ${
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
        </section>

        {/* Default Routing Filters */}
        <section className="bg-bg-card rounded-card border border-border-subtle shadow-card p-4 flex flex-col gap-4">
          <h2 className="font-display font-semibold text-[16px] text-text-primary">
            {t('settings.routing')}
          </h2>

          <div className="flex items-start gap-3">
            <div className="flex-1">
              <div className="text-[14.5px] font-semibold text-text-primary">
                {t('settings.dbOnly')}
              </div>
              <p className="text-text-muted text-[12.5px] leading-[1.4] mt-[2px]">
                {t('settings.dbOnlySub')}
              </p>
            </div>
            <Switch
              checked={filters.dbOnly}
              onCheckedChange={(v) => setFilters({ dbOnly: v })}
              aria-label={t('settings.dbOnly')}
            />
          </div>

          <hr className="border-border-subtle" />

          <div className="flex flex-col gap-2">
            <span className="text-[14px] font-semibold text-text-primary">
              {t('settings.maxTransfers')}
            </span>
            <div className="flex gap-2">
              {TRANSFER_OPTIONS.map(({ label, value }) => {
                const active = filters.maxTransfers === value
                const display = value === null ? t('settings.anyTransfers') : label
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
                    {display}
                  </button>
                )
              })}
            </div>
          </div>

          <hr className="border-border-subtle" />

          <div className="flex flex-col gap-2">
            <span className="text-[14px] font-semibold text-text-primary">
              {t('settings.safetyLevel')}
            </span>
            <div className="flex gap-2">
              {SAFETY_OPTIONS.map(({ labelKey, value }) => {
                const active = filters.safetyLevel === value
                return (
                  <button
                    key={value}
                    type="button"
                    aria-pressed={active}
                    onClick={() => setFilters({ safetyLevel: value })}
                    className={`flex-1 h-10 px-2 rounded-btn border-[1.5px] text-[12.5px] font-semibold transition-colors duration-fast ${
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
        </section>

        {/* Language */}
        <section className="bg-bg-card rounded-card border border-border-subtle shadow-card p-4 flex flex-col gap-3">
          <h2 className="font-display font-semibold text-[16px] text-text-primary">
            {t('settings.language')}
          </h2>
          <div className="flex gap-2">
            {LANGUAGES.map(({ code, label }) => {
              const active = i18n.language.startsWith(code)
              return (
                <button
                  key={code}
                  type="button"
                  aria-pressed={active}
                  onClick={() => handleLanguageChange(code)}
                  className={`flex-1 h-10 rounded-btn border-[1.5px] text-[13.5px] font-semibold transition-colors duration-fast ${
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
        </section>

        {/* About */}
        <section className="bg-bg-subtle rounded-card p-4 flex flex-col gap-1">
          <h2 className="text-[13.5px] font-semibold text-text-primary">{t('settings.about')}</h2>
          <p className="text-[12.5px] text-text-muted leading-[1.45]">{t('settings.aboutBody')}</p>
        </section>

        <button
          type="button"
          onClick={() => void navigate('/')}
          className="self-center text-accent text-[14px] font-medium underline"
        >
          Zur Startseite
        </button>
      </div>
    </div>
  )
}
