import { useState } from 'react'
import { formatDistanceToNow } from 'date-fns'
import {
  useAuditHead,
  useEvents,
  useSystem,
  useVerifyAudit,
} from '@/api/queries'
import { useHasRole } from '@/hooks/use-role'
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

const kinds = [
  'all',
  'auth',
  'command',
  'alarm',
  'notification',
  'trap',
  'device',
  'config',
  'system',
]

function Row({ label, value }: { label: string; value: React.ReactNode }) {
  return (
    <div className='flex justify-between gap-4 text-sm'>
      <span className='text-muted-foreground'>{label}</span>
      <span className='text-right'>{value}</span>
    </div>
  )
}

function AuditCard() {
  const head = useAuditHead()
  const verify = useVerifyAudit()
  const canVerify = useHasRole('maintenance')
  const r = verify.data
  return (
    <Card>
      <CardHeader>
        <CardTitle>Audit trail</CardTitle>
        <CardDescription>
          The journal is a hash chain: changing, removing or inserting an event
          breaks it
        </CardDescription>
      </CardHeader>
      <CardContent className='space-y-2'>
        <Row label='Newest event' value={head.data?.id ?? '—'} />
        <Row
          label='Chain'
          value={
            head.data?.keyed ? 'HMAC-SHA-256 with the audit key' : 'SHA-256'
          }
        />
        <p className='break-all font-mono text-xs text-muted-foreground'>
          {head.data?.hash}
        </p>
        {canVerify && (
          <Button
            size='sm'
            variant='outline'
            onClick={() => verify.mutate()}
            disabled={verify.isPending}
          >
            Verify the chain
          </Button>
        )}
        {r && (
          <p
            data-testid='audit-result'
            className={`text-sm ${r.ok ? 'text-emerald-700 dark:text-emerald-400' : 'text-destructive'}`}
          >
            {r.ok
              ? `Intact: ${r.checked} events checked in ${r.duration}${r.startAfter ? `, from event ${r.startAfter + 1}` : ''}.`
              : `Broken at event ${r.brokenAt}: ${r.problem}`}
          </p>
        )}
        {verify.isError && (
          <p className='text-sm text-destructive'>
            The verification failed to run.
          </p>
        )}
      </CardContent>
    </Card>
  )
}

// System shows the EMS itself: its clock and time service, the SNMP agent
// and trap receiver, the audit chain, and the activity log, which filtered
// by user is the user log.
export default function System() {
  const sys = useSystem()
  const [actor, setActor] = useState('')
  const [kind, setKind] = useState('all')
  const events = useEvents(actor.trim(), kind === 'all' ? '' : kind)
  const s = sys.data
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
          <h1 className='text-2xl font-light tracking-tight'>System</h1>
          <p className='text-muted-foreground'>
            dc-ems {s?.version} · running since{' '}
            {s
              ? formatDistanceToNow(new Date(s.started), { addSuffix: false })
              : '—'}
          </p>
        </div>
        <div className='grid gap-4 md:grid-cols-2 xl:grid-cols-3'>
          <Card>
            <CardHeader>
              <CardTitle>Time</CardTitle>
              <CardDescription>
                The host clock, and the SNTP server for the plant LAN
              </CardDescription>
            </CardHeader>
            <CardContent className='space-y-2'>
              <Row
                label='Host clock'
                value={
                  !s?.clock.known ? (
                    'not reported'
                  ) : (
                    <Badge variant={s.clock.synced ? 'default' : 'destructive'}>
                      {s.clock.synced ? 'synchronized' : 'not synchronized'}
                    </Badge>
                  )
                }
              />
              {s?.clock.known && (
                <Row
                  label='Maximum error'
                  value={`${(s.clock.maxErrorNs / 1e6).toFixed(0)} ms`}
                />
              )}
              {s?.sntpServer ? (
                <>
                  <Row
                    label='SNTP server'
                    value={`stratum ${s.sntpServer.stratum}, reference ${s.sntpServer.refId}`}
                  />
                  <Row
                    label='Answered'
                    value={`${s.sntpServer.served} requests, ${s.sntpServer.refused} refused (rate)`}
                  />
                </>
              ) : (
                <Row label='SNTP server' value='off' />
              )}
              {(s?.timeServers ?? []).map((t) => (
                <Row
                  key={t.server}
                  label={`Upstream ${t.server}`}
                  value={t.ok ? 'answers' : (t.error ?? 'not checked yet')}
                />
              ))}
            </CardContent>
          </Card>
          <Card>
            <CardHeader>
              <CardTitle>SNMP</CardTitle>
              <CardDescription>
                Other systems read the EMS; devices send traps
              </CardDescription>
            </CardHeader>
            <CardContent className='space-y-2'>
              {s?.snmpAgent ? (
                <>
                  <Row
                    label='Agent'
                    value={(s.snmpAgent.addrs ?? []).join(', ')}
                  />
                  <Row
                    label='Engine ID'
                    value={
                      <span className='font-mono text-xs'>
                        {s.snmpAgent.engineId}
                      </span>
                    }
                  />
                  <Row
                    label='Access'
                    value={[
                      s.snmpAgent.v2c ? 'v2c communities' : '',
                      ...(s.snmpAgent.users ?? []),
                    ]
                      .filter(Boolean)
                      .join(', ')}
                  />
                  <Row
                    label='MIBs'
                    value='SNMPv2-MIB, ENTITY-MIB, ENTITY-SENSOR-MIB, SEMITRONICA-DC-EMS-MIB'
                  />
                </>
              ) : (
                <Row label='Agent' value='off' />
              )}
              {s?.snmpTraps ? (
                <Row
                  label='Trap receiver'
                  value={`${(s.snmpTraps.listen ?? []).join(', ')} · ${s.snmpTraps.received} traps · ${s.snmpTraps.rules} rules`}
                />
              ) : (
                <Row label='Trap receiver' value='off' />
              )}
            </CardContent>
          </Card>
          <AuditCard />
          <Card className='md:col-span-2 xl:col-span-3'>
            <CardHeader>
              <CardTitle>Activity</CardTitle>
              <CardDescription>
                Logins, commands, acknowledgements, notifications, traps and
                changes. Filter by user for the user log.
                {s &&
                  (s.journal.dropped > 0 || s.journal.failed > 0) &&
                  ` ${s.journal.dropped + s.journal.failed} events were lost since the start.`}
              </CardDescription>
            </CardHeader>
            <CardContent className='space-y-3'>
              <div className='flex flex-wrap items-end gap-3'>
                <div className='space-y-1'>
                  <Label htmlFor='actor'>User</Label>
                  <Input
                    id='actor'
                    className='h-9 w-48'
                    value={actor}
                    onChange={(e) => setActor(e.target.value)}
                    placeholder='every user'
                  />
                </div>
                <div className='space-y-1'>
                  <Label>Kind</Label>
                  <Select value={kind} onValueChange={setKind}>
                    <SelectTrigger className='h-9 w-40' aria-label='Kind'>
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      {kinds.map((k) => (
                        <SelectItem key={k} value={k}>
                          {k}
                        </SelectItem>
                      ))}
                    </SelectContent>
                  </Select>
                </div>
              </div>
              <Table>
                <TableHeader>
                  <TableRow>
                    <TableHead>Time</TableHead>
                    <TableHead>Kind</TableHead>
                    <TableHead>User</TableHead>
                    <TableHead>Source</TableHead>
                    <TableHead>Event</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {(events.data ?? []).map((e) => (
                    <TableRow key={e.id}>
                      <TableCell className='whitespace-nowrap text-xs'>
                        {new Date(e.time).toLocaleString()}
                      </TableCell>
                      <TableCell>
                        <Badge
                          variant={
                            e.severity === 'critical'
                              ? 'destructive'
                              : 'outline'
                          }
                        >
                          {e.kind}
                        </Badge>
                      </TableCell>
                      <TableCell className='text-xs'>{e.actor ?? ''}</TableCell>
                      <TableCell className='max-w-40 truncate text-xs'>
                        {e.source ?? ''}
                      </TableCell>
                      <TableCell className='text-sm'>{e.message}</TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
            </CardContent>
          </Card>
        </div>
      </Main>
    </>
  )
}
