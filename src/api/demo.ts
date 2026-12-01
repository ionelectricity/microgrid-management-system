import type { AxiosResponse, InternalAxiosRequestConfig } from 'axios'
import { AxiosError, AxiosHeaders } from 'axios'
import type { LiveMessage } from './live'
import type {
  Alarm,
  AlarmRule,
  AuditHead,
  AuditVerification,
  CircuitStatus,
  CommandRecord,
  CommandRequest,
  DCView,
  DeviceHealth,
  EnergyResult,
  EnergyStep,
  EnvView,
  FloorPlan,
  JournalEvent,
  NotificationRecord,
  NotificationStatus,
  PlanStatus,
  PointMeta,
  PointState,
  ReportsInfo,
  ReportRun,
  SectorView,
  Series,
  Session,
  SiteInfo,
  SystemStatus,
  TariffsInfo,
  TimerStatus,
  User,
} from './types'

let demoActive = import.meta.env.VITE_DEMO === 'true'
let demoLoggedOut = false
let backendProbe: Promise<boolean> | null = null

export function isDemoMode(): boolean {
  return demoActive
}

export function enableDemoMode(): void {
  demoActive = true
}

export function isDemoLoggedOut(): boolean {
  return demoLoggedOut
}

export function isMissingBackendError(err: unknown): boolean {
  if (!(err instanceof AxiosError)) return false
  const res = err.response
  if (!res) return true
  if (res.status === 404 || res.status >= 502) return true
  const ct = String(res.headers?.['content-type'] ?? '')
  if (ct && !ct.includes('json') && typeof res.data === 'string') return true
  return false
}

// Probes /api/v1/auth/me once to decide if a Go backend is present.
// Real Go backends respond with 200 or 401 JSON; static hosts (Vercel) return 404/HTML.
export async function probeBackendForDemo(): Promise<boolean> {
  if (demoActive) return true
  if (backendProbe) return backendProbe
  backendProbe = (async () => {
    try {
      const res = await fetch('/api/v1/auth/me', {
        credentials: 'include',
        headers: { Accept: 'application/json' },
      })
      const ct = res.headers.get('content-type') ?? ''
      if (
        (res.status === 200 || res.status === 401 || res.status === 403) &&
        ct.includes('json')
      ) {
        return false
      }
      demoActive = true
      return true
    } catch {
      demoActive = true
      return true
    } finally {
      backendProbe = null
    }
  })()
  return backendProbe
}

const nowMs = () => Date.now()
const startedIso = new Date(Date.now() - 4 * 3600 * 1000).toISOString()

let demoUsers: User[] = [
  {
    id: 1,
    username: 'demo',
    displayName: 'Demo Administrator',
    email: 'demo@semitronica.pt',
    role: 'admin',
    disabled: false,
    mustChangePassword: false,
    createdAt: new Date(Date.now() - 14 * 86400_000).toISOString(),
    updatedAt: startedIso,
    lastLoginAt: new Date().toISOString(),
  },
  {
    id: 2,
    username: 'op1',
    displayName: 'Night shift',
    email: 'noc@semitronica.pt',
    role: 'operator',
    disabled: false,
    mustChangePassword: false,
    createdAt: new Date(Date.now() - 7 * 86400_000).toISOString(),
    updatedAt: startedIso,
  },
  {
    id: 3,
    username: 'auditor',
    displayName: 'Compliance viewer',
    email: 'audit@semitronica.pt',
    role: 'viewer',
    disabled: false,
    mustChangePassword: false,
    createdAt: new Date(Date.now() - 3 * 86400_000).toISOString(),
    updatedAt: startedIso,
  },
]

let nextUserId = 4
let nextEventId = 105
let nextCmdId = 20
let nextNotifId = 12
let tickCount = 0

function getDemoSession(): Session {
  return {
    user: demoUsers[0],
    csrfToken: 'demo-csrf-token',
    expiresAt: new Date(Date.now() + 24 * 3600_000).toISOString(),
  }
}

const pointMetas: PointMeta[] = [
  {
    key: 'sim-room/zone1.cold.temperature',
    name: 'Zone 1 cold aisle temperature',
    unit: '°C',
    kind: 'number',
  },
  {
    key: 'sim-room/zone1.cold.humidity',
    name: 'Zone 1 cold aisle humidity',
    unit: '%',
    kind: 'number',
  },
  {
    key: 'env/cold-a.dew_point',
    name: 'Cold aisle A dew point',
    unit: '°C',
    kind: 'number',
  },
  {
    key: 'sim-room/zone1.hot.temperature',
    name: 'Zone 1 hot aisle temperature',
    unit: '°C',
    kind: 'number',
  },
  {
    key: 'sim-room/zone1.hot.humidity',
    name: 'Zone 1 hot aisle humidity',
    unit: '%',
    kind: 'number',
  },
  {
    key: 'sim-room/zone1.diff_pressure',
    name: 'Zone 1 cold-hot differential pressure',
    unit: 'Pa',
    kind: 'number',
  },
  {
    key: 'sim-room/zone2.cold.temperature',
    name: 'Zone 2 cold aisle temperature',
    unit: '°C',
    kind: 'number',
  },
  {
    key: 'sim-room/zone2.cold.humidity',
    name: 'Zone 2 cold aisle humidity',
    unit: '%',
    kind: 'number',
  },
  {
    key: 'env/cold-b.dew_point',
    name: 'Cold aisle B dew point',
    unit: '°C',
    kind: 'number',
  },
  {
    key: 'sim-room/zone2.hot.temperature',
    name: 'Zone 2 hot aisle temperature',
    unit: '°C',
    kind: 'number',
  },
  {
    key: 'sim-room/zone2.hot.humidity',
    name: 'Zone 2 hot aisle humidity',
    unit: '%',
    kind: 'number',
  },
  {
    key: 'sim-room/zone2.diff_pressure',
    name: 'Zone 2 cold-hot differential pressure',
    unit: 'Pa',
    kind: 'number',
  },
  { key: 'sim-room/zone1.leak', name: 'Zone 1 leak detected', kind: 'bool' },
  { key: 'sim-room/zone2.leak', name: 'Zone 2 leak detected', kind: 'bool' },
  { key: 'sim-room/zone1.door', name: 'Zone 1 door open', kind: 'bool' },
  { key: 'sim-room/zone2.door', name: 'Zone 2 door open', kind: 'bool' },
  { key: 'sim-room/zone1.smoke', name: 'Zone 1 smoke detected', kind: 'bool' },
  { key: 'sim-room/zone2.smoke', name: 'Zone 2 smoke detected', kind: 'bool' },
  {
    key: 'sim-room/facility.it_power',
    name: 'IT power',
    unit: 'kW',
    kind: 'number',
  },
  {
    key: 'sim-room/facility.power',
    name: 'Facility power',
    unit: 'kW',
    kind: 'number',
  },
  { key: 'env/site.pue', name: 'PUE', kind: 'number' },
  {
    key: 'sim-room/ups.input.voltage',
    name: 'UPS input voltage',
    unit: 'V',
    kind: 'number',
  },
  {
    key: 'sim-room/ups.output.voltage',
    name: 'UPS output voltage',
    unit: 'V',
    kind: 'number',
  },
  {
    key: 'sim-room/ups.output.power',
    name: 'UPS output power',
    unit: 'W',
    kind: 'number',
  },
  {
    key: 'sim-room/ups.output.load',
    name: 'UPS output load',
    unit: '%',
    kind: 'number',
  },
  {
    key: 'sim-room/ups.output.source',
    name: 'UPS output source',
    kind: 'string',
  },
  {
    key: 'sim-room/ups.output.on_battery',
    name: 'UPS on battery',
    kind: 'bool',
  },
  {
    key: 'sim-room/ups.battery.charge',
    name: 'UPS battery charge',
    unit: '%',
    kind: 'number',
  },
  {
    key: 'sim-room/ups.battery.runtime',
    name: 'UPS estimated runtime',
    unit: 'min',
    kind: 'number',
  },
  {
    key: 'sim-room/ups.battery.temperature',
    name: 'UPS battery temperature',
    unit: '°C',
    kind: 'number',
  },
  {
    key: 'sim-room/io.di1',
    name: 'Fire panel alarm (dry contact)',
    kind: 'bool',
  },
  {
    key: 'sim-room/io.di2',
    name: 'Generator running (dry contact)',
    kind: 'bool',
  },
  { key: 'sim-room/io.di3', name: 'Cabinet A door contact', kind: 'bool' },
  {
    key: 'sim-room/io.di4',
    name: 'CRAC common fault (dry contact)',
    kind: 'bool',
  },
  {
    key: 'sim-room/io.do1',
    name: 'Alarm beacon output',
    kind: 'bool',
    writable: true,
  },
  {
    key: 'sim-room/io.do2',
    name: 'Extract fan output',
    kind: 'bool',
    writable: true,
  },
  {
    key: 'sim-dc/bus.voltage',
    name: 'DC bus voltage, L+ to L-',
    unit: 'V',
    kind: 'number',
  },
  {
    key: 'sim-dc/bus.insulation',
    name: 'Insulation resistance',
    unit: 'kΩ',
    kind: 'number',
  },
  {
    key: 'sim-dc/bus.leakage',
    name: 'Residual current',
    unit: 'mA',
    kind: 'number',
  },
  {
    key: 'sim-dc/battery.soc',
    name: 'Battery state of charge',
    unit: '%',
    kind: 'number',
  },
  {
    key: 'sim-dc/battery.power',
    name: 'Battery power, positive charging',
    unit: 'kW',
    kind: 'number',
  },
  { key: 'sim-dc/pv.power', name: 'PV power', unit: 'kW', kind: 'number' },
  {
    key: 'sim-dc/grid.power',
    name: 'Grid power, positive importing',
    unit: 'kW',
    kind: 'number',
  },
  { key: 'sim-dc/sector1.ua', name: 'Sector 1 UA', unit: 'V', kind: 'number' },
  { key: 'sim-dc/sector1.ub', name: 'Sector 1 UB', unit: 'V', kind: 'number' },
  {
    key: 'sim-dc/sector1.power',
    name: 'Sector 1 power',
    unit: 'kW',
    kind: 'number',
  },
  {
    key: 'sim-dc/sector1.temperature',
    name: 'Sector 1 resistor temperature',
    unit: '°C',
    kind: 'number',
  },
  { key: 'sim-dc/sector2.ua', name: 'Sector 2 UA', unit: 'V', kind: 'number' },
  { key: 'sim-dc/sector2.ub', name: 'Sector 2 UB', unit: 'V', kind: 'number' },
  {
    key: 'sim-dc/sector2.power',
    name: 'Sector 2 power',
    unit: 'kW',
    kind: 'number',
  },
  {
    key: 'sim-dc/sector2.temperature',
    name: 'Sector 2 resistor temperature',
    unit: '°C',
    kind: 'number',
  },
  { key: 'sim-dc/sector3.ua', name: 'Sector 3 UA', unit: 'V', kind: 'number' },
  { key: 'sim-dc/sector3.ub', name: 'Sector 3 UB', unit: 'V', kind: 'number' },
  {
    key: 'sim-dc/sector3.power',
    name: 'Sector 3 power',
    unit: 'kW',
    kind: 'number',
  },
  {
    key: 'sim-dc/sector3.temperature',
    name: 'Sector 3 resistor temperature',
    unit: '°C',
    kind: 'number',
  },
  { key: 'carport/status', name: 'Carport station status', kind: 'string' },
  { key: 'carport/vendor', name: 'Vendor', kind: 'string' },
  { key: 'carport/model', name: 'Model', kind: 'string' },
  { key: 'carport/firmware', name: 'Firmware', kind: 'string' },
  {
    key: 'carport/min_current',
    name: 'Minimum current',
    unit: 'A',
    kind: 'number',
  },
  {
    key: 'carport/max_current',
    name: 'Maximum current',
    unit: 'A',
    kind: 'number',
  },
  { key: 'carport/c1.status', name: 'Connector 1 status', kind: 'string' },
  {
    key: 'carport/c1.power',
    name: 'Connector 1 power',
    unit: 'kW',
    kind: 'number',
  },
  {
    key: 'carport/c1.session_energy',
    name: 'Connector 1 session energy',
    unit: 'kWh',
    kind: 'number',
  },
  {
    key: 'carport/c1.current_l1',
    name: 'Connector 1 current L1',
    unit: 'A',
    kind: 'number',
  },
  {
    key: 'carport/c1.limit',
    name: 'Connector 1 limit',
    unit: 'A',
    kind: 'number',
  },
  { key: 'carport/c1.soc', name: 'Vehicle SoC', unit: '%', kind: 'number' },
  { key: 'carport/c1.transaction', name: 'Transaction ID', kind: 'number' },
  {
    key: 'circuit/car-park.power',
    name: 'Car park power',
    unit: 'kW',
    kind: 'number',
  },
  {
    key: 'circuit/car-park.current',
    name: 'Car park current',
    unit: 'A',
    kind: 'number',
  },
  {
    key: 'circuit/car-park.max_power',
    name: 'Car park max power',
    unit: 'kW',
    kind: 'number',
  },
  {
    key: 'circuit/car-park.headroom_power',
    name: 'Car park headroom',
    unit: 'kW',
    kind: 'number',
  },
  { key: 'circuit/car-park.overload', name: 'Car park overload', kind: 'bool' },
  { key: 'circuit/car-park.meter_ok', name: 'Car park meter ok', kind: 'bool' },
  {
    key: 'circuit/car-park.load1.limit',
    name: 'Carport c1 limit',
    unit: 'A',
    kind: 'number',
  },
]

const alarmRules: AlarmRule[] = [
  {
    id: 'cold-a-temperature',
    name: 'Cold aisle A temperature',
    point: 'sim-room/zone1.cold.temperature',
    high: { warning: 27, critical: 32 },
    low: { warning: 15 },
    builtin: false,
    unit: '°C',
  },
  {
    id: 'cold-b-temperature',
    name: 'Cold aisle B temperature',
    point: 'sim-room/zone2.cold.temperature',
    high: { warning: 27, critical: 32 },
    low: { warning: 15 },
    builtin: false,
    unit: '°C',
  },
  {
    id: 'cold-a-humidity',
    name: 'Cold aisle A humidity',
    point: 'sim-room/zone1.cold.humidity',
    high: { warning: 60 },
    low: { warning: 20 },
    builtin: false,
    unit: '%',
  },
  {
    id: 'hot-a-temperature',
    name: 'Hot aisle A temperature',
    point: 'sim-room/zone1.hot.temperature',
    high: { warning: 40, critical: 45 },
    builtin: false,
    unit: '°C',
  },
]

const siteInfo: SiteInfo = {
  site: { id: 'demo', name: 'Simulated site', timezone: 'Europe/Lisbon' },
  version: 'demo',
  modules: {
    envmon: true,
    dcgrid: true,
    energy: true,
    floorplans: true,
    reports: true,
  },
  simulated: true,
  points: pointMetas,
  alarmRules,
  apps: [{ app: 'dc-microgrid', path: '/dashboard' }],
}

const demoPoints: Record<string, PointState> = {}

function setPt(key: string, value: PointState['value'], unit?: string) {
  demoPoints[key] = { key, value, unit, ts: nowMs(), quality: 'simulated' }
}

function initPoints() {
  setPt('sim-room/zone1.cold.temperature', 22.6, '°C')
  setPt('sim-room/zone1.cold.humidity', 47.4, '%')
  setPt('env/cold-a.dew_point', 10.8, '°C')
  setPt('sim-room/zone1.hot.temperature', 29.8, '°C')
  setPt('sim-room/zone1.hot.humidity', 33.2, '%')
  setPt('sim-room/zone1.diff_pressure', 12.1, 'Pa')

  setPt('sim-room/zone2.cold.temperature', 23.1, '°C')
  setPt('sim-room/zone2.cold.humidity', 46.8, '%')
  setPt('env/cold-b.dew_point', 11.1, '°C')
  setPt('sim-room/zone2.hot.temperature', 30.4, '°C')
  setPt('sim-room/zone2.hot.humidity', 32.6, '%')
  setPt('sim-room/zone2.diff_pressure', 11.4, 'Pa')

  setPt('sim-room/zone1.leak', false)
  setPt('sim-room/zone2.leak', false)
  setPt('sim-room/zone1.door', false)
  setPt('sim-room/zone2.door', false)
  setPt('sim-room/zone1.smoke', false)
  setPt('sim-room/zone2.smoke', false)

  setPt('sim-room/facility.it_power', 9.2, 'kW')
  setPt('sim-room/facility.power', 13.1, 'kW')
  setPt('env/site.pue', 1.42)

  setPt('sim-room/ups.input.voltage', 230.6, 'V')
  setPt('sim-room/ups.output.voltage', 230.0, 'V')
  setPt('sim-room/ups.output.power', 9200, 'W')
  setPt('sim-room/ups.output.load', 46, '%')
  setPt('sim-room/ups.output.source', 'normal')
  setPt('sim-room/ups.output.on_battery', false)
  setPt('sim-room/ups.battery.charge', 100, '%')
  setPt('sim-room/ups.battery.runtime', 48, 'min')
  setPt('sim-room/ups.battery.temperature', 24.2, '°C')

  setPt('sim-room/io.di1', false)
  setPt('sim-room/io.di2', false)
  setPt('sim-room/io.di3', false)
  setPt('sim-room/io.di4', false)
  setPt('sim-room/io.do1', false)
  setPt('sim-room/io.do2', true)

  setPt('sim-dc/bus.voltage', 640.2, 'V')
  setPt('sim-dc/bus.insulation', 1980, 'kΩ')
  setPt('sim-dc/bus.leakage', 2.1, 'mA')
  setPt('sim-dc/battery.soc', 64, '%')
  setPt('sim-dc/battery.power', 1.8, 'kW')
  setPt('sim-dc/pv.power', 6.4, 'kW')
  setPt('sim-dc/grid.power', 2.2, 'kW')

  setPt('sim-dc/sector1.ua', 320, 'V')
  setPt('sim-dc/sector1.ub', 320, 'V')
  setPt('sim-dc/sector1.power', 2.4, 'kW')
  setPt('sim-dc/sector1.temperature', 28, '°C')

  setPt('sim-dc/sector2.ua', 320, 'V')
  setPt('sim-dc/sector2.ub', 320, 'V')
  setPt('sim-dc/sector2.power', 3.1, 'kW')
  setPt('sim-dc/sector2.temperature', 29, '°C')

  setPt('sim-dc/sector3.ua', 320, 'V')
  setPt('sim-dc/sector3.ub', 0, 'V')
  setPt('sim-dc/sector3.power', 0, 'kW')
  setPt('sim-dc/sector3.temperature', 25, '°C')

  setPt('carport/status', 'Available')
  setPt('carport/vendor', 'Semitrónica')
  setPt('carport/model', 'OCPP Sim 11kW')
  setPt('carport/firmware', '1.6.4')
  setPt('carport/min_current', 6, 'A')
  setPt('carport/max_current', 16, 'A')
  setPt('carport/c1.status', 'Charging')
  setPt('carport/c1.power', 7.38, 'kW')
  setPt('carport/c1.session_energy', 12.45, 'kWh')
  setPt('carport/c1.current_l1', 10.7, 'A')
  setPt('carport/c1.limit', 10.7, 'A')
  setPt('carport/c1.soc', 71, '%')
  setPt('carport/c1.transaction', 1042)

  setPt('circuit/car-park.power', 7.38, 'kW')
  setPt('circuit/car-park.current', 10.7, 'A')
  setPt('circuit/car-park.max_power', 7.4, 'kW')
  setPt('circuit/car-park.headroom_power', 0.02, 'kW')
  setPt('circuit/car-park.overload', false)
  setPt('circuit/car-park.meter_ok', true)
  setPt('circuit/car-park.load1.limit', 10.7, 'A')
}
initPoints()

const demoAlarms: Alarm[] = [
  {
    id: 1,
    key: 'cold-a-humidity:low',
    ruleId: 'cold-a-humidity',
    name: 'Cold aisle A humidity',
    point: 'sim-room/zone1.cold.humidity',
    severity: 'warning',
    state: 'cleared_unacked',
    message: 'Cold aisle A humidity dipped to 39.2 % (demo alert)',
    value: 39.2,
    limit: 40,
    raisedAt: new Date(Date.now() - 3 * 3600_000).toISOString(),
    clearedAt: new Date(Date.now() - 2.4 * 3600_000).toISOString(),
  },
  {
    id: 2,
    key: 'car-park:headroom',
    ruleId: 'circuit-headroom',
    name: 'Car park feeder near limit',
    point: 'circuit/car-park.power',
    severity: 'warning',
    state: 'active_acked',
    message: 'Carport charger held at 10.7 A to respect 7.4 kW feeder rating',
    value: 7.38,
    limit: 7.4,
    raisedAt: new Date(Date.now() - 45 * 60_000).toISOString(),
    ackedAt: new Date(Date.now() - 40 * 60_000).toISOString(),
    ackedBy: 'demo',
    ackComment: 'Feeder cap active as expected',
  },
]

const demoDevices: DeviceHealth[] = [
  {
    id: 'sim-room',
    name: 'Simulated server room',
    driver: 'simulator',
    category: 'sensor',
    location: 'Room 1',
    status: 'ok',
    simulated: true,
    lastPoll: new Date().toISOString(),
    lastSuccess: new Date().toISOString(),
    latencyMs: 2,
    consecutiveFailures: 0,
    points: 29,
    pollIntervalMs: 1000,
    actions: [
      {
        name: 'io.set',
        minRole: 'operator',
        description:
          'Switches a dry-contact output on the server room simulator.',
      },
    ],
  },
  {
    id: 'sim-dc',
    name: 'Simulated DC bus',
    driver: 'simulator',
    category: 'dc',
    location: 'Power room',
    status: 'ok',
    simulated: true,
    lastPoll: new Date().toISOString(),
    lastSuccess: new Date().toISOString(),
    latencyMs: 2,
    consecutiveFailures: 0,
    points: 31,
    pollIntervalMs: 1000,
  },
  {
    id: 'carport',
    name: 'Carport charger',
    driver: 'ocpp',
    category: 'ev',
    location: 'Car park',
    status: 'ok',
    simulated: true,
    lastPoll: new Date().toISOString(),
    lastSuccess: new Date().toISOString(),
    latencyMs: 4,
    consecutiveFailures: 0,
    points: 13,
    pollIntervalMs: 1000,
    actions: [
      {
        name: 'ocpp.start',
        minRole: 'operator',
        description: 'Starts charging.',
      },
      {
        name: 'ocpp.stop',
        minRole: 'operator',
        description: 'Stops charging.',
      },
      {
        name: 'ocpp.set_current',
        minRole: 'operator',
        description: 'Sets current limit.',
      },
    ],
  },
]

const sectorStateMap: Record<
  number,
  { name: string; desc: string; isError: boolean }
> = {
  1: {
    name: 'Waiting',
    desc: 'The bus is up. Ready to pre-charge.',
    isError: false,
  },
  4: {
    name: 'Closed',
    desc: 'Normal operation: the main contact carries the current.',
    isError: false,
  },
}

const demoSectors: SectorView[] = [
  {
    id: 's1',
    name: 'Sector 1',
    device: 'sim-dc',
    state: 4,
    stateName: 'Closed',
    stateDescription: sectorStateMap[4].desc,
    isError: false,
    points: {
      ua: demoPoints['sim-dc/sector1.ua'],
      ub: demoPoints['sim-dc/sector1.ub'],
      power: demoPoints['sim-dc/sector1.power'],
      temperature: demoPoints['sim-dc/sector1.temperature'],
    },
    keys: {
      ua: 'sim-dc/sector1.ua',
      ub: 'sim-dc/sector1.ub',
      power: 'sim-dc/sector1.power',
      temperature: 'sim-dc/sector1.temperature',
    },
    commands: {
      'sector.precharge': { allowed: false, reason: 'Already closed.' },
      'sector.open': { allowed: true },
      'sector.reset': { allowed: false, reason: 'No fault active.' },
    },
  },
  {
    id: 's2',
    name: 'Sector 2',
    device: 'sim-dc',
    state: 4,
    stateName: 'Closed',
    stateDescription: sectorStateMap[4].desc,
    isError: false,
    points: {
      ua: demoPoints['sim-dc/sector2.ua'],
      ub: demoPoints['sim-dc/sector2.ub'],
      power: demoPoints['sim-dc/sector2.power'],
      temperature: demoPoints['sim-dc/sector2.temperature'],
    },
    keys: {
      ua: 'sim-dc/sector2.ua',
      ub: 'sim-dc/sector2.ub',
      power: 'sim-dc/sector2.power',
      temperature: 'sim-dc/sector2.temperature',
    },
    commands: {
      'sector.precharge': { allowed: false, reason: 'Already closed.' },
      'sector.open': { allowed: true },
      'sector.reset': { allowed: false, reason: 'No fault active.' },
    },
  },
  {
    id: 's3',
    name: 'Sector 3',
    device: 'sim-dc',
    state: 1,
    stateName: 'Waiting',
    stateDescription: sectorStateMap[1].desc,
    isError: false,
    points: {
      ua: demoPoints['sim-dc/sector3.ua'],
      ub: demoPoints['sim-dc/sector3.ub'],
      power: demoPoints['sim-dc/sector3.power'],
      temperature: demoPoints['sim-dc/sector3.temperature'],
    },
    keys: {
      ua: 'sim-dc/sector3.ua',
      ub: 'sim-dc/sector3.ub',
      power: 'sim-dc/sector3.power',
      temperature: 'sim-dc/sector3.temperature',
    },
    commands: {
      'sector.precharge': { allowed: true },
      'sector.open': { allowed: false, reason: 'Sector is already open.' },
      'sector.reset': { allowed: false, reason: 'No fault active.' },
    },
  },
]

function buildDemoDC(): DCView {
  return {
    variant: 540,
    bands: {
      B3: {
        name: 'Nominal',
        description:
          'Normal operating range. Devices run permanently at rated power.',
      },
    },
    operatingStates: {
      A3: {
        name: 'Normal working state',
        description: 'Equipment provides its rated power.',
      },
    },
    bus: {
      band: {
        key: 'dc/bus.band',
        value: 'B3',
        ts: nowMs(),
        quality: 'simulated',
      },
      operatingState: {
        key: 'dc/bus.operating_state',
        value: 'A3',
        ts: nowMs(),
        quality: 'simulated',
      },
      points: {
        voltage: demoPoints['sim-dc/bus.voltage'],
        insulation: demoPoints['sim-dc/bus.insulation'],
        leakage: demoPoints['sim-dc/bus.leakage'],
        battery_soc: demoPoints['sim-dc/battery.soc'],
        battery_power: demoPoints['sim-dc/battery.power'],
        pv_power: demoPoints['sim-dc/pv.power'],
        grid_power: demoPoints['sim-dc/grid.power'],
      },
      keys: {
        voltage: 'sim-dc/bus.voltage',
        insulation: 'sim-dc/bus.insulation',
        leakage: 'sim-dc/bus.leakage',
        battery_soc: 'sim-dc/battery.soc',
        battery_power: 'sim-dc/battery.power',
        pv_power: 'sim-dc/pv.power',
        grid_power: 'sim-dc/grid.power',
      },
    },
    sectors: demoSectors.map((s) => ({ ...s })),
  }
}

const demoCircuits: CircuitStatus[] = [
  {
    id: 'car-park',
    name: 'Car park feeder',
    ratedPower: 7.4,
    ratedCurrent: 32,
    maxPower: 7.4,
    maxCurrent: 32,
    metered: false,
    loads: [
      {
        device: 'carport',
        connector: 1,
        maxCurrent: 16,
        limit: 10.7,
        sent: 10.7,
      },
    ],
  },
]

let demoEvents: JournalEvent[] = [
  {
    id: 104,
    time: new Date(Date.now() - 40 * 60_000).toISOString(),
    kind: 'alarm',
    severity: 'info',
    actor: 'demo',
    source: 'car-park:headroom',
    message: 'alarm acknowledged: Feeder cap active as expected',
  },
  {
    id: 103,
    time: new Date(Date.now() - 45 * 60_000).toISOString(),
    kind: 'alarm',
    severity: 'warning',
    source: 'circuit/car-park.power',
    message: 'Carport charger held at 10.7 A to respect 7.4 kW feeder rating',
  },
  {
    id: 102,
    time: new Date(Date.now() - 2 * 3600_000).toISOString(),
    kind: 'command',
    severity: 'info',
    actor: 'demo',
    source: 'sim-room',
    message: 'io.set io.do2 = true (Extract fan on)',
  },
  {
    id: 101,
    time: startedIso,
    kind: 'system',
    severity: 'info',
    source: 'dc-ems',
    message: 'demo simulator started',
  },
]

let demoNotifications: NotificationRecord[] = [
  {
    id: 11,
    time: new Date(Date.now() - 45 * 60_000).toISOString(),
    alarmKey: 'car-park:headroom',
    event: 'raised',
    policy: 'warnings',
    level: 1,
    channel: 'duty-email',
    recipients: 'duty@example.lan',
    subject: 'WARNING alarm: Car park feeder near limit',
    body: 'Carport charger held at 10.7 A to respect 7.4 kW feeder rating',
    status: 'dry_run',
    attempts: 1,
  },
  {
    id: 10,
    time: new Date(Date.now() - 3 * 3600_000).toISOString(),
    alarmKey: 'cold-a-humidity:low',
    event: 'raised',
    policy: 'warnings',
    level: 1,
    channel: 'log',
    subject: 'WARNING alarm: Cold aisle A humidity',
    body: 'Cold aisle A humidity dipped to 39.2 %',
    status: 'dry_run',
    attempts: 1,
  },
]

let demoReports: ReportsInfo = {
  schedules: [
    {
      id: 'daily',
      name: 'Daily site report',
      period: 'day',
      at: '06:00',
      channels: ['duty-email'],
      next: new Date(Date.now() + 12 * 3600_000).toISOString(),
      last: {
        period: new Date(Date.now() - 86400_000).toISOString().slice(0, 10),
        from: new Date(Date.now() - 2 * 86400_000).toISOString(),
        to: new Date(Date.now() - 86400_000).toISOString(),
        at: new Date(Date.now() - 18 * 3600_000).toISOString(),
        file: `demo-daily-${new Date(Date.now() - 86400_000).toISOString().slice(0, 10)}.pdf`,
        bytes: 42810,
        sent: ['duty-email'],
      },
    },
    {
      id: 'monthly',
      name: 'Monthly site report',
      period: 'month',
      at: '07:00',
      channels: ['duty-email'],
      next: new Date(Date.now() + 15 * 86400_000).toISOString(),
    },
  ],
  archive: [
    {
      name: `demo-daily-${new Date(Date.now() - 86400_000).toISOString().slice(0, 10)}.pdf`,
      bytes: 42810,
      modified: new Date(Date.now() - 18 * 3600_000).toISOString(),
    },
  ],
}

let liveEmit: ((msg: LiveMessage) => void) | null = null

function jitter(
  key: string,
  min: number,
  max: number,
  step: number,
  unit?: string
) {
  const cur = Number(demoPoints[key]?.value ?? (min + max) / 2)
  const delta = (Math.random() - 0.5) * 2 * step
  const next = Math.round(Math.min(max, Math.max(min, cur + delta)) * 100) / 100
  setPt(key, next, unit)
  return demoPoints[key]
}

function stepSimulator(): PointState[] {
  tickCount++
  const changed: PointState[] = [
    jitter('sim-room/zone1.cold.temperature', 21.8, 23.8, 0.08, '°C'),
    jitter('sim-room/zone1.cold.humidity', 44, 51, 0.25, '%'),
    jitter('sim-room/zone1.hot.temperature', 28.5, 31.5, 0.1, '°C'),
    jitter('sim-room/zone1.diff_pressure', 10.5, 13.5, 0.15, 'Pa'),
    jitter('sim-room/zone2.cold.temperature', 22.0, 24.0, 0.08, '°C'),
    jitter('sim-room/zone2.cold.humidity', 44, 51, 0.25, '%'),
    jitter('sim-room/zone2.hot.temperature', 29.0, 32.0, 0.1, '°C'),
    jitter('sim-room/facility.it_power', 8.5, 10.2, 0.1, 'kW'),
    jitter('sim-room/ups.input.voltage', 228.5, 232.5, 0.2, 'V'),
    jitter('sim-room/ups.output.load', 42, 52, 0.5, '%'),
    jitter('sim-dc/bus.voltage', 636, 646, 0.5, 'V'),
    jitter('sim-dc/pv.power', 4.5, 7.8, 0.15, 'kW'),
    jitter('sim-dc/battery.power', -1.5, 3.2, 0.15, 'kW'),
    jitter('sim-dc/grid.power', 0.8, 3.8, 0.15, 'kW'),
  ]

  const it = Number(demoPoints['sim-room/facility.it_power'].value)
  const fac = Math.round(it * 1.42 * 100) / 100
  setPt('sim-room/facility.power', fac, 'kW')
  setPt('env/site.pue', Math.round((fac / it) * 100) / 100)
  changed.push(
    demoPoints['sim-room/facility.power'],
    demoPoints['env/site.pue']
  )

  if (demoPoints['carport/c1.status']?.value === 'Charging') {
    const sess = Number(demoPoints['carport/c1.session_energy']?.value ?? 12)
    setPt(
      'carport/c1.session_energy',
      Math.round((sess + 0.002) * 1000) / 1000,
      'kWh'
    )
    changed.push(demoPoints['carport/c1.session_energy'])
  }

  if (tickCount % 5 === 0) {
    const nowIso = new Date().toISOString()
    for (const d of demoDevices) {
      d.lastPoll = nowIso
      d.lastSuccess = nowIso
    }
  }
  return changed
}

export function startDemoLive(emit: (msg: LiveMessage) => void): () => void {
  liveEmit = emit
  emit({
    type: 'snapshot',
    points: Object.values(demoPoints),
    alarms: { alarms: [...demoAlarms] },
    devices: [...demoDevices],
    dc: buildDemoDC(),
  })
  const timer = setInterval(() => {
    const delta = stepSimulator()
    emit({ type: 'delta', points: delta })
  }, 1000)
  return () => {
    clearInterval(timer)
    if (liveEmit === emit) liveEmit = null
  }
}

function buildEnv(): EnvView {
  const limits: Record<string, AlarmRule[]> = {}
  for (const r of alarmRules) {
    limits[r.point] = [...(limits[r.point] ?? []), r]
  }
  return {
    zones: [
      {
        id: 'cold-a',
        name: 'Cold aisle A',
        kind: 'cold_aisle',
        points: {
          temperature: demoPoints['sim-room/zone1.cold.temperature'],
          humidity: demoPoints['sim-room/zone1.cold.humidity'],
          dew_point: demoPoints['env/cold-a.dew_point'],
          diff_pressure: demoPoints['sim-room/zone1.diff_pressure'],
        },
        keys: {
          temperature: 'sim-room/zone1.cold.temperature',
          humidity: 'sim-room/zone1.cold.humidity',
          dew_point: 'env/cold-a.dew_point',
          diff_pressure: 'sim-room/zone1.diff_pressure',
        },
        extra: [
          demoPoints['sim-room/zone1.leak'],
          demoPoints['sim-room/zone1.door'],
        ],
      },
      {
        id: 'hot-a',
        name: 'Hot aisle A',
        kind: 'hot_aisle',
        points: {
          temperature: demoPoints['sim-room/zone1.hot.temperature'],
          humidity: demoPoints['sim-room/zone1.hot.humidity'],
        },
        keys: {
          temperature: 'sim-room/zone1.hot.temperature',
          humidity: 'sim-room/zone1.hot.humidity',
        },
        extra: [],
      },
      {
        id: 'cold-b',
        name: 'Cold aisle B',
        kind: 'cold_aisle',
        points: {
          temperature: demoPoints['sim-room/zone2.cold.temperature'],
          humidity: demoPoints['sim-room/zone2.cold.humidity'],
          dew_point: demoPoints['env/cold-b.dew_point'],
          diff_pressure: demoPoints['sim-room/zone2.diff_pressure'],
        },
        keys: {
          temperature: 'sim-room/zone2.cold.temperature',
          humidity: 'sim-room/zone2.cold.humidity',
          dew_point: 'env/cold-b.dew_point',
          diff_pressure: 'sim-room/zone2.diff_pressure',
        },
        extra: [
          demoPoints['sim-room/zone2.leak'],
          demoPoints['sim-room/zone2.door'],
        ],
      },
      {
        id: 'hot-b',
        name: 'Hot aisle B',
        kind: 'hot_aisle',
        points: {
          temperature: demoPoints['sim-room/zone2.hot.temperature'],
          humidity: demoPoints['sim-room/zone2.hot.humidity'],
        },
        keys: {
          temperature: 'sim-room/zone2.hot.temperature',
          humidity: 'sim-room/zone2.hot.humidity',
        },
        extra: [],
      },
    ],
    pue: demoPoints['env/site.pue'],
    limits,
  }
}

function buildHistory(pointsParam: string): Series[] {
  const keys = pointsParam
    .split(',')
    .map((s) => s.trim())
    .filter(Boolean)
  const now = Date.now()
  const stepMs = 15 * 60_000
  const count = 96
  return keys.map((key, idx) => {
    const base = Number(demoPoints[key]?.value ?? 23)
    const pts = Array.from({ length: count }, (_, i) => {
      const ts = now - (count - 1 - i) * stepMs
      const wave = Math.sin((i / count) * Math.PI * 2 + idx * 0.7) * 0.8
      const avg = Math.round((base + wave) * 100) / 100
      return { ts, avg, min: avg - 0.2, max: avg + 0.2, n: 15 }
    })
    return { key, stepMs, points: pts }
  })
}

function buildEnergy(step: EnergyStep): EnergyResult {
  const now = new Date()
  const start = new Date(
    now.getFullYear(),
    now.getMonth(),
    now.getDate()
  ).getTime()
  const stepMs =
    step === '15m' ? 15 * 60_000 : step === '1h' ? 3600_000 : 86400_000
  const count = step === '15m' ? 48 : step === '1h' ? 24 : 14
  const makeSeries = (
    id: string,
    name: string,
    group: string,
    baseKwh: number,
    retBase = 0
  ) => {
    let totalE = 0
    let totalR = 0
    let totalCost = 0
    const buckets = Array.from({ length: count }, (_, i) => {
      const ts = start + i * stepMs
      const e =
        Math.round(baseKwh * (0.75 + 0.5 * Math.abs(Math.sin(i / 4))) * 100) /
        100
      const r =
        Math.round(retBase * (0.6 + 0.4 * Math.abs(Math.cos(i / 5))) * 100) /
        100
      const cost =
        group === 'grid' ? Math.round(e * 0.19 * 100) / 100 : undefined
      totalE += e
      totalR += r
      if (cost !== undefined) totalCost += cost
      return {
        ts,
        energy: e,
        returnEnergy: r,
        cost,
        priced: cost !== undefined ? e : undefined,
        slots: 1,
        expected: 1,
      }
    })
    return {
      meter: { id, name, group, active: true },
      buckets,
      energy: Math.round(totalE * 100) / 100,
      returnEnergy: Math.round(totalR * 100) / 100,
      cost: group === 'grid' ? Math.round(totalCost * 100) / 100 : undefined,
    }
  }
  const series = [
    makeSeries('sim-dc.grid', 'DC bus grid', 'grid', 1.1, 0.25),
    makeSeries('sim-dc.pv', 'DC bus PV', 'pv', 1.6),
    makeSeries('sim-dc.battery', 'DC bus battery', 'battery', 0.7, 0.6),
    makeSeries('sim-room.facility', 'Facility', 'facility', 3.2),
    makeSeries('sim-room.it', 'IT load', 'it', 2.3),
    makeSeries('carport.c1', 'Carport charger', 'ev', 1.4),
  ]
  const groups: EnergyResult['groups'] = {}
  for (const s of series) {
    groups[s.meter.group] = {
      energy: s.energy,
      returnEnergy: s.returnEnergy,
      cost: s.cost,
    }
  }
  return {
    from: new Date(start).toISOString(),
    to: new Date(start + count * stepMs).toISOString(),
    step,
    series,
    groups,
    currency: 'EUR',
  }
}

function buildTariffs(): TariffsInfo {
  const now = Date.now()
  const rates = Array.from({ length: 24 }, (_, i) => {
    const start = new Date(now + i * 3600_000)
    const end = new Date(now + (i + 1) * 3600_000)
    const hr = start.getHours()
    const value = hr >= 22 || hr < 8 ? 0.12 : hr >= 18 && hr < 21 ? 0.32 : 0.21
    return { start: start.toISOString(), end: end.toISOString(), value }
  })
  return {
    currency: 'EUR',
    tariffs: [
      {
        kind: 'grid',
        source: 'periods',
        now: rates[0].value,
        period:
          rates[0].value === 0.12
            ? 'off-peak'
            : rates[0].value === 0.32
              ? 'peak'
              : 'day',
        rates,
      },
      {
        kind: 'feedin',
        source: 'fixed',
        now: 0.05,
        rates: rates.map((r) => ({ ...r, value: 0.05 })),
      },
    ],
  }
}

function buildPlans(): PlanStatus[] {
  const now = new Date()
  const targetDate = new Date(
    now.getFullYear(),
    now.getMonth(),
    now.getDate() + 1,
    7,
    0
  )
  const windowStart = new Date(
    now.getFullYear(),
    now.getMonth(),
    now.getDate(),
    20,
    0
  )
  const nextStart = new Date(
    now.getFullYear(),
    now.getMonth(),
    now.getDate() + 1,
    2,
    0
  )
  return [
    {
      id: 'night-purge',
      name: 'Night purge in the cheapest two hours',
      tariff: 'grid',
      prefer: 'cheapest',
      duration: '2h0m0s',
      by: '07:00',
      days: ['daily'],
      window: '11h',
      role: 'operator',
      disabled: false,
      start: 'io.set',
      stop: 'io.set',
      target: targetDate.toISOString(),
      windowStart: windowStart.toISOString(),
      ranSeconds: 0,
      active: false,
      averagePrice: 0.12,
      plan: [
        {
          start: nextStart.toISOString(),
          end: new Date(nextStart.getTime() + 2 * 3600_000).toISOString(),
          value: 0.12,
        },
      ],
    },
  ]
}

function buildFloorPlans(): FloorPlan[] {
  return [
    {
      id: 'site',
      name: 'Site plan',
      width: 1200,
      height: 700,
      image: `${import.meta.env.BASE_URL}images/demo-site.svg`,
      markers: [
        {
          x: 300,
          y: 125,
          label: 'Zone 1 hot aisle',
          points: [
            'sim-room/zone1.hot.temperature',
            'sim-room/zone1.hot.humidity',
          ],
        },
        {
          x: 300,
          y: 230,
          label: 'Zone 1 cold aisle',
          points: [
            'sim-room/zone1.cold.temperature',
            'sim-room/zone1.cold.humidity',
            'sim-room/zone1.diff_pressure',
          ],
        },
        {
          x: 540,
          y: 330,
          label: 'Zone 1 floor',
          points: ['sim-room/zone1.leak', 'sim-room/zone1.smoke'],
        },
        {
          x: 300,
          y: 460,
          label: 'Zone 2 cold aisle',
          points: [
            'sim-room/zone2.cold.temperature',
            'sim-room/zone2.cold.humidity',
            'sim-room/zone2.diff_pressure',
          ],
        },
        {
          x: 300,
          y: 565,
          label: 'Zone 2 hot aisle',
          points: [
            'sim-room/zone2.hot.temperature',
            'sim-room/zone2.hot.humidity',
          ],
        },
        {
          x: 620,
          y: 505,
          label: 'Room 1 door',
          points: ['sim-room/zone1.door'],
        },
        {
          x: 700,
          y: 145,
          label: 'DC bus',
          device: 'sim-dc',
          points: [
            'sim-dc/bus.voltage',
            'sim-dc/bus.insulation',
            'sim-dc/bus.leakage',
          ],
        },
        {
          x: 785,
          y: 145,
          label: 'Battery',
          points: ['sim-dc/battery.soc', 'sim-dc/battery.power'],
        },
        {
          x: 740,
          y: 300,
          label: 'UPS',
          points: [
            'sim-room/ups.output.load',
            'sim-room/ups.battery.charge',
            'sim-room/ups.output.source',
          ],
        },
        {
          x: 1030,
          y: 150,
          label: 'Carport charger',
          device: 'carport',
          points: ['carport/c1.status', 'carport/c1.power', 'carport/c1.limit'],
        },
      ],
    },
  ]
}

function buildNotificationStatus(): NotificationStatus {
  return {
    channels: [
      {
        id: 'log',
        name: 'Log',
        type: 'log',
        dryRun: false,
        recipients: '',
        health: {
          lastSent: demoNotifications[0]?.time,
          failing: false,
          queued: 0,
        },
      },
      {
        id: 'noc-webhook',
        name: 'NOC webhook',
        type: 'webhook',
        dryRun: true,
        recipients: 'https://noc.example.lan/hooks/dc-ems',
        health: { failing: false, queued: 0 },
      },
      {
        id: 'duty-email',
        name: 'Duty e-mail',
        type: 'email',
        dryRun: true,
        recipients: 'duty@example.lan',
        health: {
          lastSent: demoNotifications[0]?.time,
          failing: false,
          queued: 0,
        },
      },
      {
        id: 'duty-sms',
        name: 'Duty SMS',
        type: 'sms',
        dryRun: true,
        recipients: '+351910000000',
        health: { failing: false, queued: 0 },
      },
    ],
    policies: [
      {
        id: 'critical',
        name: 'Critical alarms',
        match: { severities: ['critical'] },
        delay: '10s',
        repeat: '15m',
        notifyAck: true,
        escalation: [
          { after: '0s', channels: ['log', 'noc-webhook', 'duty-email'] },
          { after: '15m', channels: ['duty-sms'] },
        ],
      },
      {
        id: 'warnings',
        name: 'Warnings',
        match: { severities: ['warning'] },
        delay: '2m',
        escalation: [{ after: '0s', channels: ['log', 'duty-email'] }],
      },
    ],
    pending: [],
    schedules: [
      {
        id: 'maintenance-window',
        name: 'Maintenance window',
        effect: 'silence',
        points: ['sim-room/*'],
        active: false,
        weekly: [{ days: ['sun'], from: '02:00', to: '04:00' }],
      },
    ],
  }
}

function buildTimers(): TimerStatus[] {
  return [
    {
      id: 'fan-day',
      name: 'Extract fan on in the morning',
      at: '08:00',
      days: ['weekdays'],
      role: 'operator',
      disabled: false,
      command: 'io.set sim-room io.do2',
      value: true,
      next: new Date(Date.now() + 10 * 3600_000).toISOString(),
      last: {
        at: new Date(Date.now() - 10 * 3600_000).toISOString(),
        status: 'sent',
      },
    },
    {
      id: 'fan-night',
      name: 'Extract fan off in the evening',
      at: '20:00',
      days: ['daily'],
      role: 'operator',
      disabled: false,
      command: 'io.set sim-room io.do2',
      value: false,
      next: new Date(Date.now() + 2 * 3600_000).toISOString(),
    },
  ]
}

const auditHeadHash =
  '9e4c7f21a08b5e3c1428d40b1b6d9f3a8a7e0215e9c3b6421d0f94a8e31c7b52'

function buildSystem(): SystemStatus {
  return {
    version: 'demo',
    started: startedIso,
    clock: { known: true, synced: true, maxErrorNs: 1_200_000 },
    journal: { dropped: 0, failed: 0 },
    audit: { id: nextEventId - 1, hash: auditHeadHash, keyed: true },
    snmpAgent: {
      addrs: ['127.0.0.1:16161'],
      engineId: '80001370017f000001',
      users: null,
      v2c: true,
    },
    snmpTraps: { listen: ['127.0.0.1:16162'], received: 0, rules: 1 },
    sntpServer: {
      synced: true,
      local: true,
      stratum: 2,
      refId: 'LOCL',
      served: 142,
      refused: 0,
    },
  }
}

function handleCommand(req: CommandRequest): CommandRecord {
  const time = new Date().toISOString()
  if (req.action === 'io.set' && req.point) {
    const key = `${req.target}/${req.point}`
    setPt(key, Boolean(req.value))
    liveEmit?.({ type: 'delta', points: [demoPoints[key]] })
  } else if (
    req.action === 'sector.precharge' ||
    req.action === 'sector.open'
  ) {
    const s = demoSectors.find((x) => x.id === req.target)
    if (s) {
      const nextState = req.action === 'sector.precharge' ? 4 : 1
      s.state = nextState
      s.stateName = sectorStateMap[nextState].name
      s.stateDescription = sectorStateMap[nextState].desc
      s.commands = {
        'sector.precharge':
          nextState === 1
            ? { allowed: true }
            : { allowed: false, reason: 'Already closed.' },
        'sector.open':
          nextState === 4
            ? { allowed: true }
            : { allowed: false, reason: 'Sector is already open.' },
        'sector.reset': { allowed: false, reason: 'No fault active.' },
      }
      const n = s.id.slice(1)
      setPt(`sim-dc/sector${n}.ub`, nextState === 4 ? 320 : 0, 'V')
      setPt(`sim-dc/sector${n}.power`, nextState === 4 ? 2.4 : 0, 'kW')
      liveEmit?.({ type: 'dc', dc: buildDemoDC() })
    }
  } else if (req.action === 'ocpp.start') {
    setPt('carport/c1.status', 'Charging')
    setPt('carport/c1.power', 7.38, 'kW')
    setPt('carport/c1.current_l1', 10.7, 'A')
    setPt('carport/c1.transaction', 1043)
    liveEmit?.({ type: 'delta', points: Object.values(demoPoints) })
  } else if (req.action === 'ocpp.stop') {
    setPt('carport/c1.status', 'Preparing')
    setPt('carport/c1.power', 0, 'kW')
    setPt('carport/c1.current_l1', 0, 'A')
    setPt('carport/c1.transaction', 0)
    liveEmit?.({ type: 'delta', points: Object.values(demoPoints) })
  } else if (req.action === 'ocpp.set_current') {
    const limit = Number(req.value ?? 10.7)
    setPt('carport/c1.limit', limit, 'A')
    setPt('carport/c1.current_l1', Math.min(limit, 10.7), 'A')
    liveEmit?.({
      type: 'delta',
      points: [
        demoPoints['carport/c1.limit'],
        demoPoints['carport/c1.current_l1'],
      ],
    })
  }

  const msg = `${req.action}${req.point ? ` ${req.point}` : ''}${req.value !== undefined ? ` = ${String(req.value)}` : ''}${req.reason ? ` (${req.reason})` : ''}`
  demoEvents = [
    {
      id: nextEventId++,
      time,
      kind: 'command',
      severity: 'info',
      actor: 'demo',
      source: req.target,
      message: msg,
    },
    ...demoEvents,
  ]
  return {
    id: nextCmdId++,
    time,
    user: 'demo',
    action: req.action,
    target: req.target,
    status: 'confirmed',
    message: msg,
  }
}

function parseBody(data: unknown): Record<string, unknown> {
  if (!data) return {}
  if (typeof data === 'string') {
    try {
      return JSON.parse(data) as Record<string, unknown>
    } catch {
      return {}
    }
  }
  return data as Record<string, unknown>
}

function ok<T>(config: InternalAxiosRequestConfig, data: T): AxiosResponse<T> {
  return {
    data,
    status: 200,
    statusText: 'OK',
    headers: new AxiosHeaders({ 'content-type': 'application/json' }),
    config,
  }
}

function notFound(config: InternalAxiosRequestConfig, detail: string): never {
  throw new AxiosError(detail, 'ERR_BAD_REQUEST', config, undefined, {
    data: { title: 'Not Found', status: 404, detail },
    status: 404,
    statusText: 'Not Found',
    headers: new AxiosHeaders({ 'content-type': 'application/json' }),
    config,
  })
}

export async function demoRequest<T = unknown>(
  config: InternalAxiosRequestConfig
): Promise<AxiosResponse<T>> {
  const method = (config.method ?? 'get').toUpperCase()
  const rawUrl = config.url ?? '/'
  const path = rawUrl.split('?')[0].replace(/^\/api\/v1/, '')
  const params = (config.params ?? {}) as Record<string, string | undefined>
  const body = parseBody(config.data)

  if (method === 'POST' && path === '/auth/login') {
    demoLoggedOut = false
    return ok(config, getDemoSession() as T)
  }
  if (method === 'POST' && path === '/auth/logout') {
    demoLoggedOut = true
    return ok(config, undefined as T)
  }
  if (method === 'GET' && path === '/auth/me') {
    return ok(config, getDemoSession() as T)
  }
  if (method === 'POST' && path === '/auth/password') {
    return ok(config, getDemoSession() as T)
  }

  if (method === 'GET' && path === '/site') return ok(config, siteInfo as T)
  if (method === 'GET' && path === '/env') return ok(config, buildEnv() as T)
  if (method === 'GET' && path === '/dc') return ok(config, buildDemoDC() as T)
  if (method === 'GET' && path === '/history') {
    return ok(config, { series: buildHistory(params.points ?? '') } as T)
  }

  if (method === 'GET' && path === '/alarms/history') {
    return ok(config, [...demoAlarms] as T)
  }
  if (method === 'POST' && path.startsWith('/alarms/')) {
    const parts = path.split('/')
    const key = decodeURIComponent(parts[2] ?? '')
    const action = parts[3]
    const alarm = demoAlarms.find((a) => a.key === key)
    if (!alarm) notFound(config, 'alarm not found')
    if (action === 'ack') {
      alarm.state = alarm.clearedAt ? 'closed' : 'active_acked'
      alarm.ackedAt = new Date().toISOString()
      alarm.ackedBy = 'demo'
      if (body.comment) alarm.ackComment = String(body.comment)
    } else if (action === 'shelve') {
      alarm.state = 'shelved'
      alarm.shelvedUntil = new Date(Date.now() + 3600_000).toISOString()
      alarm.shelvedBy = 'demo'
      if (body.reason) alarm.shelveReason = String(body.reason)
    } else if (action === 'unshelve') {
      alarm.state = 'active_unacked'
      alarm.shelvedUntil = undefined
    }
    liveEmit?.({ type: 'alarms', alarms: [...demoAlarms] })
    return ok(config, alarm as T)
  }

  if (method === 'GET' && path === '/notifications/status') {
    return ok(config, buildNotificationStatus() as T)
  }
  if (method === 'GET' && path === '/notifications') {
    return ok(config, [...demoNotifications] as T)
  }
  if (method === 'POST' && path === '/notifications/test') {
    const channel = String(body.channel ?? 'log')
    const rec: NotificationRecord = {
      id: nextNotifId++,
      time: new Date().toISOString(),
      event: 'test',
      level: 1,
      channel,
      recipients: channel === 'log' ? '' : 'demo@semitronica.pt',
      subject: `Test message on ${channel}`,
      body: 'Demo test notification logged in browser memory.',
      status: channel === 'log' ? 'sent' : 'dry_run',
      attempts: 1,
    }
    demoNotifications = [rec, ...demoNotifications]
    return ok(config, rec as T)
  }

  if (method === 'GET' && path === '/timers')
    return ok(config, buildTimers() as T)
  if (method === 'GET' && path === '/system')
    return ok(config, buildSystem() as T)
  if (method === 'GET' && path === '/audit') {
    return ok(config, {
      id: nextEventId - 1,
      hash: auditHeadHash,
      keyed: true,
    } as AuditHead as T)
  }
  if (method === 'GET' && path === '/audit/verify') {
    const res: AuditVerification = {
      ok: true,
      checked: demoEvents.length,
      legacy: 0,
      startAfter: 0,
      firstId: demoEvents[demoEvents.length - 1]?.id,
      lastId: demoEvents[0]?.id,
      head: auditHeadHash,
      keyed: true,
      duration: '1.4ms',
    }
    return ok(config, res as T)
  }
  if (method === 'GET' && path === '/events') {
    const actor = (params.actor ?? '').toLowerCase()
    const kind = params.kind ?? ''
    const list = demoEvents.filter(
      (e) =>
        (!actor || (e.actor ?? '').toLowerCase().includes(actor)) &&
        (!kind || e.kind === kind)
    )
    return ok(config, list as T)
  }
  if (method === 'POST' && path === '/commands') {
    return ok(config, handleCommand(body as unknown as CommandRequest) as T)
  }

  if (method === 'GET' && path === '/energy') {
    return ok(config, buildEnergy((params.step as EnergyStep) || '1h') as T)
  }
  if (method === 'GET' && path === '/tariffs')
    return ok(config, buildTariffs() as T)
  if (method === 'GET' && path === '/plans')
    return ok(config, buildPlans() as T)
  if (method === 'GET' && path === '/circuits')
    return ok(config, [...demoCircuits] as T)
  if (
    method === 'POST' &&
    path.startsWith('/circuits/') &&
    path.endsWith('/limits')
  ) {
    const id = path.split('/')[2]
    const c = demoCircuits.find((x) => x.id === id)
    if (!c) notFound(config, 'circuit not found')
    const p = Number(body.maxPower ?? 0)
    const i = Number(body.maxCurrent ?? 0)
    c.maxPower = p > 0 ? p : c.ratedPower
    c.maxCurrent = i > 0 ? i : c.ratedCurrent
    setPt(`circuit/${id}.max_power`, c.maxPower ?? 0, 'kW')
    return ok(config, { ...c } as T)
  }

  if (method === 'GET' && path === '/floorplans')
    return ok(config, buildFloorPlans() as T)
  if (method === 'GET' && path === '/reports')
    return ok(config, { ...demoReports } as T)
  if (
    method === 'POST' &&
    path.startsWith('/reports/') &&
    path.endsWith('/run')
  ) {
    const id = path.split('/')[2]
    const sched = demoReports.schedules.find((s) => s.id === id)
    const today = new Date().toISOString().slice(0, 10)
    const file = `demo-${id}-${today}.pdf`
    const run: ReportRun = {
      period: today,
      from: new Date(Date.now() - 86400_000).toISOString(),
      to: new Date().toISOString(),
      at: new Date().toISOString(),
      file,
      bytes: 44120,
      sent: ['duty-email'],
    }
    if (sched) sched.last = run
    demoReports = {
      ...demoReports,
      archive: [
        { name: file, bytes: run.bytes, modified: run.at },
        ...demoReports.archive.filter((a) => a.name !== file),
      ],
    }
    return ok(config, run as T)
  }

  if (method === 'GET' && path === '/users')
    return ok(config, [...demoUsers] as T)
  if (method === 'POST' && path === '/users') {
    const u: User = {
      id: nextUserId++,
      username: String(body.username ?? 'user'),
      displayName: String(body.displayName ?? ''),
      email: String(body.email ?? ''),
      role: (body.role as User['role']) ?? 'viewer',
      disabled: false,
      mustChangePassword: true,
      createdAt: new Date().toISOString(),
      updatedAt: new Date().toISOString(),
    }
    demoUsers = [...demoUsers, u]
    return ok(config, u as T)
  }
  if (method === 'PATCH' && path.startsWith('/users/')) {
    const id = Number(path.split('/')[2])
    const idx = demoUsers.findIndex((u) => u.id === id)
    if (idx === -1) notFound(config, 'user not found')
    demoUsers[idx] = {
      ...demoUsers[idx],
      displayName:
        body.displayName !== undefined
          ? String(body.displayName)
          : demoUsers[idx].displayName,
      email:
        body.email !== undefined ? String(body.email) : demoUsers[idx].email,
      role: (body.role as User['role']) ?? demoUsers[idx].role,
      disabled:
        body.disabled !== undefined
          ? Boolean(body.disabled)
          : demoUsers[idx].disabled,
      updatedAt: new Date().toISOString(),
    }
    return ok(config, demoUsers[idx] as T)
  }
  if (method === 'DELETE' && path.startsWith('/users/')) {
    const id = Number(path.split('/')[2])
    demoUsers = demoUsers.filter((u) => u.id !== id)
    return ok(config, undefined as T)
  }

  notFound(config, `unknown demo route ${method} ${path}`)
}

export function demoHistoryCsvUrl(points: string[]): string {
  const series = buildHistory(points.join(','))
  const lines = ['time,point,avg']
  for (const s of series) {
    for (const p of s.points) {
      lines.push(`${new Date(p.ts).toISOString()},${s.key},${p.avg}`)
    }
  }
  return URL.createObjectURL(new Blob([lines.join('\n')], { type: 'text/csv' }))
}

export function demoEnergyCsvUrl(p: { step: string }): string {
  const res = buildEnergy((p.step as EnergyStep) || '1h')
  const lines = ['start,meter,name,group,energy_kwh,return_kwh,cost_eur']
  for (const s of res.series) {
    for (const b of s.buckets) {
      lines.push(
        `${new Date(b.ts).toISOString()},${s.meter.id},${s.meter.name},${s.meter.group},${b.energy},${b.returnEnergy},${b.cost ?? ''}`
      )
    }
  }
  return URL.createObjectURL(new Blob([lines.join('\n')], { type: 'text/csv' }))
}

export function demoReportUrl(from: Date, to: Date): string {
  const summary = `Digital Current EMS Demo Report\nFrom: ${from.toISOString()}\nTo: ${to.toISOString()}\nSite: Simulated site\n`
  return URL.createObjectURL(new Blob([summary], { type: 'text/plain' }))
}
