import { useMemo, useState } from 'react'
import {
  addDays,
  addMonths,
  differenceInHours,
  format,
  formatDistanceToNow,
  startOfDay,
  startOfMonth,
  startOfYear,
} from 'date-fns'
import {
  Bar,
  BarChart,
  CartesianGrid,
  Legend,
  Line,
  LineChart,
  ReferenceLine,
  ResponsiveContainer,
  Tooltip,
  XAxis,
  YAxis,
} from 'recharts'
import { energyCsvUrl } from '@/api/client'
import { useEnergy, usePlans, useTariffs } from '@/api/queries'
import type {
  EnergyResult,
  EnergySeries,
  EnergyStep,
  PlanStatus,
  TariffsInfo,
} from '@/api/types'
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
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import { Header } from '@/components/layout/header'
import { Main } from '@/components/layout/main'
import { ProfileDropdown } from '@/components/profile-dropdown'
import { Search } from '@/components/search'
import { ThemeSwitch } from '@/components/theme-switch'

// The groups of the energy accounting, in the order they are shown, with
// what their main and return directions mean.
const groups: {
  id: string
  name: string
  main: string
  ret?: string
  color: string
  retColor?: string
}[] = [
  {
    id: 'grid',
    name: 'Grid',
    main: 'imported',
    ret: 'exported',
    color: '#dc2626',
    retColor: '#16a34a',
  },
  { id: 'pv', name: 'PV', main: 'produced', color: '#eab308' },
  {
    id: 'battery',
    name: 'Battery',
    main: 'charged',
    ret: 'discharged',
    color: '#2563eb',
    retColor: '#60a5fa',
  },
  { id: 'home', name: 'Consumption', main: 'used', color: '#7c3aed' },
  { id: 'facility', name: 'Facility', main: 'used', color: '#9333ea' },
  { id: 'it', name: 'IT load', main: 'used', color: '#0891b2' },
  { id: 'ev', name: 'EV charging', main: 'charged', color: '#0d9488' },
  { id: 'consumer', name: 'Consumers', main: 'used', color: '#ea580c' },
]

interface Range {
  id: string
  name: string
  from: () => Date
  to: () => Date
  step: EnergyStep
}

const ranges: Range[] = [
  {
    id: 'today',
    name: 'Today',
    from: () => startOfDay(new Date()),
    to: () => addDays(startOfDay(new Date()), 1),
    step: '15m',
  },
  {
    id: 'yesterday',
    name: 'Yesterday',
    from: () => addDays(startOfDay(new Date()), -1),
    to: () => startOfDay(new Date()),
    step: '1h',
  },
  {
    id: '7d',
    name: 'Last 7 days',
    from: () => addDays(startOfDay(new Date()), -6),
    to: () => addDays(startOfDay(new Date()), 1),
    step: '1d',
  },
  {
    id: 'month',
    name: 'This month',
    from: () => startOfMonth(new Date()),
    to: () => addMonths(startOfMonth(new Date()), 1),
    step: '1d',
  },
  {
    id: 'last-month',
    name: 'Last month',
    from: () => addMonths(startOfMonth(new Date()), -1),
    to: () => startOfMonth(new Date()),
    step: '1d',
  },
  {
    id: 'year',
    name: 'This year',
    from: () => startOfYear(new Date()),
    to: () => addMonths(startOfYear(new Date()), 12),
    step: '1mo',
  },
]

const steps: { id: EnergyStep; name: string; maxDays: number }[] = [
  { id: '15m', name: '15 minutes', maxDays: 93 },
  { id: '1h', name: 'Hours', maxDays: 400 },
  { id: '1d', name: 'Days', maxDays: 3700 },
  { id: '1mo', name: 'Months', maxDays: 3700 },
]

function kwh(v: number | undefined) {
  if (v === undefined) return '—'
  const a = Math.abs(v)
  return `${v.toFixed(a >= 100 ? 0 : a >= 10 ? 1 : 2)} kWh`
}

function money(v: number | undefined, currency?: string) {
  if (v === undefined) return '—'
  return `${v.toFixed(2)} ${currency ?? ''}`.trim()
}

function tickFormat(step: EnergyStep) {
  return (ts: number) =>
    format(
      ts,
      step === '1mo'
        ? 'MMM yyyy'
        : step === '1d'
          ? 'dd MMM'
          : step === '1h'
            ? 'dd/MM HH:mm'
            : 'HH:mm'
    )
}

// chartRows turns the series into one row per bucket: each group's main
// direction up, its return direction down.
function chartRows(res: EnergyResult) {
  const rows = new Map<number, Record<string, number>>()
  for (const s of res.series) {
    for (const b of s.buckets) {
      const row = rows.get(b.ts) ?? { ts: b.ts }
      row[s.meter.group] = (row[s.meter.group] ?? 0) + b.energy
      if (b.returnEnergy) {
        const k = `${s.meter.group}-ret`
        row[k] = (row[k] ?? 0) - b.returnEnergy
      }
      rows.set(b.ts, row)
    }
  }
  return [...rows.values()]
    .sort((a, b) => a.ts - b.ts)
    .map((r) => {
      const out: Record<string, number> = { ts: r.ts }
      for (const [k, v] of Object.entries(r)) {
        if (k !== 'ts') out[k] = Math.round(v * 1000) / 1000
      }
      return out
    })
}

function EnergyChart({ res }: { res: EnergyResult }) {
  const rows = useMemo(() => chartRows(res), [res])
  const present = new Set(res.series.map((s) => s.meter.group))
  const withReturn = new Set(
    res.series.filter((s) => s.returnEnergy > 0).map((s) => s.meter.group)
  )
  if (rows.length === 0) {
    return (
      <p className='p-4 text-sm text-muted-foreground'>
        No energy in this range yet. A slot appears once its 15 minutes have
        begun.
      </p>
    )
  }
  return (
    <ResponsiveContainer width='100%' height={320}>
      <BarChart data={rows} stackOffset='sign'>
        <CartesianGrid strokeDasharray='3 3' className='stroke-muted' />
        <XAxis
          dataKey='ts'
          tickFormatter={tickFormat(res.step)}
          stroke='#888888'
          fontSize={12}
          tickLine={false}
          axisLine={false}
          minTickGap={24}
        />
        <YAxis
          stroke='#888888'
          fontSize={12}
          tickLine={false}
          axisLine={false}
          tickFormatter={(v: number) => `${v}`}
          label={{
            value: 'kWh',
            angle: -90,
            position: 'insideLeft',
            fontSize: 12,
          }}
        />
        <Tooltip
          labelFormatter={(ts: number) => format(ts, 'dd MMM yyyy HH:mm')}
          formatter={(v: number) => `${Math.abs(v).toFixed(3)} kWh`}
        />
        <Legend />
        <ReferenceLine y={0} stroke='#888888' />
        {groups.flatMap((g) => {
          if (!present.has(g.id)) return []
          const bars = [
            <Bar
              key={g.id}
              dataKey={g.id}
              name={`${g.name} ${g.main}`}
              stackId='e'
              fill={g.color}
              isAnimationActive={false}
            />,
          ]
          if (g.ret && withReturn.has(g.id))
            bars.push(
              <Bar
                key={`${g.id}-ret`}
                dataKey={`${g.id}-ret`}
                name={`${g.name} ${g.ret}`}
                stackId='e'
                fill={g.retColor}
                isAnimationActive={false}
              />
            )
          return bars
        })}
      </BarChart>
    </ResponsiveContainer>
  )
}

function coverage(s: EnergySeries) {
  let slots = 0
  let expected = 0
  let flagged = false
  for (const b of s.buckets) {
    slots += b.slots + (b.live ? 1 : 0)
    expected += b.expected
    flagged = flagged || !!b.partial || !!b.recovered
  }
  if (expected === 0) return { text: '—', flagged }
  return {
    text: `${Math.min(100, Math.round((100 * slots) / expected))} %`,
    flagged,
  }
}

function MeterTable({ res }: { res: EnergyResult }) {
  const order = (g: string) => {
    const i = groups.findIndex((x) => x.id === g)
    return i < 0 ? groups.length : i
  }
  const series = [...res.series]
    .filter((s) => s.meter.active || s.buckets.length > 0)
    .sort(
      (a, b) =>
        order(a.meter.group) - order(b.meter.group) ||
        a.meter.name.localeCompare(b.meter.name)
    )
  return (
    <Table>
      <TableHeader>
        <TableRow>
          <TableHead>Meter</TableHead>
          <TableHead>Group</TableHead>
          <TableHead className='text-right'>Energy</TableHead>
          <TableHead className='text-right'>Return</TableHead>
          <TableHead className='text-right'>Cost</TableHead>
          <TableHead className='text-right'>Slots</TableHead>
          <TableHead>Source</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {series.map((s) => {
          const c = coverage(s)
          const g = groups.find((x) => x.id === s.meter.group)
          return (
            <TableRow key={s.meter.id} data-testid={`meter-${s.meter.id}`}>
              <TableCell>
                <p>{s.meter.name}</p>
                <p className='text-xs text-muted-foreground'>{s.meter.id}</p>
              </TableCell>
              <TableCell>{g?.name ?? s.meter.group}</TableCell>
              <TableCell className='text-right tabular-nums'>
                {kwh(s.energy)}
              </TableCell>
              <TableCell className='text-right tabular-nums'>
                {g?.ret ? kwh(s.returnEnergy) : '—'}
              </TableCell>
              <TableCell className='text-right tabular-nums'>
                {s.meter.group === 'grid' ? money(s.cost, res.currency) : '—'}
              </TableCell>
              <TableCell
                className='text-right tabular-nums'
                title={
                  c.flagged
                    ? 'Some slots have a gap, or energy from before them (a counter read after a gap)'
                    : undefined
                }
              >
                {c.text}
                {c.flagged ? ' *' : ''}
              </TableCell>
              <TableCell className='text-xs'>
                {s.meter.energy || s.meter.returnEnergy
                  ? 'energy counters'
                  : 'power, integrated'}
                {s.meter.auto ? ' · found by name' : ''}
                {!s.meter.active ? (
                  <Badge variant='outline' className='ml-1'>
                    no longer read
                  </Badge>
                ) : null}
              </TableCell>
            </TableRow>
          )
        })}
      </TableBody>
    </Table>
  )
}

function Totals({ res }: { res: EnergyResult }) {
  const shown = groups.filter((g) => res.groups[g.id])
  if (shown.length === 0) return null
  return (
    <div className='grid gap-4 sm:grid-cols-2 lg:grid-cols-4'>
      {shown.map((g) => {
        const t = res.groups[g.id]
        return (
          <Card key={g.id} data-testid={`energy-total-${g.id}`}>
            <CardHeader className='pb-2'>
              <CardTitle className='text-sm font-medium'>{g.name}</CardTitle>
            </CardHeader>
            <CardContent className='space-y-1'>
              <p className='text-2xl font-light tabular-nums'>
                {kwh(t?.energy)}
              </p>
              <p className='text-xs text-muted-foreground'>
                {g.main}
                {g.ret ? ` · ${kwh(t?.returnEnergy)} ${g.ret}` : ''}
                {g.id === 'grid' && t?.cost !== undefined
                  ? ` · ${money(t.cost, res.currency)}`
                  : ''}
              </p>
            </CardContent>
          </Card>
        )
      })}
    </div>
  )
}

function TariffCard({ info }: { info: TariffsInfo }) {
  if (info.tariffs.length === 0) return null
  const rows = new Map<number, Record<string, number>>()
  const now = Date.now()
  for (const t of info.tariffs) {
    for (const r of t.rates) {
      // A step line: the price at the start and just before the end.
      const s = Math.max(new Date(r.start).getTime(), now - 15 * 60 * 1000)
      const e = new Date(r.end).getTime()
      for (const ts of [s, e - 1]) {
        const row = rows.get(ts) ?? { ts }
        row[t.kind] = r.value
        rows.set(ts, row)
      }
    }
  }
  const data = [...rows.values()].sort((a, b) => a.ts - b.ts)
  return (
    <Card data-testid='tariffs'>
      <CardHeader>
        <CardTitle>Tariffs</CardTitle>
        <CardDescription>
          {info.tariffs
            .map(
              (t) =>
                `${t.kind === 'grid' ? 'Grid' : 'Feed-in'}: ${
                  t.now !== undefined ? money(t.now, info.currency) : '—'
                }/kWh now${t.period ? ` (${t.period})` : ''}, ${
                  t.source === 'evcc'
                    ? `from evcc ${t.device ?? ''}`
                    : t.source === 'periods'
                      ? 'time of use'
                      : 'fixed'
                }`
            )
            .join(' · ')}
        </CardDescription>
      </CardHeader>
      <CardContent>
        {info.tariffs.some((t) => t.error) && (
          <p className='pb-2 text-sm text-destructive'>
            {info.tariffs
              .filter((t) => t.error)
              .map((t) => `${t.kind}: ${t.error}`)
              .join('; ')}
          </p>
        )}
        <ResponsiveContainer width='100%' height={200}>
          <LineChart data={data}>
            <CartesianGrid strokeDasharray='3 3' className='stroke-muted' />
            <XAxis
              dataKey='ts'
              type='number'
              domain={['dataMin', 'dataMax']}
              tickFormatter={(ts: number) => format(ts, 'HH:mm')}
              stroke='#888888'
              fontSize={12}
              tickLine={false}
              axisLine={false}
            />
            <YAxis
              stroke='#888888'
              fontSize={12}
              tickLine={false}
              axisLine={false}
              domain={[0, 'auto']}
            />
            <Tooltip
              labelFormatter={(ts: number) => format(ts, 'dd MMM HH:mm')}
              formatter={(v: number) =>
                `${v.toFixed(4)} ${info.currency ?? ''}/kWh`
              }
            />
            <Legend />
            <Line
              dataKey='grid'
              name='Grid'
              stroke='#dc2626'
              dot={false}
              isAnimationActive={false}
              connectNulls
            />
            <Line
              dataKey='feedin'
              name='Feed-in'
              stroke='#16a34a'
              dot={false}
              isAnimationActive={false}
              connectNulls
            />
          </LineChart>
        </ResponsiveContainer>
      </CardContent>
    </Card>
  )
}

function seconds(d: string) {
  // Go durations as the API writes them: 2h0m0s, 45m0s, 30s.
  const m = /^(?:(\d+)h)?(?:(\d+)m)?(?:([\d.]+)s)?$/.exec(d)
  if (!m) return 0
  return Number(m[1] ?? 0) * 3600 + Number(m[2] ?? 0) * 60 + Number(m[3] ?? 0)
}

function PlanRow({ p, currency }: { p: PlanStatus; currency?: string }) {
  const need = seconds(p.duration)
  const pct = need > 0 ? Math.min(100, (100 * p.ranSeconds) / need) : 0
  return (
    <TableRow data-testid={`plan-${p.id}`}>
      <TableCell>
        <p>{p.name}</p>
        <p className='text-xs text-muted-foreground'>
          {p.start}
          {p.stop ? ` · then ${p.stop}` : ''}
        </p>
      </TableCell>
      <TableCell className='text-xs'>
        {p.duration.replace(/0s$/, '').replace(/0m$/, '')} in the {p.prefer}{' '}
        {p.tariff === 'grid' ? 'grid' : 'feed-in'} slots
        {p.continuous ? ', in one stretch' : ''}, by {p.by} ({p.days.join(', ')}
        )
      </TableCell>
      <TableCell className='text-xs'>
        {p.target ? format(new Date(p.target), 'EEE dd MMM HH:mm') : '—'}
      </TableCell>
      <TableCell>
        <div className='h-2 w-24 rounded bg-muted' aria-hidden>
          <div
            className='h-2 rounded bg-emerald-600'
            style={{ width: `${pct}%` }}
          />
        </div>
        <p className='text-xs text-muted-foreground'>
          {Math.round(p.ranSeconds / 60)} of {Math.round(need / 60)} min
        </p>
      </TableCell>
      <TableCell className='text-xs'>
        {p.plan.length === 0
          ? 'nothing planned'
          : p.plan
              .map(
                (r) =>
                  `${format(new Date(r.start), 'HH:mm')}-${format(new Date(r.end), 'HH:mm')}`
              )
              .join(', ')}
        {p.preview ? ' (at today’s prices)' : ''}
        {p.averagePrice !== undefined
          ? ` · ${money(p.averagePrice, currency)}/kWh`
          : ''}
      </TableCell>
      <TableCell>
        {p.disabled ? (
          <Badge variant='outline'>disabled</Badge>
        ) : p.active ? (
          <Badge>running</Badge>
        ) : (
          <Badge variant='outline'>waiting</Badge>
        )}
        {p.last && (
          <p className='text-xs text-muted-foreground'>
            {p.last.action} {p.last.status}{' '}
            {formatDistanceToNow(new Date(p.last.at), { addSuffix: true })}
          </p>
        )}
      </TableCell>
    </TableRow>
  )
}

// Energy is the energy accounting: kWh per meter and 15-minute slot, with
// the grid's cost at the tariff of each slot, the tariffs ahead and the
// plans that run loads in their cheapest slots.
export default function Energy() {
  const [rangeID, setRangeID] = useState('today')
  const [stepID, setStepID] = useState<EnergyStep | ''>('')
  const range = ranges.find((r) => r.id === rangeID) ?? ranges[0]
  const params = useMemo(() => {
    const from = range.from()
    const to = range.to()
    const days = differenceInHours(to, from) / 24
    const fits = steps.find((s) => s.id === stepID && days <= s.maxDays)
    return {
      from: from.toISOString(),
      to: to.toISOString(),
      step: fits?.id ?? range.step,
    }
  }, [range, stepID])
  const energy = useEnergy(params)
  const tariffs = useTariffs()
  const plans = usePlans()
  const res = energy.data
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
            <h1 className='text-2xl font-light tracking-tight'>Energy</h1>
            <p className='text-muted-foreground'>
              Energy per meter in 15-minute slots, from the meters' counters or
              their power, with the grid's cost at each slot's tariff.
            </p>
          </div>
          <div className='flex flex-wrap items-center gap-2'>
            <Select value={rangeID} onValueChange={setRangeID}>
              <SelectTrigger className='w-40' aria-label='Range'>
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                {ranges.map((r) => (
                  <SelectItem key={r.id} value={r.id}>
                    {r.name}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
            <Select
              value={params.step}
              onValueChange={(v) => setStepID(v as EnergyStep)}
            >
              <SelectTrigger className='w-36' aria-label='Step'>
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                {steps.map((s) => (
                  <SelectItem key={s.id} value={s.id}>
                    {s.name}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
            <Button variant='outline' asChild>
              <a href={energyCsvUrl(params)} download>
                Download CSV
              </a>
            </Button>
          </div>
        </div>
        <div className='space-y-4'>
          {energy.isError && (
            <p className='text-sm text-destructive'>
              The energy could not be loaded.
            </p>
          )}
          {res && <Totals res={res} />}
          <Card>
            <CardHeader>
              <CardTitle>
                {format(new Date(params.from), 'dd MMM yyyy')} –{' '}
                {format(addDays(new Date(params.to), -1), 'dd MMM yyyy')}
              </CardTitle>
              <CardDescription>
                Main directions up, return directions (export, discharge) down;
                the slot in progress is included
              </CardDescription>
            </CardHeader>
            <CardContent>
              {res ? (
                <EnergyChart res={res} />
              ) : (
                <p className='p-4 text-sm text-muted-foreground'>Loading…</p>
              )}
            </CardContent>
          </Card>
          {res && (
            <Card>
              <CardHeader>
                <CardTitle>Meters</CardTitle>
                <CardDescription>
                  Found by point name (grid.power, pv.power, battery.power,
                  facility.power, a charge point's c1.power…) or configured
                  under energy.meters; * marks slots with a gap
                </CardDescription>
              </CardHeader>
              <CardContent>
                {res.series.length === 0 ? (
                  <p className='text-sm text-muted-foreground'>
                    No meters: devices with grid, PV, battery or consumption
                    points are found by name, or list them under energy.meters
                    in config.yaml.
                  </p>
                ) : (
                  <MeterTable res={res} />
                )}
              </CardContent>
            </Card>
          )}
          <div className='grid gap-4 lg:grid-cols-2'>
            {tariffs.data && <TariffCard info={tariffs.data} />}
            {(plans.data ?? []).length > 0 && (
              <Card className='lg:col-span-2' data-testid='plans'>
                <CardHeader>
                  <CardTitle>Plans</CardTitle>
                  <CardDescription>
                    Loads run in the cheapest (or dearest) slots before their
                    deadline, as evcc's planner picks them; every command is in
                    the command log
                  </CardDescription>
                </CardHeader>
                <CardContent>
                  <Table>
                    <TableHeader>
                      <TableRow>
                        <TableHead>Plan</TableHead>
                        <TableHead>Runs</TableHead>
                        <TableHead>Deadline</TableHead>
                        <TableHead>Done</TableHead>
                        <TableHead>Slots</TableHead>
                        <TableHead>State</TableHead>
                      </TableRow>
                    </TableHeader>
                    <TableBody>
                      {(plans.data ?? []).map((p) => (
                        <PlanRow
                          key={p.id}
                          p={p}
                          currency={tariffs.data?.currency}
                        />
                      ))}
                    </TableBody>
                  </Table>
                </CardContent>
              </Card>
            )}
          </div>
        </div>
      </Main>
    </>
  )
}
