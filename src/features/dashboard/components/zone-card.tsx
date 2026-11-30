import { formatLimits, formatValue } from '@/api/format'
import { usePoint } from '@/api/live'
import type { AlarmRule, Zone } from '@/api/types'
import { Badge } from '@/components/ui/badge'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'

const kindLabel: Record<string, string> = {
  cold_aisle: 'Cold aisle',
  hot_aisle: 'Hot aisle',
  room: 'Room',
  rack: 'Rack',
  outdoor: 'Outdoor',
  plant: 'Plant',
}

interface Props {
  zone: Zone
  limits: Record<string, AlarmRule[] | undefined>
}

// ZoneCard shows a zone's live temperature, humidity and dew point, with
// the alarm limits of its temperature.
export function ZoneCard({ zone, limits }: Props) {
  const t = usePoint(zone.keys.temperature) ?? zone.points.temperature
  const rh = usePoint(zone.keys.humidity) ?? zone.points.humidity
  const dew = usePoint(zone.keys.dew_point) ?? zone.points.dew_point
  const rule = zone.keys.temperature
    ? limits[zone.keys.temperature]?.[0]
    : undefined
  const stale = [t, rh].some(
    (p) => p && (p.quality === 'stale' || p.quality === 'bad')
  )
  return (
    <Card>
      <CardHeader className='flex flex-row items-center justify-between space-y-0 pb-2'>
        <CardTitle className='text-sm font-medium'>{zone.name}</CardTitle>
        <span className='text-xs text-muted-foreground'>
          {kindLabel[zone.kind] ?? zone.kind}
        </span>
      </CardHeader>
      <CardContent>
        <div className='flex items-baseline gap-2'>
          <span className='text-2xl font-light tabular-nums'>
            {formatValue(t, 1)}
          </span>
          {stale && <Badge variant='destructive'>stale</Badge>}
        </div>
        <p className='text-sm tabular-nums text-muted-foreground'>
          {formatValue(rh, 0)} RH · dew point {formatValue(dew, 1)}
        </p>
        {rule && (
          <p className='mt-1 text-xs text-muted-foreground'>
            Alarm: {formatLimits(rule.high, rule.low, t?.unit)}
          </p>
        )}
      </CardContent>
    </Card>
  )
}
