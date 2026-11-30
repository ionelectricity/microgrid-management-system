import type { Limits, PointState } from './types'

// formatValue writes a live value with its unit, or a dash when unknown.
export function formatValue(p: PointState | undefined, digits = 1) {
  if (!p || p.value === null || p.value === undefined) return '—'
  if (typeof p.value === 'number') {
    const unit = p.unit ? (p.unit === '%' ? '%' : ` ${p.unit}`) : ''
    return `${p.value.toFixed(digits)}${unit}`
  }
  return String(p.value)
}

// formatLimits describes the alarm limits of a point in a short line.
export function formatLimits(
  high: Limits | undefined,
  low: Limits | undefined,
  unit = ''
) {
  const u = unit === '%' ? '%' : unit ? ` ${unit}` : ''
  const parts: string[] = []
  if (high?.warning !== undefined) parts.push(`warn ≥ ${high.warning}${u}`)
  if (high?.critical !== undefined) parts.push(`crit ≥ ${high.critical}${u}`)
  if (low?.warning !== undefined) parts.push(`warn ≤ ${low.warning}${u}`)
  if (low?.critical !== undefined) parts.push(`crit ≤ ${low.critical}${u}`)
  return parts.join(' · ')
}
