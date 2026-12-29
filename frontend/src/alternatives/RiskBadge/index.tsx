import { type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { cn } from '@/internal/lib/utils'

export type BadgeVariant = 'riskant' | 'schnellste' | 'stabilste' | 'nur-db' | 'neutral'

const variantStyles: Record<BadgeVariant, string> = {
  riskant: 'bg-warn-soft text-warn border-transparent',
  schnellste: 'bg-accent text-accent-ink border-transparent',
  stabilste: 'bg-accent-soft text-accent border-transparent',
  'nur-db': 'bg-bg-subtle text-text-muted border-border-subtle',
  neutral: 'bg-bg-subtle text-text-muted border-border-subtle',
}

interface RiskBadgeProps {
  variant: BadgeVariant
  children?: ReactNode
  className?: string | undefined
  'aria-label'?: string | undefined
}

export function RiskBadge({
  variant,
  children,
  className,
  'aria-label': ariaLabel,
}: RiskBadgeProps) {
  const { t } = useTranslation()

  const defaultLabel =
    variant === 'riskant'
      ? t('alternatives.badges.riskant', { defaultValue: 'Riskant' })
      : variant === 'schnellste'
        ? t('alternatives.badges.schnellste', { defaultValue: 'Schnellste' })
        : variant === 'stabilste'
          ? t('alternatives.badges.stabilste', { defaultValue: 'Am stabilsten' })
          : variant === 'nur-db'
            ? t('alternatives.badges.nurDb', { defaultValue: 'Nur DB' })
            : ''

  return (
    <span
      aria-label={ariaLabel}
      className={cn(
        'inline-flex items-center gap-[4px] h-6 px-[8px] rounded-badge',
        'text-[12.5px] font-semibold border',
        variantStyles[variant],
        className
      )}
    >
      {children ?? defaultLabel}
    </span>
  )
}
