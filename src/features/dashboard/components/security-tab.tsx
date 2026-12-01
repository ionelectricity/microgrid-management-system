import { formatDistanceToNow } from 'date-fns'
import {
  IconDoor,
  IconDroplet,
  IconFlame,
  IconShieldCheck,
  IconShieldExclamation,
} from '@tabler/icons-react'
import {
  securityPoints,
  type SecurityKind,
  type SecurityPoint,
} from '@/api/catalog'
import { useLive, usePoint } from '@/api/live'
import { useSite } from '@/api/queries'
import { Badge } from '@/components/ui/badge'
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from '@/components/ui/card'

const icon: Record<SecurityKind, typeof IconDoor> = {
  door: IconDoor,
  leak: IconDroplet,
  smoke: IconFlame,
  fire: IconFlame,
  other: IconShieldExclamation,
}

const word: Record<SecurityKind, [string, string]> = {
  door: ['Closed', 'Open'],
  leak: ['Dry', 'Leak'],
  smoke: ['Clear', 'Smoke'],
  fire: ['Clear', 'Fire alarm'],
  other: ['Normal', 'Active'],
}

function Tile({ p }: { p: SecurityPoint }) {
  const s = usePoint(p.meta.key)
  const Icon = icon[p.kind]
  const active = s?.value === true
  const unknown = !s || s.quality === 'stale' || s.quality === 'bad'
  return (
    <Card
      data-testid={`security-${p.meta.key}`}
      className={active ? 'border-red-600' : undefined}
    >
      <CardContent className='flex items-center gap-3 p-4'>
        <Icon
          className={active ? 'text-red-600' : 'text-muted-foreground'}
          size={28}
          aria-hidden
        />
        <div className='min-w-0 flex-1'>
          <p className='truncate text-sm font-medium'>
            {p.meta.name ?? p.meta.key}
          </p>
          <p className='truncate text-xs text-muted-foreground'>{p.meta.key}</p>
        </div>
        {unknown ? (
          <Badge variant='outline'>{s?.quality ?? 'no value'}</Badge>
        ) : (
          <Badge variant={active ? 'destructive' : 'default'}>
            {word[p.kind][active ? 1 : 0]}
          </Badge>
        )}
      </CardContent>
    </Card>
  )
}

// SecurityTab shows the physical security of the site: doors, water
// leaks, smoke and fire contacts, and their alarms.
export function SecurityTab() {
  const site = useSite()
  const points = securityPoints(site.data?.points ?? [])
  const live = useLive((s) => s.points)
  const alarms = useLive((s) => s.alarms)
  const keys = new Set(points.map((p) => p.meta.key))
  const related = alarms.filter((a) => keys.has(a.point))
  const activeCount = points.filter(
    (p) => live[p.meta.key]?.value === true
  ).length
  const order: SecurityKind[] = ['fire', 'smoke', 'leak', 'door', 'other']
  const sorted = [...points].sort(
    (a, b) =>
      Number(live[b.meta.key]?.value === true) -
        Number(live[a.meta.key]?.value === true) ||
      order.indexOf(a.kind) - order.indexOf(b.kind) ||
      a.meta.key.localeCompare(b.meta.key)
  )
  return (
    <div className='space-y-4'>
      <Card>
        <CardHeader className='flex flex-row items-center gap-3 space-y-0'>
          {activeCount === 0 ? (
            <IconShieldCheck
              className='text-emerald-600'
              size={32}
              aria-hidden
            />
          ) : (
            <IconShieldExclamation
              className='text-red-600'
              size={32}
              aria-hidden
            />
          )}
          <div>
            <CardTitle>
              {activeCount === 0
                ? 'All contacts normal'
                : `${activeCount} contact${activeCount === 1 ? '' : 's'} active`}
            </CardTitle>
            <CardDescription>
              {points.length} security contacts · {related.length} alarm
              {related.length === 1 ? '' : 's'} in the list
            </CardDescription>
          </div>
        </CardHeader>
        {related.length > 0 && (
          <CardContent className='space-y-2'>
            {related.map((a) => (
              <div
                key={a.key}
                className='flex items-center justify-between gap-2 text-sm'
              >
                <span>{a.message}</span>
                <span className='text-xs text-muted-foreground'>
                  {a.state.replace('_', ' ')} ·{' '}
                  {formatDistanceToNow(new Date(a.raisedAt), {
                    addSuffix: true,
                  })}
                </span>
              </div>
            ))}
          </CardContent>
        )}
      </Card>
      {points.length === 0 ? (
        <p className='text-sm text-muted-foreground'>
          No security contacts: boolean points whose quantity names a door,
          leak, smoke or fire contact show here.
        </p>
      ) : (
        <div className='grid gap-3 sm:grid-cols-2 lg:grid-cols-3'>
          {sorted.map((p) => (
            <Tile key={p.meta.key} p={p} />
          ))}
        </div>
      )}
    </div>
  )
}
