import { useState } from 'react'
import { AxiosError } from 'axios'
import { formatDistanceToNow } from 'date-fns'
import {
  useNotificationLog,
  useNotificationStatus,
  useTestNotification,
} from '@/api/queries'
import type { ChannelInfo, NotificationRecord, Policy } from '@/api/types'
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

const typeText: Record<ChannelInfo['type'], string> = {
  log: 'Log only',
  email: 'E-mail',
  sms: 'SMS gateway',
  webhook: 'Webhook',
  snmp_trap: 'SNMP trap',
}

const statusVariant: Record<
  NotificationRecord['status'],
  'default' | 'destructive' | 'outline'
> = {
  sent: 'default',
  failed: 'destructive',
  dry_run: 'outline',
}

function ago(t?: string) {
  return t ? formatDistanceToNow(new Date(t), { addSuffix: true }) : 'never'
}

function ChannelCard({ c }: { c: ChannelInfo }) {
  const isAdmin = useHasRole('admin')
  const test = useTestNotification()
  async function send() {
    try {
      const rec = await test.mutateAsync(c.id)
      toast({
        variant: rec.status === 'failed' ? 'destructive' : 'default',
        title:
          rec.status === 'dry_run'
            ? 'Dry run: written to the log, not sent'
            : `Test ${rec.status}`,
        description: rec.error ?? rec.recipients,
      })
    } catch (err) {
      toast({
        variant: 'destructive',
        title: 'Test not sent',
        description:
          err instanceof AxiosError
            ? err.message
            : 'The backend cannot be reached.',
      })
    }
  }
  return (
    <Card data-testid={`channel-${c.id}`}>
      <CardHeader className='flex flex-row items-start justify-between space-y-0 pb-2'>
        <div>
          <CardTitle className='text-sm font-medium'>{c.name}</CardTitle>
          <CardDescription>{typeText[c.type]}</CardDescription>
        </div>
        <div className='flex gap-1'>
          {c.dryRun && <Badge variant='outline'>dry run</Badge>}
          {c.health.failing ? (
            <Badge variant='destructive'>failing</Badge>
          ) : null}
        </div>
      </CardHeader>
      <CardContent className='space-y-1 text-sm'>
        {c.type !== 'log' && (
          <p className='truncate text-muted-foreground'>{c.recipients}</p>
        )}
        <p>Last sent {ago(c.health.lastSent)}</p>
        {c.health.lastFailure && (
          <p className='text-destructive'>
            Last failure {ago(c.health.lastFailure)}: {c.health.lastError}
          </p>
        )}
        {isAdmin && (
          <Button
            size='sm'
            variant='outline'
            className='mt-2'
            onClick={() => void send()}
            disabled={test.isPending}
          >
            Send a test
          </Button>
        )}
      </CardContent>
    </Card>
  )
}

function escalation(p: Policy) {
  return (p.escalation ?? [])
    .map((e) => `${e.after ?? '0s'}: ${(e.channels ?? []).join(', ')}`)
    .join(' · ')
}

function LogRow({ r }: { r: NotificationRecord }) {
  const [open, setOpen] = useState(false)
  return (
    <>
      <TableRow className='cursor-pointer' onClick={() => setOpen(!open)}>
        <TableCell className='whitespace-nowrap text-xs'>
          {new Date(r.time).toLocaleString()}
        </TableCell>
        <TableCell>{r.event}</TableCell>
        <TableCell className='whitespace-nowrap text-xs'>
          {r.alarmKey ?? '—'}
        </TableCell>
        <TableCell className='whitespace-nowrap'>{r.channel}</TableCell>
        <TableCell className='max-w-48 truncate text-xs'>
          {r.recipients}
        </TableCell>
        <TableCell>
          <Badge variant={statusVariant[r.status]}>
            {r.status === 'dry_run' ? 'dry run' : r.status}
          </Badge>
        </TableCell>
        <TableCell className='tabular-nums'>
          {r.status === 'dry_run' ? '—' : r.attempts}
        </TableCell>
        <TableCell className='max-w-96 truncate'>{r.subject}</TableCell>
      </TableRow>
      {open && (
        <TableRow>
          <TableCell colSpan={8}>
            {r.error && (
              <p className='mb-2 text-sm text-destructive'>{r.error}</p>
            )}
            <pre className='whitespace-pre-wrap text-xs'>{r.body}</pre>
          </TableCell>
        </TableRow>
      )}
    </>
  )
}

// Notifications shows how alarms reach people (tender items 21 and 27): the
// channels and their health, the policies with their delay, repeat and
// escalation, the alarm schedules, what is waiting to be sent, and the log
// of every message.
export default function Notifications() {
  const status = useNotificationStatus()
  const log = useNotificationLog()
  const s = status.data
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
          <h1 className='text-2xl font-light tracking-tight'>Notifications</h1>
          <p className='text-muted-foreground'>
            Who hears about which alarm, when, and how often. Every message is
            logged below.
          </p>
        </div>
        {status.isError && (
          <p className='text-sm text-destructive'>
            The notification status could not be loaded.
          </p>
        )}
        <div className='space-y-4'>
          <div className='grid gap-4 sm:grid-cols-2 lg:grid-cols-4'>
            {(s?.channels ?? []).map((c) => (
              <ChannelCard key={c.id} c={c} />
            ))}
            {s && s.channels.length === 0 && (
              <p className='text-sm text-muted-foreground'>
                No channels: add them under notifications.channels in
                config.yaml.
              </p>
            )}
          </div>
          <Card>
            <CardHeader>
              <CardTitle>Policies</CardTitle>
              <CardDescription>
                The first policy that matches an alarm applies
              </CardDescription>
            </CardHeader>
            <CardContent>
              <Table>
                <TableHeader>
                  <TableRow>
                    <TableHead>Policy</TableHead>
                    <TableHead>Matches</TableHead>
                    <TableHead>Delay</TableHead>
                    <TableHead>Repeat</TableHead>
                    <TableHead>Escalation</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {(s?.policies ?? []).map((p) => (
                    <TableRow key={p.id}>
                      <TableCell>{p.name ?? p.id}</TableCell>
                      <TableCell className='text-xs'>
                        {[
                          p.match?.severities?.join(', '),
                          p.match?.rules?.join(', '),
                          p.match?.points?.join(', '),
                        ]
                          .filter(Boolean)
                          .join(' · ') || 'every alarm'}
                      </TableCell>
                      <TableCell>{p.delay ?? '0s'}</TableCell>
                      <TableCell>
                        {p.repeat ?? 'once'}
                        {p.maxRepeats ? ` (at most ${p.maxRepeats})` : ''}
                      </TableCell>
                      <TableCell className='text-xs'>{escalation(p)}</TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
            </CardContent>
          </Card>
          <div className='grid gap-4 lg:grid-cols-2'>
            <Card>
              <CardHeader>
                <CardTitle>Alarm schedules</CardTitle>
                <CardDescription>
                  Times at which alarms are ignored or held back
                </CardDescription>
              </CardHeader>
              <CardContent className='space-y-2'>
                {(s?.schedules ?? []).length === 0 && (
                  <p className='text-sm text-muted-foreground'>No schedules.</p>
                )}
                {(s?.schedules ?? []).map((sc) => (
                  <div
                    key={sc.id}
                    className='flex items-start justify-between gap-2 text-sm'
                  >
                    <div>
                      <p>{sc.name}</p>
                      <p className='text-xs text-muted-foreground'>
                        {sc.effect === 'ignore'
                          ? 'alarms do not raise'
                          : 'alarms raise, no one is notified'}{' '}
                        ·{' '}
                        {[...(sc.rules ?? []), ...(sc.points ?? [])].join(', ')}{' '}
                        ·{' '}
                        {[
                          ...(sc.weekly ?? []).map(
                            (w) =>
                              `${(w.days ?? []).join('/')} ${w.from}-${w.to}`
                          ),
                          ...(sc.dates ?? []).map(
                            (d) => `${d.from} to ${d.to}`
                          ),
                        ].join(', ')}
                      </p>
                    </div>
                    <Badge variant={sc.active ? 'default' : 'outline'}>
                      {sc.active ? 'active now' : 'inactive'}
                    </Badge>
                  </div>
                ))}
              </CardContent>
            </Card>
            <Card>
              <CardHeader>
                <CardTitle>Followed alarms</CardTitle>
                <CardDescription>
                  Alarms with messages sent or due
                </CardDescription>
              </CardHeader>
              <CardContent className='space-y-2'>
                {(s?.pending ?? []).length === 0 && (
                  <p className='text-sm text-muted-foreground'>None.</p>
                )}
                {(s?.pending ?? []).map((p) => (
                  <div
                    key={p.alarmKey}
                    className='flex items-start justify-between gap-2 text-sm'
                  >
                    <div>
                      <p>{p.alarmKey}</p>
                      <p className='text-xs text-muted-foreground'>
                        policy {p.policy} · level {p.level} · told{' '}
                        {(p.told ?? []).join(', ') || 'no one yet'} ·{' '}
                        {p.repeats} repeats
                      </p>
                    </div>
                    <span className='text-xs text-muted-foreground'>
                      {p.held
                        ? p.held
                        : p.nextAt
                          ? `next ${ago(p.nextAt)}`
                          : 'nothing more due'}
                    </span>
                  </div>
                ))}
              </CardContent>
            </Card>
          </div>
          <Card>
            <CardHeader>
              <CardTitle>Notification log</CardTitle>
              <CardDescription>
                Every message, sent, failed or written as a dry run; click a row
                for its text
              </CardDescription>
            </CardHeader>
            <CardContent>
              <Table>
                <TableHeader>
                  <TableRow>
                    <TableHead>Time</TableHead>
                    <TableHead>Event</TableHead>
                    <TableHead>Alarm</TableHead>
                    <TableHead>Channel</TableHead>
                    <TableHead>Recipients</TableHead>
                    <TableHead>Status</TableHead>
                    <TableHead>Attempts</TableHead>
                    <TableHead>Subject</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {(log.data ?? []).map((r) => (
                    <LogRow key={r.id} r={r} />
                  ))}
                </TableBody>
              </Table>
              {(log.data ?? []).length === 0 && (
                <p className='pt-2 text-sm text-muted-foreground'>
                  Nothing sent yet.
                </p>
              )}
            </CardContent>
          </Card>
        </div>
      </Main>
    </>
  )
}
