// Types of the dc-ems backend API (backend/docs/api.md). Entity times are
// ISO 8601 strings; time-series times (ts) are Unix milliseconds.

type Quality = 'good' | 'stale' | 'bad' | 'simulated'

type PointValue = number | boolean | string | null

export interface PointState {
  key: string
  value: PointValue
  unit?: string
  ts: number
  quality: Quality
}

export type Role = 'viewer' | 'operator' | 'maintenance' | 'admin'

export interface User {
  id: number
  username: string
  displayName: string
  email: string
  role: Role
  disabled: boolean
  mustChangePassword: boolean
  createdAt: string
  updatedAt: string
  lastLoginAt?: string
}

export interface Session {
  user: User
  csrfToken: string
  expiresAt: string
}

type AlarmState =
  | 'active_unacked'
  | 'active_acked'
  | 'cleared_unacked'
  | 'shelved'
  | 'closed'

type Severity = 'warning' | 'critical'

export interface Alarm {
  id?: number
  key: string
  ruleId: string
  name: string
  point: string
  severity: Severity
  state: AlarmState
  message: string
  value?: PointValue
  limit?: number
  raisedAt: string
  clearedAt?: string
  ackedAt?: string
  ackedBy?: string
  ackComment?: string
  shelvedUntil?: string
  shelvedBy?: string
  shelveReason?: string
}

type DeviceStatus = 'ok' | 'degraded' | 'down' | 'connecting' | 'disabled'

interface DeviceAction {
  name: string
  minRole: Role
  description: string
}

export interface DeviceHealth {
  id: string
  name: string
  driver: string
  category?: string
  location?: string
  actions?: DeviceAction[]
  status: DeviceStatus
  simulated: boolean
  lastPoll?: string
  lastSuccess?: string
  lastError?: string
  latencyMs: number
  consecutiveFailures: number
  points: number
  pollIntervalMs: number
}

export interface Limits {
  warning?: number
  critical?: number
}

export interface AlarmRule {
  id: string
  name: string
  point: string
  high?: Limits
  low?: Limits
  builtin: boolean
  unit?: string
}

export interface Zone {
  id: string
  name: string
  kind: string
  points: Record<string, PointState | undefined>
  keys: Record<string, string | undefined>
  extra: PointState[]
}

export interface EnvView {
  zones: Zone[]
  pue?: PointState
  limits: Record<string, AlarmRule[] | undefined>
}

interface HistoryPoint {
  ts: number
  avg: number
  min: number
  max: number
  n: number
}

export interface Series {
  key: string
  stepMs: number
  points: HistoryPoint[]
}

export interface PointMeta {
  key: string
  name?: string
  unit?: string
  kind: 'number' | 'bool' | 'string'
  writable?: boolean
}

export interface SiteInfo {
  site: { id: string; name: string; timezone: string }
  version: string
  modules: Record<string, boolean | undefined>
  simulated: boolean
  points: PointMeta[]
  alarmRules: AlarmRule[]
  // apps are the web applications the backend serves, such as
  // { app: 'dc-microgrid', path: '/dc-microgrid/' }.
  apps?: { app: string; path: string }[]
}

interface Info {
  name: string
  description: string
}

interface CommandCheck {
  allowed: boolean
  reason?: string
}

export interface SectorView {
  id: string
  name: string
  device: string
  state: number | null
  stateName: string
  stateDescription: string
  isError: boolean
  points: Record<string, PointState | undefined>
  keys: Record<string, string | undefined>
  commands: Record<string, CommandCheck | undefined>
}

export interface DCView {
  variant: 540 | 650
  bands: Record<string, Info | undefined>
  operatingStates: Record<string, Info | undefined>
  bus: {
    band: PointState | null
    operatingState: PointState | null
    points: Record<string, PointState | undefined>
    keys: Record<string, string | undefined>
  }
  sectors: SectorView[]
}

type CommandStatus =
  | 'rejected'
  | 'expired'
  | 'refused'
  | 'failed'
  | 'sent'
  | 'confirmed'
  | 'unconfirmed'

export interface CommandRecord {
  id: number
  time: string
  user: string
  action: string
  target: string
  status: CommandStatus
  message: string
}

export interface CommandRequest {
  action: string
  target: string
  channel?: number
  group?: number
  sector?: number
  point?: string
  value?: PointValue
  reason?: string
}

export interface ChannelInfo {
  id: string
  name: string
  type: 'log' | 'email' | 'sms' | 'webhook' | 'snmp_trap'
  dryRun: boolean
  recipients: string
  health: {
    lastSent?: string
    lastFailure?: string
    lastError?: string
    failing: boolean
    queued: number
  }
}

export interface Policy {
  id: string
  name?: string
  match?: { severities?: string[]; rules?: string[]; points?: string[] }
  delay?: string
  repeat?: string
  maxRepeats?: number
  notifyAck?: boolean
  escalation?: { after?: string; channels?: string[] }[]
}

interface PendingNotification {
  alarmKey: string
  policy: string
  level: number
  told: string[]
  nextAt?: string
  repeats: number
  held?: string
}

interface ScheduleStatus {
  id: string
  name: string
  effect: 'ignore' | 'silence'
  rules?: string[]
  points?: string[]
  active: boolean
  weekly?: { days?: string[]; from?: string; to?: string }[]
  dates?: { from?: string; to?: string }[]
}

export interface NotificationStatus {
  channels: ChannelInfo[]
  policies: Policy[] | null
  pending: PendingNotification[]
  schedules: ScheduleStatus[]
}

export interface NotificationRecord {
  id: number
  time: string
  alarmKey?: string
  event: string
  policy?: string
  level: number
  channel: string
  recipients?: string
  subject: string
  body: string
  status: 'sent' | 'failed' | 'dry_run'
  error?: string
  attempts: number
}

export interface TimerStatus {
  id: string
  name: string
  at?: string
  days?: string[]
  dates?: string[]
  role: string
  disabled: boolean
  command: string
  value?: PointValue
  next?: string
  last?: { at: string; status: string; message?: string }
}

export interface AuditHead {
  id: number
  hash: string
  keyed: boolean
}

export interface AuditVerification {
  ok: boolean
  checked: number
  legacy: number
  startAfter: number
  firstId?: number
  lastId?: number
  head?: string
  brokenAt?: number
  problem?: string
  keyed: boolean
  duration: string
}

export interface SystemStatus {
  version: string
  started: string
  clock: { known: boolean; synced: boolean; maxErrorNs: number }
  journal: { dropped: number; failed: number }
  audit: AuditHead
  snmpAgent?: {
    addrs: string[]
    engineId: string
    users: string[] | null
    v2c: boolean
  }
  snmpTraps?: { listen: string[]; received: number; rules: number }
  sntpServer?: {
    synced: boolean
    local: boolean
    stratum: number
    refId: string
    served: number
    refused: number
  }
  timeServers?: { server: string; ok: boolean; error?: string; at: string }[]
}

export interface JournalEvent {
  id: number
  time: string
  kind: string
  severity: 'info' | 'warning' | 'critical'
  source?: string
  actor?: string
  message: string
  hash?: string
}

// Energy accounting in 15-minute slots (GET /energy).
export type EnergyStep = '15m' | '1h' | '1d' | '1mo'

export interface EnergyMeter {
  id: string
  name: string
  group: string
  device?: string
  power?: string
  energy?: string
  returnEnergy?: string
  auto?: boolean
  active: boolean
}

export interface EnergyBucket {
  ts: number
  energy: number
  returnEnergy: number
  cost?: number
  priced?: number
  slots: number
  expected: number
  partial?: boolean
  recovered?: boolean
  live?: boolean
}

export interface EnergySeries {
  meter: EnergyMeter
  buckets: EnergyBucket[]
  energy: number
  returnEnergy: number
  cost?: number
}

export interface EnergyTotal {
  energy: number
  returnEnergy: number
  cost?: number
}

export interface EnergyResult {
  from: string
  to: string
  step: EnergyStep
  series: EnergySeries[]
  groups: Record<string, EnergyTotal | undefined>
  currency?: string
}

// Tariffs and the plans that run loads in their cheapest slots.
export interface Rate {
  start: string
  end: string
  value: number
}

export interface TariffStatus {
  kind: 'grid' | 'feedin'
  source: 'fixed' | 'periods' | 'evcc'
  device?: string
  now?: number
  period?: string
  rates: Rate[]
  updated?: string
  error?: string
}

export interface TariffsInfo {
  currency?: string
  tariffs: TariffStatus[]
}

export interface PlanStatus {
  id: string
  name: string
  tariff: 'grid' | 'feedin'
  prefer: 'cheapest' | 'dearest'
  duration: string
  by: string
  days: string[]
  window: string
  continuous?: boolean
  role: string
  disabled?: boolean
  start: string
  stop?: string
  target?: string
  windowStart?: string
  ranSeconds: number
  active: boolean
  plan: Rate[]
  preview?: boolean
  averagePrice?: number
  last?: { at: string; action: string; status: string; message?: string }
}

// Circuits: ratings that cap the charge points and loadpoints under them.
export interface CircuitLoad {
  device: string
  connector?: number
  loadpoint?: number
  maxCurrent: number
  limit: number
  sent?: number
  error?: string
}

export interface CircuitStatus {
  id: string
  name: string
  parent?: string
  ratedPower?: number
  ratedCurrent?: number
  maxPower?: number
  maxCurrent?: number
  metered: boolean
  loads: CircuitLoad[]
}

// Floor plans with live markers.
export interface FloorMarker {
  x: number
  y: number
  label?: string
  points: string[]
  device?: string
}

export interface FloorPlan {
  id: string
  name: string
  width: number
  height: number
  image: string
  markers: FloorMarker[]
}

// Site reports: on demand, scheduled and archived.
export interface ReportRun {
  period: string
  from: string
  to: string
  at: string
  file?: string
  bytes: number
  sent?: string[]
  error?: string
}

export interface ReportSchedule {
  id: string
  name: string
  period: 'day' | 'week' | 'month'
  at: string
  channels: string[]
  next: string
  last?: ReportRun
  lastPeriod?: string
}

export interface ReportFile {
  name: string
  bytes: number
  modified: string
}

export interface ReportsInfo {
  schedules: ReportSchedule[]
  archive: ReportFile[]
}
