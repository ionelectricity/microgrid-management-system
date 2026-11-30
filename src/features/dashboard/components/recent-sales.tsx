import { formatDistanceToNow } from 'date-fns'
import { Link } from '@tanstack/react-router'
import { useLive } from '@/api/live'
import type { Alarm } from '@/api/types'
import { Badge } from '@/components/ui/badge'

const stateLabel: Record<Alarm['state'], string> = {
  active_unacked: 'New',
  active_acked: 'Acknowledged',
  cleared_unacked: 'Cleared, not acknowledged',
  shelved: 'Shelved',
  closed: 'Closed',
}

// RecentAlarms lists the first alarms of the live alarm list.
export function RecentAlarms() {
  const alarms = useLive((s) => s.alarms)
  if (alarms.length === 0) {
    return <p className='text-sm text-muted-foreground'>No alarms.</p>
  }
  return (
    <div className='space-y-5'>
      {alarms.slice(0, 6).map((a) => (
        <div key={a.key} className='flex items-start gap-3'>
          <span
            aria-hidden
            className={`mt-1.5 h-2.5 w-2.5 shrink-0 rounded-full ${a.severity === 'critical' ? 'bg-red-600' : 'bg-amber-500'}`}
          />
          <div className='min-w-0 flex-1 space-y-1'>
            <p className='text-sm font-medium leading-snug'>{a.message}</p>
            <p className='text-xs text-muted-foreground'>
              {stateLabel[a.state]} ·{' '}
              {formatDistanceToNow(new Date(a.raisedAt), { addSuffix: true })}
            </p>
          </div>
          <Badge
            variant={a.severity === 'critical' ? 'destructive' : 'outline'}
          >
            {a.severity}
          </Badge>
        </div>
      ))}
      {alarms.length > 6 && (
        <Link to='/alarms' className='text-sm underline underline-offset-4'>
          All {alarms.length} alarms
        </Link>
      )}
    </div>
  )
}
