import { actionFor, deviceOf, ioPoints } from '@/api/catalog'
import { useLive, usePoint } from '@/api/live'
import { useSite, useTimers } from '@/api/queries'
import type { DeviceHealth, PointMeta } from '@/api/types'
import { useHasRole } from '@/hooks/use-role'
import { Badge } from '@/components/ui/badge'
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
import { CommandButton } from '@/components/command-button'

function State({ k }: { k: string }) {
  const s = usePoint(k)
  if (!s || s.value === null) return <Badge variant='outline'>no value</Badge>
  if (s.quality === 'stale' || s.quality === 'bad')
    return <Badge variant='outline'>{s.quality}</Badge>
  return (
    <Badge variant={s.value === true ? 'default' : 'outline'}>
      {s.value === true ? 'on' : 'off'}
    </Badge>
  )
}

function OutputRow({
  m,
  dev,
  canCommand,
}: {
  m: PointMeta
  dev?: DeviceHealth
  canCommand: boolean
}) {
  const s = usePoint(m.key)
  const on = s?.value === true
  const action = actionFor(dev)
  const point = m.key.slice(m.key.indexOf('/') + 1)
  return (
    <TableRow>
      <TableCell>{m.name ?? point}</TableCell>
      <TableCell className='text-xs text-muted-foreground'>{m.key}</TableCell>
      <TableCell>
        <State k={m.key} />
      </TableCell>
      <TableCell>
        {action && dev && (
          <CommandButton
            size='sm'
            variant='outline'
            disabled={!canCommand || !s}
            request={{ action, target: dev.id, point, value: !on }}
            title={`${on ? 'Switch off' : 'Switch on'}: ${m.name ?? point}`}
            description={`${dev.name} switches the output ${on ? 'off' : 'on'}.`}
          >
            {on ? 'Switch off' : 'Switch on'}
          </CommandButton>
        )}
      </TableCell>
    </TableRow>
  )
}

// IOTab lists the dry-contact inputs and outputs, and the timers that
// switch outputs on a schedule.
export function IOTab() {
  const site = useSite()
  const devices = useLive((s) => s.devices)
  const timers = useTimers()
  const canCommand = useHasRole('operator')
  const { inputs, outputs } = ioPoints(site.data?.points ?? [])
  const byID = new Map(devices.map((d) => [d.id, d]))
  return (
    <div className='grid gap-4 lg:grid-cols-2'>
      <Card>
        <CardHeader>
          <CardTitle>Inputs</CardTitle>
          <CardDescription>Dry contacts read by the EMS</CardDescription>
        </CardHeader>
        <CardContent>
          {inputs.length === 0 ? (
            <p className='text-sm text-muted-foreground'>
              No inputs (boolean points named io.*).
            </p>
          ) : (
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>Input</TableHead>
                  <TableHead>Point</TableHead>
                  <TableHead>State</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {inputs.map((m) => (
                  <TableRow key={m.key}>
                    <TableCell>{m.name ?? m.key}</TableCell>
                    <TableCell className='text-xs text-muted-foreground'>
                      {m.key}
                    </TableCell>
                    <TableCell>
                      <State k={m.key} />
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          )}
        </CardContent>
      </Card>
      <Card>
        <CardHeader>
          <CardTitle>Outputs</CardTitle>
          <CardDescription>
            Switched by operators and by timers; every command is logged
          </CardDescription>
        </CardHeader>
        <CardContent>
          {outputs.length === 0 ? (
            <p className='text-sm text-muted-foreground'>
              No outputs (writable boolean points named io.*).
            </p>
          ) : (
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>Output</TableHead>
                  <TableHead>Point</TableHead>
                  <TableHead>State</TableHead>
                  <TableHead />
                </TableRow>
              </TableHeader>
              <TableBody>
                {outputs.map((m) => (
                  <OutputRow
                    key={m.key}
                    m={m}
                    dev={byID.get(deviceOf(m.key))}
                    canCommand={canCommand}
                  />
                ))}
              </TableBody>
            </Table>
          )}
        </CardContent>
      </Card>
      <Card className='lg:col-span-2'>
        <CardHeader>
          <CardTitle>Timers</CardTitle>
          <CardDescription>
            Commands sent at set times (timers in config.yaml)
          </CardDescription>
        </CardHeader>
        <CardContent>
          {(timers.data ?? []).length === 0 ? (
            <p className='text-sm text-muted-foreground'>No timers.</p>
          ) : (
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>Timer</TableHead>
                  <TableHead>When</TableHead>
                  <TableHead>Command</TableHead>
                  <TableHead>Next</TableHead>
                  <TableHead>Last</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {(timers.data ?? []).map((t) => (
                  <TableRow key={t.id}>
                    <TableCell>
                      {t.name}
                      {t.disabled && (
                        <Badge variant='outline' className='ml-2'>
                          disabled
                        </Badge>
                      )}
                    </TableCell>
                    <TableCell>
                      {t.at
                        ? `${t.at}, ${(t.days ?? []).join(', ')}`
                        : (t.dates ?? []).join(', ')}
                    </TableCell>
                    <TableCell className='text-xs'>
                      {t.command}
                      {t.value !== undefined && t.value !== null
                        ? ` = ${String(t.value)}`
                        : ''}
                    </TableCell>
                    <TableCell className='text-xs'>
                      {t.next ? new Date(t.next).toLocaleString() : '—'}
                    </TableCell>
                    <TableCell className='text-xs'>
                      {t.last
                        ? `${t.last.status}, ${new Date(t.last.at).toLocaleString()}`
                        : '—'}
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          )}
        </CardContent>
      </Card>
    </div>
  )
}
