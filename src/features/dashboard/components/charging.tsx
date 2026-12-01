import { useState } from 'react'
import { AxiosError } from 'axios'
import { formatValue } from '@/api/format'
import { usePoint } from '@/api/live'
import { useCircuitLimits, useCircuits } from '@/api/queries'
import type { CircuitStatus, DeviceHealth, PointState, Role } from '@/api/types'
import { useHasRole, useRoleCheck } from '@/hooks/use-role'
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
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import { Textarea } from '@/components/ui/textarea'
import { CommandButton } from '@/components/command-button'

function num(p: PointState | undefined): number | undefined {
  return typeof p?.value === 'number' ? p.value : undefined
}

// The OCPP 1.6 connector statuses, as operators read them.
const statusText: Record<string, string> = {
  Available: 'Free',
  Preparing: 'Vehicle connected',
  Charging: 'Charging',
  SuspendedEV: 'Paused by the vehicle',
  SuspendedEVSE: 'Paused by the limit',
  Finishing: 'Finished',
  Reserved: 'Reserved',
  Unavailable: 'Unavailable',
  Faulted: 'Fault',
}

function statusVariant(s: string): 'default' | 'destructive' | 'outline' {
  if (s === 'Faulted') return 'destructive'
  if (s === 'Charging') return 'default'
  return 'outline'
}

function roleOf(dev: DeviceHealth, action: string): Role | undefined {
  return dev.actions?.find((a) => a.name === action)?.minRole
}

function Connector({
  dev,
  n,
  minA,
  maxA,
}: {
  dev: DeviceHealth
  n: number
  minA: number
  maxA: number
}) {
  const allows = useRoleCheck()
  const p = (q: string) => `${dev.id}/c${n}.${q}`
  const status = String(usePoint(p('status'))?.value ?? '')
  const error = String(usePoint(p('error'))?.value ?? '')
  const power = usePoint(p('power'))
  const session = usePoint(p('session_energy'))
  const limit = usePoint(p('limit'))
  const soc = usePoint(p('soc'))
  const tx = num(usePoint(p('transaction'))) ?? 0
  const i1 = usePoint(p('current_l1'))
  const online = dev.status === 'ok' || dev.status === 'degraded'
  const can = (a: string) => {
    const r = roleOf(dev, a)
    return online && !!r && allows(r)
  }
  return (
    <div
      className='space-y-2 border-t pt-2 text-sm'
      data-testid={`connector-${dev.id}-${n}`}
    >
      <div className='flex flex-wrap items-center justify-between gap-2'>
        <span className='font-medium'>Connector {n}</span>
        <span className='flex gap-1'>
          {error && <Badge variant='destructive'>{error}</Badge>}
          <Badge variant={statusVariant(status)}>
            {statusText[status] ?? (status || 'no status yet')}
          </Badge>
        </span>
      </div>
      <div className='grid grid-cols-2 gap-x-4 gap-y-1'>
        <span className='text-muted-foreground'>Power</span>
        <span className='text-right tabular-nums'>{formatValue(power, 2)}</span>
        <span className='text-muted-foreground'>This session</span>
        <span className='text-right tabular-nums'>
          {tx ? formatValue(session, 2) : '—'}
        </span>
        <span className='text-muted-foreground'>Current L1</span>
        <span className='text-right tabular-nums'>{formatValue(i1, 1)}</span>
        <span className='text-muted-foreground'>Limit</span>
        <span className='text-right tabular-nums'>{formatValue(limit, 1)}</span>
        {soc && (
          <>
            <span className='text-muted-foreground'>Vehicle</span>
            <span className='text-right tabular-nums'>
              {formatValue(soc, 0)}
            </span>
          </>
        )}
      </div>
      <div className='flex flex-wrap gap-1'>
        <CommandButton
          size='sm'
          variant='outline'
          disabled={!can('ocpp.start') || tx !== 0}
          request={{ action: 'ocpp.start', target: dev.id, channel: n }}
          title={`Start charging on connector ${n}`}
          description='The station starts a transaction with its id tag; charging begins when a vehicle is connected.'
          confirmText='Start'
        >
          Start
        </CommandButton>
        <CommandButton
          size='sm'
          variant='outline'
          destructive
          disabled={!can('ocpp.stop') || tx === 0}
          request={{ action: 'ocpp.stop', target: dev.id, channel: n }}
          title={`Stop the transaction on connector ${n}`}
          description='The station ends the transaction and stops charging.'
          confirmText='Stop'
        >
          Stop
        </CommandButton>
        <CommandButton
          size='sm'
          variant='outline'
          disabled={!can('ocpp.set_current')}
          request={{ action: 'ocpp.set_current', target: dev.id, channel: n }}
          title={`Current limit of connector ${n}`}
          description='A charging profile (TxDefaultProfile) limits the connector. A circuit above it may lower the limit again; 0 pauses charging.'
          confirmText='Set the limit'
          input={{
            label: 'Current limit',
            unit: 'A',
            min: minA,
            max: maxA,
            step: 0.1,
            allow: [0],
            initial: num(limit) ?? maxA,
          }}
        >
          Limit
        </CommandButton>
      </div>
    </div>
  )
}

// ChargePointCard is an OCPP 1.6J charge point connected to dc-ems's
// central system: its status, and each connector's session and limit.
export function ChargePointCard({
  dev,
  connectors,
}: {
  dev: DeviceHealth
  connectors: number[]
}) {
  const p = (q: string) => `${dev.id}/${q}`
  const status = String(usePoint(p('status'))?.value ?? '')
  const vendor = usePoint(p('vendor'))?.value
  const model = usePoint(p('model'))?.value
  const firmware = usePoint(p('firmware'))?.value
  const minA = num(usePoint(p('min_current'))) ?? 6
  const maxA = num(usePoint(p('max_current'))) ?? 32
  const online = dev.status === 'ok' || dev.status === 'degraded'
  return (
    <Card data-testid={`charger-${dev.id}`}>
      <CardHeader className='flex flex-row items-start justify-between space-y-0 pb-2'>
        <div>
          <CardTitle className='text-sm font-medium'>{dev.name}</CardTitle>
          <CardDescription>
            {['OCPP 1.6J', [vendor, model].filter(Boolean).join(' '), firmware]
              .filter(Boolean)
              .join(' · ')}
            {dev.location ? ` · ${dev.location}` : ''}
          </CardDescription>
        </div>
        <Badge variant={online ? statusVariant(status) : 'destructive'}>
          {online ? (statusText[status] ?? (status || 'connected')) : 'offline'}
        </Badge>
      </CardHeader>
      <CardContent className='space-y-2'>
        {!online && (
          <p className='text-sm text-muted-foreground'>
            The station has not connected to the central system, or has
            disconnected: {dev.lastError ?? 'no answer'}.
          </p>
        )}
        {connectors.map((n) => (
          <Connector key={n} dev={dev} n={n} minA={minA} maxA={maxA} />
        ))}
      </CardContent>
    </Card>
  )
}

function LimitsDialog({
  c,
  open,
  onOpenChange,
}: {
  c: CircuitStatus
  open: boolean
  onOpenChange: (open: boolean) => void
}) {
  const [power, setPower] = useState(String(c.maxPower ?? 0))
  const [current, setCurrent] = useState(String(c.maxCurrent ?? 0))
  const [reason, setReason] = useState('')
  const limits = useCircuitLimits()
  const p = Number(power)
  const i = Number(current)
  const ok =
    Number.isFinite(p) &&
    Number.isFinite(i) &&
    p >= 0 &&
    i >= 0 &&
    p <= (c.ratedPower ?? 0) &&
    i <= (c.ratedCurrent ?? 0)
  async function save() {
    try {
      await limits.mutateAsync({ id: c.id, maxPower: p, maxCurrent: i, reason })
      toast({ title: `${c.name}: limits set` })
      onOpenChange(false)
    } catch (err) {
      toast({
        variant: 'destructive',
        title: 'Limits not set',
        description:
          err instanceof AxiosError
            ? ((err.response?.data as { detail?: string } | undefined)
                ?.detail ?? err.message)
            : 'The backend cannot be reached.',
      })
    }
  }
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>Limits of {c.name}</DialogTitle>
          <DialogDescription>
            Lower the circuit's limits below its ratings, such as during
            maintenance or a demand response; 0 restores the rating. The change
            is in the audit trail.
          </DialogDescription>
        </DialogHeader>
        <div className='grid gap-4 sm:grid-cols-2'>
          {(c.ratedPower ?? 0) > 0 && (
            <div className='space-y-2'>
              <Label htmlFor='limit-power'>
                Power (kW, rated {c.ratedPower})
              </Label>
              <Input
                id='limit-power'
                type='number'
                min={0}
                max={c.ratedPower}
                step='any'
                value={power}
                onChange={(e) => setPower(e.target.value)}
              />
            </div>
          )}
          {(c.ratedCurrent ?? 0) > 0 && (
            <div className='space-y-2'>
              <Label htmlFor='limit-current'>
                Current (A, rated {c.ratedCurrent})
              </Label>
              <Input
                id='limit-current'
                type='number'
                min={0}
                max={c.ratedCurrent}
                step='any'
                value={current}
                onChange={(e) => setCurrent(e.target.value)}
              />
            </div>
          )}
        </div>
        <div className='space-y-2'>
          <Label htmlFor='limit-reason'>Reason (kept in the audit trail)</Label>
          <Textarea
            id='limit-reason'
            value={reason}
            onChange={(e) => setReason(e.target.value)}
          />
        </div>
        <DialogFooter>
          <Button variant='outline' onClick={() => onOpenChange(false)}>
            Cancel
          </Button>
          <Button
            onClick={() => void save()}
            disabled={!ok || limits.isPending}
          >
            Set the limits
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}

function CircuitRow({ c, canSet }: { c: CircuitStatus; canSet: boolean }) {
  const [open, setOpen] = useState(false)
  const k = (q: string) => `circuit/${c.id}.${q}`
  const power = usePoint(k('power'))
  const current = usePoint(k('current'))
  const maxP = num(usePoint(k('max_power'))) ?? c.maxPower
  const maxI = num(usePoint(k('max_current'))) ?? c.maxCurrent
  const headP = usePoint(k('headroom_power'))
  const headI = usePoint(k('headroom_current'))
  const overload = usePoint(k('overload'))?.value === true
  const meterOK = usePoint(k('meter_ok'))?.value !== false
  const lowered =
    (c.ratedPower && maxP !== undefined && maxP < c.ratedPower) ||
    (c.ratedCurrent && maxI !== undefined && maxI < c.ratedCurrent)
  return (
    <TableRow data-testid={`circuit-${c.id}`}>
      <TableCell>
        <p className='font-medium'>{c.name}</p>
        <p className='text-xs text-muted-foreground'>
          {c.parent ? `under ${c.parent} · ` : ''}
          {c.metered ? 'metered' : 'sum of its loads'}
        </p>
      </TableCell>
      <TableCell className='tabular-nums'>
        {maxP ? `${formatValue(power, 1)} of ${maxP} kW` : '—'}
      </TableCell>
      <TableCell className='tabular-nums'>
        {maxI ? `${formatValue(current, 1)} of ${maxI} A` : '—'}
      </TableCell>
      <TableCell className='tabular-nums'>
        {[maxP ? formatValue(headP, 1) : '', maxI ? formatValue(headI, 1) : '']
          .filter(Boolean)
          .join(' · ') || '—'}
      </TableCell>
      <TableCell>
        <div className='flex flex-wrap gap-1'>
          {!meterOK ? (
            <Badge variant='destructive'>meter silent</Badge>
          ) : overload ? (
            <Badge variant='destructive'>over its limit</Badge>
          ) : (
            <Badge variant='outline'>within limits</Badge>
          )}
          {lowered && <Badge variant='secondary'>lowered</Badge>}
        </div>
      </TableCell>
      <TableCell className='text-xs'>
        {c.loads.length === 0
          ? '—'
          : c.loads.map((l, i) => (
              <LoadLimit key={i} circuit={c.id} index={i + 1} load={l} />
            ))}
      </TableCell>
      <TableCell>
        {canSet && (c.ratedPower || c.ratedCurrent) ? (
          <>
            <Button size='sm' variant='outline' onClick={() => setOpen(true)}>
              Limits
            </Button>
            {open && <LimitsDialog c={c} open={open} onOpenChange={setOpen} />}
          </>
        ) : null}
      </TableCell>
    </TableRow>
  )
}

function LoadLimit({
  circuit,
  index,
  load,
}: {
  circuit: string
  index: number
  load: CircuitStatus['loads'][number]
}) {
  const limit = usePoint(`circuit/${circuit}.load${index}.limit`)
  const name = load.loadpoint
    ? `${load.device} lp${load.loadpoint}`
    : `${load.device} c${load.connector ?? 1}`
  return (
    <p className='whitespace-nowrap'>
      {name}: {formatValue(limit, 1)} of {load.maxCurrent} A
      {load.error ? (
        <span className='text-destructive'> · {load.error}</span>
      ) : null}
    </p>
  )
}

// CircuitsCard lists the circuits that cap the charge points and
// loadpoints, with their use against their limits.
export function CircuitsCard() {
  const circuits = useCircuits()
  const canSet = useHasRole('operator')
  const list = circuits.data ?? []
  if (list.length === 0) return null
  return (
    <Card data-testid='circuits'>
      <CardHeader>
        <CardTitle>Circuits</CardTitle>
        <CardDescription>
          Ratings that cap the charge points and loadpoints under them: a load
          only grows into the headroom of every circuit above it, and a circuit
          over its limit, or whose meter goes silent, cuts its loads back.
        </CardDescription>
      </CardHeader>
      <CardContent>
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>Circuit</TableHead>
              <TableHead>Power</TableHead>
              <TableHead>Current</TableHead>
              <TableHead>Headroom</TableHead>
              <TableHead>State</TableHead>
              <TableHead>Load limits</TableHead>
              <TableHead />
            </TableRow>
          </TableHeader>
          <TableBody>
            {list.map((c) => (
              <CircuitRow key={c.id} c={c} canSet={canSet} />
            ))}
          </TableBody>
        </Table>
      </CardContent>
    </Card>
  )
}
