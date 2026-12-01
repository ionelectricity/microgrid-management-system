import { energyDevices, relayDevices, upsDevices } from '@/api/catalog'
import { formatValue } from '@/api/format'
import { useLive, usePoint } from '@/api/live'
import { useEnv, useSite } from '@/api/queries'
import type {
  DCView,
  DeviceHealth,
  PointMeta,
  PointState,
  SectorView,
} from '@/api/types'
import { useHasRole, useRoleCheck } from '@/hooks/use-role'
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
import { ChargePointCard, CircuitsCard } from './charging'

function num(p: PointState | undefined): number | undefined {
  return typeof p?.value === 'number' ? p.value : undefined
}

function Bar({
  value,
  warn = 50,
  crit = 20,
}: {
  value?: number
  warn?: number
  crit?: number
}) {
  const v = Math.max(0, Math.min(100, value ?? 0))
  const color =
    value === undefined
      ? 'bg-muted'
      : v <= crit
        ? 'bg-red-600'
        : v <= warn
          ? 'bg-amber-500'
          : 'bg-emerald-600'
  return (
    <div className='h-2 w-full rounded bg-muted' aria-hidden>
      <div className={`h-2 rounded ${color}`} style={{ width: `${v}%` }} />
    </div>
  )
}

function Row({ label, value }: { label: string; value: string }) {
  return (
    <div className='flex justify-between gap-4 text-sm'>
      <span className='text-muted-foreground'>{label}</span>
      <span className='tabular-nums'>{value}</span>
    </div>
  )
}

function UPSCard({ id, name }: { id: string; name: string }) {
  const p = (q: string) => `${id}/ups.${q}`
  const source = usePoint(p('output.source'))
  const charge = usePoint(p('battery.charge'))
  const runtime = usePoint(p('battery.runtime'))
  const load = usePoint(p('output.load'))
  const vin = usePoint(p('input.voltage'))
  const vout = usePoint(p('output.voltage'))
  const power = usePoint(p('output.power'))
  const temp = usePoint(p('battery.temperature'))
  const onBattery = usePoint(p('output.on_battery'))
  const status = String(
    source?.value ?? (onBattery?.value ? 'battery' : 'unknown')
  )
  return (
    <Card data-testid={`ups-${id}`}>
      <CardHeader className='flex flex-row items-center justify-between space-y-0 pb-2'>
        <CardTitle className='text-sm font-medium'>{name}</CardTitle>
        <Badge
          variant={
            status === 'normal'
              ? 'default'
              : status === 'battery'
                ? 'destructive'
                : 'outline'
          }
        >
          {status === 'battery'
            ? 'On battery'
            : status === 'normal'
              ? 'On mains'
              : status}
        </Badge>
      </CardHeader>
      <CardContent className='space-y-2'>
        <div className='flex items-baseline justify-between'>
          <span className='text-2xl font-light tabular-nums'>
            {formatValue(charge, 0)}
          </span>
          <span className='text-sm text-muted-foreground'>
            {formatValue(runtime, 0)} runtime
          </span>
        </div>
        <Bar value={num(charge)} />
        <Row label='Load' value={formatValue(load, 0)} />
        <Row
          label='Output'
          value={`${formatValue(vout, 0)} · ${formatValue(power, 0)}`}
        />
        <Row label='Input' value={formatValue(vin, 0)} />
        <Row label='Battery temperature' value={formatValue(temp, 1)} />
      </CardContent>
    </Card>
  )
}

const sectorActions: {
  action: string
  label: string
  destructive?: boolean
  text: string
}[] = [
  {
    action: 'sector.precharge',
    label: 'Pre-charge',
    text: 'The controller pre-charges the sector, then closes its main contact.',
  },
  {
    action: 'sector.open',
    label: 'Open',
    destructive: true,
    text: 'The controller opens the sector: its loads lose power.',
  },
  {
    action: 'sector.reset',
    label: 'Reset',
    text: 'The controller clears its fault, if the fault condition is gone.',
  },
]

function SectorRow({ s, canCommand }: { s: SectorView; canCommand: boolean }) {
  const ua = usePoint(s.keys.ua) ?? s.points.ua
  const ub = usePoint(s.keys.ub) ?? s.points.ub
  const power = usePoint(s.keys.power) ?? s.points.power
  const temp = usePoint(s.keys.temperature) ?? s.points.temperature
  return (
    <TableRow>
      <TableCell className='font-medium'>{s.name}</TableCell>
      <TableCell>
        <div className='flex items-center gap-2'>
          <span>{s.stateName}</span>
          {s.isError && <Badge variant='destructive'>fault</Badge>}
        </div>
        <p className='max-w-xs text-xs text-muted-foreground'>
          {s.stateDescription}
        </p>
      </TableCell>
      <TableCell className='tabular-nums'>
        {formatValue(ua, 0)} / {formatValue(ub, 0)}
      </TableCell>
      <TableCell className='tabular-nums'>{formatValue(power, 2)}</TableCell>
      <TableCell className='tabular-nums'>{formatValue(temp, 0)}</TableCell>
      <TableCell>
        <div className='flex flex-wrap gap-2'>
          {sectorActions.map((a) => {
            const check = s.commands[a.action]
            return (
              <span
                key={a.action}
                title={check?.allowed ? undefined : check?.reason}
              >
                <CommandButton
                  size='sm'
                  variant={a.destructive ? 'destructive' : 'outline'}
                  disabled={!canCommand || !check?.allowed}
                  destructive={a.destructive}
                  request={{ action: a.action, target: s.id }}
                  title={`${a.label} ${s.name}`}
                  description={a.text}
                  confirmText={a.label}
                >
                  {a.label}
                </CommandButton>
              </span>
            )
          })}
        </div>
      </TableCell>
    </TableRow>
  )
}

function DCPanel({ dc }: { dc: DCView }) {
  const canCommand = useHasRole('operator')
  // The DC microgrid app, when the backend serves it, has the detailed
  // view of the bus and the sectors.
  const microgrid = useSite().data?.apps?.find((a) => a.app === 'dc-microgrid')
  const k = dc.bus.keys
  const volt = usePoint(k.voltage) ?? dc.bus.points.voltage
  const ins = usePoint(k.insulation) ?? dc.bus.points.insulation
  const leak = usePoint(k.leakage) ?? dc.bus.points.leakage
  const soc = usePoint(k.battery_soc) ?? dc.bus.points.battery_soc
  const bat = usePoint(k.battery_power) ?? dc.bus.points.battery_power
  const pv = usePoint(k.pv_power) ?? dc.bus.points.pv_power
  const grid = usePoint(k.grid_power) ?? dc.bus.points.grid_power
  const band = String(dc.bus.band?.value ?? '')
  const op = String(dc.bus.operatingState?.value ?? '')
  const batKW = num(bat)
  return (
    <Card data-testid='dc-panel'>
      <CardHeader>
        <CardTitle className='flex items-center justify-between gap-2'>
          DC microgrid
          {microgrid && (
            <a
              href={microgrid.path}
              className='text-sm font-normal text-muted-foreground underline-offset-4 hover:underline'
            >
              Open the DC microgrid app
            </a>
          )}
        </CardTitle>
        <CardDescription>
          VDE SPEC 90037, {dc.variant} V column · band{' '}
          {dc.bands[band]?.name ?? '—'} · operating state {op || '—'}{' '}
          {dc.operatingStates[op]?.name
            ? `(${dc.operatingStates[op]?.name})`
            : ''}
        </CardDescription>
      </CardHeader>
      <CardContent className='space-y-4'>
        <div className='grid gap-4 sm:grid-cols-3 lg:grid-cols-6'>
          <div>
            <p className='text-xs text-muted-foreground'>Bus voltage</p>
            <p className='text-xl font-light tabular-nums'>
              {formatValue(volt, 0)}
            </p>
          </div>
          <div>
            <p className='text-xs text-muted-foreground'>Insulation</p>
            <p className='text-xl font-light tabular-nums'>
              {formatValue(ins, 0)}
            </p>
          </div>
          <div>
            <p className='text-xs text-muted-foreground'>Residual current</p>
            <p className='text-xl font-light tabular-nums'>
              {formatValue(leak, 1)}
            </p>
          </div>
          <div>
            <p className='text-xs text-muted-foreground'>Battery</p>
            <p className='text-xl font-light tabular-nums'>
              {formatValue(soc, 0)}
            </p>
            <p className='text-xs text-muted-foreground'>
              {batKW === undefined
                ? '—'
                : batKW >= 0
                  ? `charging ${batKW.toFixed(1)} kW`
                  : `discharging ${(-batKW).toFixed(1)} kW`}
            </p>
          </div>
          <div>
            <p className='text-xs text-muted-foreground'>PV</p>
            <p className='text-xl font-light tabular-nums'>
              {formatValue(pv, 1)}
            </p>
          </div>
          <div>
            <p className='text-xs text-muted-foreground'>Grid</p>
            <p className='text-xl font-light tabular-nums'>
              {formatValue(grid, 1)}
            </p>
          </div>
        </div>
        {dc.sectors.length > 0 && (
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>Sector</TableHead>
                <TableHead>State (Table 9.1)</TableHead>
                <TableHead>UA / UB</TableHead>
                <TableHead>Power</TableHead>
                <TableHead>Resistor</TableHead>
                <TableHead>Commands</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {dc.sectors.map((s) => (
                <SectorRow key={s.id} s={s} canCommand={canCommand} />
              ))}
            </TableBody>
          </Table>
        )}
      </CardContent>
    </Card>
  )
}

const lpModes = ['off', 'smart', 'now']
const deyeModes = [
  { action: 'battery.mode.normal', label: 'Normal' },
  { action: 'battery.mode.hold', label: 'Hold' },
  { action: 'battery.mode.charge', label: 'Charge from grid' },
]

function Loadpoint({
  dev,
  n,
  canCommand,
}: {
  dev: DeviceHealth | undefined
  n: number
  canCommand: boolean
}) {
  const id = dev?.id ?? ''
  const power = usePoint(`${id}/lp${n}.charge_power`)
  const mode = usePoint(`${id}/lp${n}.mode`)
  const connected = usePoint(`${id}/lp${n}.connected`)
  const vehicle = usePoint(`${id}/lp${n}.vehicle`)
  const hasMode = dev?.actions?.some((a) => a.name === 'evcc.loadpoint_mode')
  return (
    <div className='flex flex-wrap items-center justify-between gap-2 border-t pt-2 text-sm'>
      <span>
        Loadpoint {n}
        {vehicle?.value ? ` · ${String(vehicle.value)}` : ''} ·{' '}
        {connected?.value ? 'connected' : 'free'} · {formatValue(power, 1)}
      </span>
      <span className='flex gap-1'>
        {hasMode &&
          lpModes.map((m) => (
            <CommandButton
              key={m}
              size='sm'
              variant={mode?.value === m ? 'default' : 'outline'}
              disabled={!canCommand || mode?.value === m}
              request={{
                action: 'evcc.loadpoint_mode',
                target: id,
                channel: n,
                value: m,
              }}
              title={`Loadpoint ${n}: ${m}`}
              description={`evcc switches loadpoint ${n} to the ${m} charge mode.`}
            >
              {m}
            </CommandButton>
          ))}
      </span>
    </div>
  )
}

function EnergyCard({
  id,
  keys,
  loadpoints,
  dev,
}: {
  id: string
  keys: Record<string, string | undefined>
  loadpoints: number[]
  dev?: DeviceHealth
}) {
  const canCommand = useHasRole('operator')
  const allows = useRoleCheck()
  const pv = usePoint(keys['pv.power'] ?? keys['ac.power'])
  const soc = usePoint(keys['battery.soc'] ?? keys['bms.soc'])
  const bat = usePoint(keys['battery.power'])
  const grid = usePoint(keys['grid.power'])
  const home = usePoint(keys['home.power'])
  const batKW = num(bat)
  const gridKW = num(grid)
  const modes = deyeModes.flatMap((m) => {
    const a = dev?.actions?.find((x) => x.name === m.action)
    return a ? [{ ...m, minRole: a.minRole, description: a.description }] : []
  })
  const limit = dev?.actions?.find((a) => a.name === 'sunspec.power_limit')
  return (
    <Card data-testid={`energy-${id}`}>
      <CardHeader className='pb-2'>
        <CardTitle className='text-sm font-medium'>{dev?.name ?? id}</CardTitle>
        <CardDescription>
          {dev?.driver === 'evcc'
            ? 'evcc'
            : dev?.driver === 'sunspec'
              ? 'SunSpec'
              : (dev?.category ?? '')}
        </CardDescription>
      </CardHeader>
      <CardContent className='space-y-2'>
        {keys['pv.power'] || keys['ac.power'] ? (
          <Row
            label={keys['pv.power'] ? 'PV' : 'AC power'}
            value={formatValue(pv, 2)}
          />
        ) : null}
        {soc && (
          <>
            <Row label='Battery' value={formatValue(soc, 0)} />
            <Bar value={num(soc)} warn={30} crit={15} />
          </>
        )}
        {bat && (
          <Row
            label='Battery power'
            value={
              batKW === undefined
                ? '—'
                : batKW >= 0
                  ? `charging ${batKW.toFixed(2)} kW`
                  : `discharging ${(-batKW).toFixed(2)} kW`
            }
          />
        )}
        {grid && (
          <Row
            label='Grid'
            value={
              gridKW === undefined
                ? '—'
                : gridKW >= 0
                  ? `importing ${gridKW.toFixed(2)} kW`
                  : `exporting ${(-gridKW).toFixed(2)} kW`
            }
          />
        )}
        {home && <Row label='Home' value={formatValue(home, 2)} />}
        {(modes.length > 0 || limit) && (
          <div className='flex flex-wrap gap-1 border-t pt-2'>
            {limit && (
              <CommandButton
                size='sm'
                variant='outline'
                disabled={!allows(limit.minRole)}
                request={{ action: limit.name, target: id }}
                title='Active power limit'
                description={`${limit.description} The inverter reads the value back; the command is logged.`}
                confirmText='Set the limit'
                input={{
                  label: 'Power limit',
                  unit: '% of the rating',
                  min: 0,
                  max: 100,
                  step: 1,
                  initial: 100,
                }}
              >
                Power limit
              </CommandButton>
            )}
            {modes.map((m) => (
              <CommandButton
                key={m.action}
                size='sm'
                variant='outline'
                disabled={!allows(m.minRole)}
                request={{ action: m.action, target: id }}
                title={`Battery mode: ${m.label}`}
                description={m.description}
              >
                {m.label}
              </CommandButton>
            ))}
          </div>
        )}
        {loadpoints.sort().map((n) => (
          <Loadpoint key={n} dev={dev} n={n} canCommand={canCommand} />
        ))}
      </CardContent>
    </Card>
  )
}

function Channel({
  dev,
  n,
  canCommand,
}: {
  dev: DeviceHealth
  n: number
  canCommand: boolean
}) {
  const p = (q: string) => `${dev.id}/ch${n}.${q}`
  const v = usePoint(p('voltage'))
  const i = usePoint(p('current'))
  const w = usePoint(p('power'))
  const on = usePoint(p('relay'))
  const isOn = on?.value === true
  return (
    <TableRow>
      <TableCell>Channel {n}</TableCell>
      <TableCell className='tabular-nums'>{formatValue(v, 1)}</TableCell>
      <TableCell className='tabular-nums'>{formatValue(i, 2)}</TableCell>
      <TableCell className='tabular-nums'>{formatValue(w, 0)}</TableCell>
      <TableCell>
        <Badge variant={isOn ? 'default' : 'outline'}>
          {on ? (isOn ? 'on' : 'off') : '—'}
        </Badge>
      </TableCell>
      <TableCell>
        <CommandButton
          size='sm'
          variant='outline'
          disabled={!canCommand || !on}
          destructive={isOn}
          request={{
            action: 'relay.set',
            target: dev.id,
            channel: n,
            value: !isOn,
          }}
          title={`${isOn ? 'Switch off' : 'Switch on'} ${dev.name} channel ${n}`}
          description='The relay switches the channel and every channel in its group.'
        >
          {isOn ? 'Switch off' : 'Switch on'}
        </CommandButton>
      </TableCell>
    </TableRow>
  )
}

function RelayCard({ dev }: { dev: DeviceHealth }) {
  const canCommand = useHasRole('operator')
  return (
    <Card>
      <CardHeader className='pb-2'>
        <CardTitle className='text-sm font-medium'>{dev.name}</CardTitle>
        <CardDescription>
          iON Smart Relay{dev.location ? ` · ${dev.location}` : ''}
        </CardDescription>
      </CardHeader>
      <CardContent>
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>Channel</TableHead>
              <TableHead>Voltage</TableHead>
              <TableHead>Current</TableHead>
              <TableHead>Power</TableHead>
              <TableHead>Relay</TableHead>
              <TableHead />
            </TableRow>
          </TableHeader>
          <TableBody>
            {[1, 2, 3, 4].map((n) => (
              <Channel key={n} dev={dev} n={n} canCommand={canCommand} />
            ))}
          </TableBody>
        </Table>
      </CardContent>
    </Card>
  )
}

// Power devices without a card of their own (PSUs, rack PDUs, meters, or an
// inverter with a custom register map) get a card listing what they
// measure, by their category in config.yaml.
const powerCategories: Record<string, string> = {
  psu: 'PSU',
  pdu: 'PDU',
  meter: 'Meter',
  battery: 'Battery',
  inverter: 'Inverter',
}

function showValue(p: PointState | undefined, m: PointMeta) {
  if (!p || p.value === null || p.value === undefined) return '—'
  let text: string
  if (typeof p.value === 'boolean') text = p.value ? 'yes' : 'no'
  else if (typeof p.value === 'number') {
    const a = Math.abs(p.value)
    text = formatValue(
      { ...p, unit: p.unit ?? m.unit },
      Number.isInteger(p.value) || a >= 100 ? 0 : a >= 10 ? 1 : 2
    )
  } else text = String(p.value)
  return p.quality === 'stale' || p.quality === 'bad'
    ? `${text} (${p.quality})`
    : text
}

function PowerDeviceCard({
  dev,
  metas,
}: {
  dev: DeviceHealth
  metas: PointMeta[]
}) {
  const live = useLive((s) => s.points)
  const shown = metas.slice(0, 12)
  return (
    <Card data-testid={`power-${dev.id}`}>
      <CardHeader className='pb-2'>
        <CardTitle className='text-sm font-medium'>{dev.name}</CardTitle>
        <CardDescription>
          {[powerCategories[dev.category ?? ''], dev.location]
            .filter(Boolean)
            .join(' · ')}
        </CardDescription>
      </CardHeader>
      <CardContent className='space-y-1'>
        {shown.map((m) => (
          <Row
            key={m.key}
            label={m.name ?? m.key.slice(m.key.indexOf('/') + 1)}
            value={showValue(live[m.key], m)}
          />
        ))}
        {metas.length > shown.length && (
          <p className='pt-1 text-xs text-muted-foreground'>
            {metas.length - shown.length} more on the Devices page
          </p>
        )}
      </CardContent>
    </Card>
  )
}

// PowerTab is the power side of the site: UPSs and PSUs, the DC microgrid
// with its sectors, inverters, batteries and evcc, and the AC circuits of
// the relays.
export function PowerTab() {
  const site = useSite()
  const env = useEnv()
  const dc = useLive((s) => s.dc)
  const devices = useLive((s) => s.devices)
  const points = site.data?.points ?? []
  const byID = new Map(devices.map((d) => [d.id, d]))
  const dcDevice = dc?.bus.keys.voltage?.split('/')[0]
  const ups = upsDevices(points)
  const energy = energyDevices(points, dcDevice)
  const relays = relayDevices(devices)
  const chargers = devices
    .filter((d) => d.driver === 'ocpp')
    .map((d) => {
      const conns = new Set<number>()
      for (const m of points) {
        const c = new RegExp(`^${d.id}/c(\\d+)\\.status$`).exec(m.key)
        if (c) conns.add(Number(c[1]))
      }
      return { dev: d, connectors: [...conns].sort((a, b) => a - b) }
    })
  const pue = env.data?.pue
  const covered = new Set<string | undefined>([
    ...ups,
    ...energy.map((e) => e.id),
    ...relays.map((d) => d.id),
    ...chargers.map((c) => c.dev.id),
    dcDevice,
  ])
  const others = devices
    .filter((d) => powerCategories[d.category ?? ''] && !covered.has(d.id))
    .map((d) => ({
      dev: d,
      metas: points.filter(
        (m) =>
          m.key.startsWith(`${d.id}/`) &&
          !/^(comm|clock)\./.test(m.key.slice(d.id.length + 1))
      ),
    }))
  return (
    <div className='space-y-4'>
      {(ups.length > 0 || pue) && (
        <div className='grid gap-4 sm:grid-cols-2 lg:grid-cols-4'>
          {pue && (
            <Card>
              <CardHeader className='pb-2'>
                <CardTitle className='text-sm font-medium'>PUE</CardTitle>
                <CardDescription>Facility power over IT power</CardDescription>
              </CardHeader>
              <CardContent>
                <span className='text-2xl font-light tabular-nums'>
                  {formatValue(pue, 2)}
                </span>
              </CardContent>
            </Card>
          )}
          {ups.map((id) => (
            <UPSCard key={id} id={id} name={byID.get(id)?.name ?? id} />
          ))}
        </div>
      )}
      {dc && <DCPanel dc={dc} />}
      {energy.length > 0 && (
        <div className='grid gap-4 sm:grid-cols-2 lg:grid-cols-3'>
          {energy.map((e) => (
            <EnergyCard
              key={e.id}
              id={e.id}
              keys={e.keys}
              loadpoints={e.loadpoints}
              dev={byID.get(e.id)}
            />
          ))}
        </div>
      )}
      {chargers.length > 0 && (
        <div className='grid gap-4 sm:grid-cols-2 lg:grid-cols-3'>
          {chargers.map((c) => (
            <ChargePointCard
              key={c.dev.id}
              dev={c.dev}
              connectors={c.connectors}
            />
          ))}
        </div>
      )}
      <CircuitsCard />
      {others.length > 0 && (
        <div className='grid gap-4 sm:grid-cols-2 lg:grid-cols-3'>
          {others.map((o) => (
            <PowerDeviceCard key={o.dev.id} dev={o.dev} metas={o.metas} />
          ))}
        </div>
      )}
      {relays.map((d) => (
        <RelayCard key={d.id} dev={d} />
      ))}
      {ups.length === 0 &&
        !dc &&
        energy.length === 0 &&
        relays.length === 0 &&
        chargers.length === 0 &&
        others.length === 0 && (
          <p className='text-sm text-muted-foreground'>
            No power devices are configured: UPSs (driver snmp with
            maps/snmp/ups-mib.yaml), inverters (sunspec, or modbus with a Deye
            map), evcc, OCPP charge points, iON Smart Relays, the dcgrid module,
            or devices with category psu, pdu or meter.
          </p>
        )}
    </div>
  )
}
