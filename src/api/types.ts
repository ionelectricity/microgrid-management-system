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

export interface DeviceHealth {
  id: string
  name: string
  driver: string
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
