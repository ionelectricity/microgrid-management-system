import { format } from 'date-fns'
import {
  CartesianGrid,
  Legend,
  Line,
  LineChart,
  ResponsiveContainer,
  Tooltip,
  XAxis,
  YAxis,
} from 'recharts'
import { useHistory } from '@/api/queries'

const colors = [
  '#2563eb',
  '#dc2626',
  '#16a34a',
  '#9333ea',
  '#ea580c',
  '#0891b2',
]

interface Props {
  points: { key: string; name: string }[]
  unit: string
}

// Overview draws the last 24 hours of some points from the historian: the
// mean of each interval.
export function Overview({ points, unit }: Props) {
  const keys = points.map((p) => p.key)
  const { data, isLoading, isError } = useHistory(keys, '-24h')
  if (isLoading) {
    return <p className='p-4 text-sm text-muted-foreground'>Loading…</p>
  }
  if (isError || !data) {
    return (
      <p className='p-4 text-sm text-destructive'>
        The history could not be loaded.
      </p>
    )
  }
  const rows = new Map<number, Record<string, number>>()
  for (const s of data) {
    for (const p of s.points) {
      const row = rows.get(p.ts) ?? { ts: p.ts }
      row[s.key] = Math.round(p.avg * 100) / 100
      rows.set(p.ts, row)
    }
  }
  const sorted = [...rows.values()].sort((a, b) => a.ts - b.ts)
  if (sorted.length === 0) {
    return (
      <p className='p-4 text-sm text-muted-foreground'>
        No history yet. Values appear here a minute after the first poll.
      </p>
    )
  }
  return (
    <ResponsiveContainer width='100%' height={350}>
      <LineChart data={sorted}>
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
          domain={['auto', 'auto']}
          tickFormatter={(v: number) => `${v}${unit}`}
        />
        <Tooltip
          labelFormatter={(ts: number) => format(ts, 'dd MMM HH:mm')}
          formatter={(v: number) => `${v} ${unit}`}
        />
        <Legend />
        {points.map((p, i) => (
          <Line
            key={p.key}
            dataKey={p.key}
            name={p.name}
            stroke={colors[i % colors.length]}
            dot={false}
            isAnimationActive={false}
            connectNulls
          />
        ))}
      </LineChart>
    </ResponsiveContainer>
  )
}
