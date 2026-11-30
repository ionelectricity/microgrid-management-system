import { useMemo, useRef, useState } from 'react'
import { Link } from '@tanstack/react-router'
import { formatValue } from '@/api/format'
import { useLive } from '@/api/live'
import { useFloorPlans, useSite } from '@/api/queries'
import type {
  Alarm,
  DeviceHealth,
  FloorMarker,
  FloorPlan,
  PointMeta,
  PointState,
} from '@/api/types'
import { useHasRole } from '@/hooks/use-role'
import { toast } from '@/hooks/use-toast'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from '@/components/ui/card'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Textarea } from '@/components/ui/textarea'
import {
  Tooltip,
  TooltipContent,
  TooltipProvider,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import { Header } from '@/components/layout/header'
import { Main } from '@/components/layout/main'
import { ProfileDropdown } from '@/components/profile-dropdown'
import { Search } from '@/components/search'
import { ThemeSwitch } from '@/components/theme-switch'

type MarkerState = 'critical' | 'warning' | 'nodata' | 'ok'

const stateStyle: Record<MarkerState, string> = {
  critical: 'bg-red-600',
  warning: 'bg-amber-500',
  nodata: 'bg-slate-400',
  ok: 'bg-emerald-600',
}

const stateText: Record<MarkerState, string> = {
  critical: 'critical alarm',
  warning: 'warning',
  nodata: 'no current value',
  ok: 'normal',
}

function deviceOf(key: string) {
  return key.slice(0, key.indexOf('/'))
}

// markerState colours a marker: its worst open alarm, then whether every
// point has a current value and its device is communicating.
function markerState(
  m: FloorMarker,
  alarms: Alarm[],
  points: Record<string, PointState | undefined>,
  devices: Map<string, DeviceHealth>
): { state: MarkerState; alarms: Alarm[] } {
  const mine = alarms.filter(
    (a) =>
      a.state !== 'closed' &&
      (m.points.includes(a.point) ||
        (!!m.device && deviceOf(a.point) === m.device))
  )
  const active = mine.filter(
    (a) => a.state === 'active_unacked' || a.state === 'active_acked'
  )
  if (active.some((a) => a.severity === 'critical'))
    return { state: 'critical', alarms: mine }
  if (active.length > 0) return { state: 'warning', alarms: mine }
  const dev = m.device ? devices.get(m.device) : undefined
  const down = !!dev && dev.status !== 'ok' && dev.status !== 'degraded'
  const stale = m.points.some((k) => {
    const p = points[k]
    return !p || p.quality === 'stale' || p.quality === 'bad'
  })
  return { state: down || stale ? 'nodata' : 'ok', alarms: mine }
}

function show(p: PointState | undefined, meta: PointMeta | undefined) {
  if (!p || p.value === null) return '—'
  if (typeof p.value === 'boolean') {
    const bad = /leak|smoke|door|fire|fault|alarm/i.test(
      `${meta?.key ?? ''} ${meta?.name ?? ''}`
    )
    return p.value ? (bad ? 'ACTIVE' : 'on') : bad ? 'clear' : 'off'
  }
  if (typeof p.value === 'number') {
    const a = Math.abs(p.value)
    return formatValue(
      { ...p, unit: p.unit ?? meta?.unit },
      a >= 100 || Number.isInteger(p.value) ? 0 : 1
    )
  }
  return String(p.value)
}

function MarkerDetail({
  m,
  metas,
  points,
  dev,
  alarms,
}: {
  m: FloorMarker
  metas: Map<string, PointMeta>
  points: Record<string, PointState | undefined>
  dev?: DeviceHealth
  alarms: Alarm[]
}) {
  return (
    <div className='space-y-1 text-sm'>
      <p className='font-medium'>{m.label ?? m.points[0] ?? m.device}</p>
      {dev && (
        <p className='text-xs text-muted-foreground'>
          {dev.name}: {dev.status === 'ok' ? 'communicating' : dev.status}
        </p>
      )}
      {m.points.map((k) => (
        <div key={k} className='flex justify-between gap-4'>
          <span className='text-muted-foreground'>
            {metas.get(k)?.name ?? k}
          </span>
          <span className='tabular-nums'>
            {show(points[k], metas.get(k))}
            {points[k]?.quality === 'stale' ? ' (stale)' : ''}
          </span>
        </div>
      ))}
      {alarms.map((a) => (
        <p
          key={a.key}
          className={
            a.severity === 'critical' ? 'text-red-600' : 'text-amber-600'
          }
        >
          {a.name}: {a.message}
        </p>
      ))}
    </div>
  )
}

function Plan({ plan, placing }: { plan: FloorPlan; placing: boolean }) {
  const site = useSite()
  const points = useLive((s) => s.points)
  const alarms = useLive((s) => s.alarms)
  const devices = useLive((s) => s.devices)
  const [selected, setSelected] = useState<number | undefined>()
  const [added, setAdded] = useState<{ x: number; y: number }[]>([])
  const [cursor, setCursor] = useState<{ x: number; y: number }>()
  const box = useRef<HTMLDivElement>(null)
  const metas = useMemo(
    () => new Map((site.data?.points ?? []).map((m) => [m.key, m])),
    [site.data]
  )
  const byID = useMemo(() => new Map(devices.map((d) => [d.id, d])), [devices])
  const at = (e: React.MouseEvent) => {
    const r = box.current?.getBoundingClientRect()
    if (!r) return undefined
    return {
      x: Math.round(((e.clientX - r.left) / r.width) * plan.width),
      y: Math.round(((e.clientY - r.top) / r.height) * plan.height),
    }
  }
  const yaml = added
    .map((a) => `      - { x: ${a.x}, y: ${a.y}, label: Marker, points: [] }`)
    .join('\n')
  const sel = selected !== undefined ? plan.markers[selected] : undefined
  const selState = sel ? markerState(sel, alarms, points, byID) : undefined
  return (
    <div className='grid gap-4 lg:grid-cols-[1fr_20rem]'>
      <Card>
        <CardContent className='p-2'>
          <TooltipProvider delayDuration={100}>
            <div
              ref={box}
              className={`relative w-full overflow-hidden rounded ${placing ? 'cursor-crosshair' : ''}`}
              style={{ aspectRatio: `${plan.width} / ${plan.height}` }}
              onClick={(e) => {
                if (!placing) return
                const p = at(e)
                if (p) setAdded((a) => [...a, p])
              }}
              onMouseMove={(e) => placing && setCursor(at(e))}
              data-testid={`floorplan-${plan.id}`}
            >
              <img
                src={plan.image}
                alt={plan.name}
                className='absolute inset-0 h-full w-full select-none'
                draggable={false}
              />
              {plan.markers.map((m, i) => {
                const { state } = markerState(m, alarms, points, byID)
                const first = m.points[0]
                return (
                  <Tooltip key={i}>
                    <TooltipTrigger asChild>
                      <button
                        type='button'
                        className='absolute flex -translate-x-1/2 -translate-y-1/2 items-center gap-1 rounded-full bg-background/90 py-0.5 pl-0.5 pr-2 text-xs shadow ring-1 ring-border focus:outline-none focus-visible:ring-2 focus-visible:ring-ring'
                        style={{
                          left: `${(m.x / plan.width) * 100}%`,
                          top: `${(m.y / plan.height) * 100}%`,
                        }}
                        onClick={(e) => {
                          e.stopPropagation()
                          setSelected(i === selected ? undefined : i)
                        }}
                        aria-label={`${m.label ?? first ?? m.device}: ${stateText[state]}`}
                        data-testid={`marker-${i}`}
                        data-state={state}
                      >
                        <span
                          className={`inline-block h-3 w-3 rounded-full ${stateStyle[state]} ${state === 'critical' ? 'animate-pulse' : ''}`}
                        />
                        <span className='tabular-nums'>
                          {first ? show(points[first], metas.get(first)) : ''}
                          {!first && m.label ? m.label : ''}
                        </span>
                      </button>
                    </TooltipTrigger>
                    <TooltipContent>
                      <MarkerDetail
                        m={m}
                        metas={metas}
                        points={points}
                        dev={m.device ? byID.get(m.device) : undefined}
                        alarms={markerState(m, alarms, points, byID).alarms}
                      />
                    </TooltipContent>
                  </Tooltip>
                )
              })}
              {added.map((a, i) => (
                <span
                  key={`new-${i}`}
                  className='pointer-events-none absolute h-3 w-3 -translate-x-1/2 -translate-y-1/2 rounded-full bg-blue-600 ring-2 ring-white'
                  style={{
                    left: `${(a.x / plan.width) * 100}%`,
                    top: `${(a.y / plan.height) * 100}%`,
                  }}
                />
              ))}
            </div>
          </TooltipProvider>
        </CardContent>
      </Card>
      <div className='space-y-4'>
        <Card>
          <CardHeader className='pb-2'>
            <CardTitle className='text-sm font-medium'>
              {sel ? (sel.label ?? 'Marker') : 'Markers'}
            </CardTitle>
            <CardDescription>
              {sel && selState
                ? stateText[selState.state]
                : 'Hover a marker for its values; click it to keep them here'}
            </CardDescription>
          </CardHeader>
          <CardContent className='space-y-2'>
            {sel && selState ? (
              <>
                <MarkerDetail
                  m={sel}
                  metas={metas}
                  points={points}
                  dev={sel.device ? byID.get(sel.device) : undefined}
                  alarms={selState.alarms}
                />
                {selState.alarms.length > 0 && (
                  <Button size='sm' variant='outline' asChild>
                    <Link to='/alarms'>Open the alarms</Link>
                  </Button>
                )}
              </>
            ) : (
              <div className='flex flex-wrap gap-2 text-xs'>
                {(Object.keys(stateText) as MarkerState[]).map((s) => (
                  <span key={s} className='flex items-center gap-1'>
                    <span
                      className={`inline-block h-3 w-3 rounded-full ${stateStyle[s]}`}
                    />
                    {stateText[s]}
                  </span>
                ))}
              </div>
            )}
          </CardContent>
        </Card>
        {placing && (
          <Card>
            <CardHeader className='pb-2'>
              <CardTitle className='text-sm font-medium'>New markers</CardTitle>
              <CardDescription>
                Click the plan to place markers, then add their points and paste
                them under this plan's markers in config.yaml.
                {cursor ? ` Cursor at x ${cursor.x}, y ${cursor.y}.` : ''}
              </CardDescription>
            </CardHeader>
            <CardContent className='space-y-2'>
              <Textarea
                readOnly
                value={yaml}
                rows={Math.max(3, added.length)}
                className='font-mono text-xs'
                aria-label='Markers as YAML'
                placeholder='Click the plan…'
              />
              <div className='flex gap-2'>
                <Button
                  size='sm'
                  variant='outline'
                  disabled={added.length === 0}
                  onClick={() => {
                    void navigator.clipboard
                      ?.writeText(yaml)
                      .then(() => toast({ title: 'Copied' }))
                      .catch(() =>
                        toast({
                          variant: 'destructive',
                          title: 'Copy the text by hand',
                        })
                      )
                  }}
                >
                  Copy YAML
                </Button>
                <Button
                  size='sm'
                  variant='ghost'
                  disabled={added.length === 0}
                  onClick={() => setAdded([])}
                >
                  Clear
                </Button>
              </div>
            </CardContent>
          </Card>
        )}
      </div>
    </div>
  )
}

// FloorPlans draws the site's plans with live markers: each coloured by its
// worst open alarm, and grey when a value is missing or its device does
// not answer.
export default function FloorPlans() {
  const plans = useFloorPlans()
  const canPlace = useHasRole('maintenance')
  const [id, setID] = useState<string>()
  const [placing, setPlacing] = useState(false)
  const list = plans.data ?? []
  const plan = list.find((p) => p.id === id) ?? list[0]
  return (
    <>
      <Header>
        <Search />
        <div className='ml-auto flex items-center space-x-4'>
          <ThemeSwitch />
          <ProfileDropdown />
        </div>
      </Header>
      <Main>
        <div className='mb-4 flex flex-wrap items-end justify-between gap-4'>
          <div>
            <h1 className='text-2xl font-light tracking-tight'>Floor plan</h1>
            <p className='text-muted-foreground'>
              Where the sensors and devices are, and how they are now.
            </p>
          </div>
          <div className='flex items-center gap-2'>
            {list.length > 1 && (
              <Select value={plan?.id} onValueChange={setID}>
                <SelectTrigger className='w-48' aria-label='Plan'>
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  {list.map((p) => (
                    <SelectItem key={p.id} value={p.id}>
                      {p.name}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            )}
            {canPlace && plan && (
              <Button
                variant={placing ? 'default' : 'outline'}
                onClick={() => setPlacing(!placing)}
              >
                {placing ? 'Done placing' : 'Place markers'}
              </Button>
            )}
          </div>
        </div>
        {plans.isError && (
          <p className='text-sm text-destructive'>
            The floor plans could not be loaded.
          </p>
        )}
        {plans.data && list.length === 0 && (
          <Card>
            <CardContent className='p-6 text-sm text-muted-foreground'>
              No floor plans: add an SVG or a picture of the site under
              floorplans in config.yaml, with its width, height and markers.{' '}
              <Badge variant='outline'>floorplans</Badge>
            </CardContent>
          </Card>
        )}
        {plan && <Plan key={plan.id} plan={plan} placing={placing} />}
      </Main>
    </>
  )
}
