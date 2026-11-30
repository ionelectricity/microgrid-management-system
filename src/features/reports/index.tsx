import { useMemo, useState } from 'react'
import { AxiosError } from 'axios'
import {
  addDays,
  addMonths,
  format,
  formatDistanceToNow,
  startOfDay,
  startOfMonth,
  startOfWeek,
} from 'date-fns'
import { reportUrl } from '@/api/client'
import { useReports, useRunReport } from '@/api/queries'
import type { ReportSchedule } from '@/api/types'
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
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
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

interface Period {
  id: string
  name: string
  range: () => [Date, Date]
}

const periods: Period[] = [
  {
    id: 'yesterday',
    name: 'Yesterday',
    range: () => [addDays(startOfDay(new Date()), -1), startOfDay(new Date())],
  },
  {
    id: 'today',
    name: 'Today so far',
    range: () => [startOfDay(new Date()), new Date()],
  },
  {
    id: 'last-week',
    name: 'Last week',
    range: () => {
      const monday = startOfWeek(new Date(), { weekStartsOn: 1 })
      return [addDays(monday, -7), monday]
    },
  },
  {
    id: '7d',
    name: 'Last 7 days',
    range: () => [addDays(startOfDay(new Date()), -7), startOfDay(new Date())],
  },
  {
    id: 'last-month',
    name: 'Last month',
    range: () => [
      addMonths(startOfMonth(new Date()), -1),
      startOfMonth(new Date()),
    ],
  },
  {
    id: 'month',
    name: 'This month so far',
    range: () => [startOfMonth(new Date()), new Date()],
  },
  { id: 'custom', name: 'Dates…', range: () => [new Date(), new Date()] },
]

const periodText: Record<ReportSchedule['period'], string> = {
  day: 'every day',
  week: 'every week',
  month: 'every month',
}

function size(b: number) {
  return b >= 1 << 20
    ? `${(b / (1 << 20)).toFixed(1)} MB`
    : `${Math.max(1, Math.round(b / 1024))} kB`
}

function ScheduleRow({ s }: { s: ReportSchedule }) {
  const canRun = useHasRole('maintenance')
  const run = useRunReport()
  async function make() {
    try {
      const r = await run.mutateAsync(s.id)
      toast({
        variant: r.error ? 'destructive' : 'default',
        title: r.error
          ? 'The report failed'
          : `Report for ${r.period} made${r.sent?.length ? ' and sent' : ''}`,
        description: r.error ?? (r.file ? `Kept as ${r.file}` : undefined),
      })
    } catch (err) {
      toast({
        variant: 'destructive',
        title: 'The report failed',
        description:
          err instanceof AxiosError
            ? ((err.response?.data as { detail?: string } | undefined)
                ?.detail ?? err.message)
            : 'The backend cannot be reached.',
      })
    }
  }
  return (
    <TableRow data-testid={`schedule-${s.id}`}>
      <TableCell>{s.name}</TableCell>
      <TableCell>
        {periodText[s.period]} at {s.at}
      </TableCell>
      <TableCell className='text-xs'>
        {s.channels.length > 0 ? s.channels.join(', ') : 'archive only'}
      </TableCell>
      <TableCell className='text-xs'>
        {format(new Date(s.next), 'EEE dd MMM HH:mm')}
      </TableCell>
      <TableCell className='text-xs'>
        {s.last ? (
          <>
            {s.last.period}{' '}
            {s.last.error ? (
              <Badge variant='destructive'>failed</Badge>
            ) : (
              <Badge variant='outline'>{size(s.last.bytes)}</Badge>
            )}{' '}
            {formatDistanceToNow(new Date(s.last.at), { addSuffix: true })}
          </>
        ) : (
          (s.lastPeriod ?? '—')
        )}
      </TableCell>
      <TableCell>
        {canRun && (
          <Button
            size='sm'
            variant='outline'
            onClick={() => void make()}
            disabled={run.isPending}
          >
            Make now
          </Button>
        )}
      </TableCell>
    </TableRow>
  )
}

// Reports is the site report: a PDF for any period at once, the schedules
// that make and send it, and the archive of those made.
export default function Reports() {
  const reports = useReports()
  const [periodID, setPeriodID] = useState('yesterday')
  const [fromText, setFromText] = useState(
    format(addDays(new Date(), -7), 'yyyy-MM-dd')
  )
  const [toText, setToText] = useState(format(new Date(), 'yyyy-MM-dd'))
  const range = useMemo((): [Date, Date] | undefined => {
    if (periodID !== 'custom')
      return (periods.find((p) => p.id === periodID) ?? periods[0]).range()
    const f = new Date(`${fromText}T00:00`)
    const t = addDays(new Date(`${toText}T00:00`), 1)
    if (isNaN(f.getTime()) || isNaN(t.getTime()) || t <= f) return undefined
    if (t.getTime() - f.getTime() > 366 * 24 * 3600 * 1000) return undefined
    return [f, t]
  }, [periodID, fromText, toText])
  const data = reports.data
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
        <div className='mb-4'>
          <h1 className='text-2xl font-light tracking-tight'>Reports</h1>
          <p className='text-muted-foreground'>
            The site report as a PDF: energy and costs, the environment,
            availability, alarms, notifications and commands.
          </p>
        </div>
        <div className='space-y-4'>
          <Card>
            <CardHeader>
              <CardTitle>Make a report</CardTitle>
              <CardDescription>
                For any period of up to 366 days, in the site's time zone
              </CardDescription>
            </CardHeader>
            <CardContent className='flex flex-wrap items-end gap-4'>
              <div className='space-y-2'>
                <Label htmlFor='report-period'>Period</Label>
                <Select value={periodID} onValueChange={setPeriodID}>
                  <SelectTrigger id='report-period' className='w-48'>
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    {periods.map((p) => (
                      <SelectItem key={p.id} value={p.id}>
                        {p.name}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </div>
              {periodID === 'custom' && (
                <>
                  <div className='space-y-2'>
                    <Label htmlFor='report-from'>From</Label>
                    <Input
                      id='report-from'
                      type='date'
                      value={fromText}
                      onChange={(e) => setFromText(e.target.value)}
                    />
                  </div>
                  <div className='space-y-2'>
                    <Label htmlFor='report-to'>To (inclusive)</Label>
                    <Input
                      id='report-to'
                      type='date'
                      value={toText}
                      onChange={(e) => setToText(e.target.value)}
                    />
                  </div>
                </>
              )}
              {range ? (
                <Button asChild>
                  <a href={reportUrl(range[0], range[1])} download>
                    Download the PDF
                  </a>
                </Button>
              ) : (
                <Button disabled>Download the PDF</Button>
              )}
              {range && (
                <p className='text-sm text-muted-foreground'>
                  {format(range[0], 'dd MMM yyyy HH:mm')} to{' '}
                  {format(range[1], 'dd MMM yyyy HH:mm')}
                </p>
              )}
            </CardContent>
          </Card>
          <Card>
            <CardHeader>
              <CardTitle>Schedules</CardTitle>
              <CardDescription>
                Made once each period has ended, kept in the archive and sent as
                an attachment over the e-mail channels
              </CardDescription>
            </CardHeader>
            <CardContent>
              {(data?.schedules ?? []).length === 0 ? (
                <p className='text-sm text-muted-foreground'>
                  No schedules: add them under reports.schedules in config.yaml.
                </p>
              ) : (
                <Table>
                  <TableHeader>
                    <TableRow>
                      <TableHead>Report</TableHead>
                      <TableHead>Made</TableHead>
                      <TableHead>Sent to</TableHead>
                      <TableHead>Next</TableHead>
                      <TableHead>Last</TableHead>
                      <TableHead />
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {(data?.schedules ?? []).map((s) => (
                      <ScheduleRow key={s.id} s={s} />
                    ))}
                  </TableBody>
                </Table>
              )}
            </CardContent>
          </Card>
          <Card>
            <CardHeader>
              <CardTitle>Archive</CardTitle>
              <CardDescription>The scheduled reports kept</CardDescription>
            </CardHeader>
            <CardContent>
              {(data?.archive ?? []).length === 0 ? (
                <p className='text-sm text-muted-foreground'>
                  Nothing archived yet.
                </p>
              ) : (
                <Table>
                  <TableHeader>
                    <TableRow>
                      <TableHead>File</TableHead>
                      <TableHead>Made</TableHead>
                      <TableHead className='text-right'>Size</TableHead>
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {(data?.archive ?? []).map((f) => (
                      <TableRow key={f.name}>
                        <TableCell>
                          <a
                            className='underline-offset-4 hover:underline'
                            href={`/api/v1/reports/archive/${encodeURIComponent(f.name)}`}
                            download
                          >
                            {f.name}
                          </a>
                        </TableCell>
                        <TableCell className='text-xs'>
                          {format(new Date(f.modified), 'dd MMM yyyy HH:mm')}
                        </TableCell>
                        <TableCell className='text-right tabular-nums'>
                          {size(f.bytes)}
                        </TableCell>
                      </TableRow>
                    ))}
                  </TableBody>
                </Table>
              )}
            </CardContent>
          </Card>
        </div>
      </Main>
    </>
  )
}
