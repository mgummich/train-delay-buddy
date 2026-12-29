import * as z from 'zod/mini'

export const journeyIdSchema = z.string().check(z.regex(/^jrn_[0-9a-z]{12,26}$/))

const stationSchema = z.object({
  id: z.string(),
  name: z.string(),
})

export const stationsResponseSchema = z.object({
  stations: z.array(stationSchema),
})

export const trainResponseSchema = z.object({
  trainNumber: z.string(),
  date: z.string(),
  origin: stationSchema,
  destination: stationSchema,
  stops: z.array(z.unknown()),
  status: z.enum(['planned', 'running', 'delayed', 'cancelled', 'unknown']),
})

const nextStepSchema = z.nullable(
  z.object({
    type: z.enum(['ride', 'transfer', 'disembark']),
    stationName: z.string(),
    stationId: z.string(),
    trainNumber: z.nullable(z.string()),
    platform: z.nullable(z.string()),
    departureTime: z.nullable(z.string()),
    bufferMinutes: z.nullable(z.int()),
  })
)

export const journeySummarySchema = z.object({
  eta: z.string(),
  status: z.enum(['ok', 'critical', 'failed']),
  timeGainVsOriginalMinutes: z.nullable(z.number()),
  timeGainVsCurrentRouteMinutes: z.nullable(z.number()),
  minTransferBufferMinutes: z.nullable(z.number()),
  criticalTransfer: z.boolean(),
  alternativeAvailable: z.boolean(),
  dataConfidence: z.enum(['high', 'low', 'unavailable']),
  nextStep: nextStepSchema,
  dataFetchedAt: z.string(),
  lastUpdatedAt: z.string(),
})

export type JourneySummary = z.infer<typeof journeySummarySchema>
export type NextStep = NonNullable<z.infer<typeof nextStepSchema>>

interface SafeParseSchema<T> {
  safeParse(
    data: unknown
  ): { success: true; data: T } | { success: false; error: { issues: unknown[] } }
}

/**
 * Parse API response through schema. On failure: log the drift and return
 * raw data — never throw, because crashing a live journey is worse than
 * showing slightly stale data.
 */
export function safeParse<T>(schema: SafeParseSchema<T>, data: unknown): T {
  const result = schema.safeParse(data)
  if (!result.success) {
    console.error('[API schema drift]', result.error.issues)
    return data as T
  }
  return result.data
}
