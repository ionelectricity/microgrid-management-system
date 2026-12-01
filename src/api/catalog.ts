import type { DeviceHealth, PointMeta } from './types'

// The dashboard sorts points by the naming conventions of the backend
// (backend/docs/register-maps.md): quantities such as ups.battery.charge,
// battery.soc, pv.power, chN.power, zoneN.leak or io.di1. A point that
// follows them shows up in the right tab with no extra configuration.

const securityWords = [
  'door',
  'leak',
  'smoke',
  'fire',
  'motion',
  'tamper',
  'intrusion',
  'flood',
]

function quantity(key: string) {
  return key.slice(key.indexOf('/') + 1)
}

function device(key: string) {
  return key.slice(0, key.indexOf('/'))
}

export type SecurityKind = 'door' | 'leak' | 'smoke' | 'fire' | 'other'

export interface SecurityPoint {
  meta: PointMeta
  kind: SecurityKind
}

// securityPoints are the boolean contacts of doors, leaks, smoke and the
// like, wherever they come from.
export function securityPoints(points: PointMeta[]): SecurityPoint[] {
  const out: SecurityPoint[] = []
  for (const m of points) {
    if (m.kind !== 'bool' || m.writable) continue
    const q = quantity(m.key).toLowerCase()
    // Device fault flags (an inverter's "DC leakage current fault") and
    // UPS or EMS states are not security contacts.
    if (/^(ups|ems|fault|bms|clock|comm)\./.test(q)) continue
    const name = (m.name ?? '').toLowerCase()
    const word = securityWords.find(
      (w) =>
        q.split(/[._]/).includes(w) ||
        q.endsWith(w) ||
        new RegExp(`\\b${w}\\b`).test(name)
    )
    if (!word) continue
    const kind: SecurityKind =
      word === 'door' || word === 'leak' || word === 'smoke' || word === 'fire'
        ? word
        : word === 'flood'
          ? 'leak'
          : 'other'
    out.push({ meta: m, kind })
  }
  return out
}

interface IOPoints {
  inputs: PointMeta[]
  outputs: PointMeta[]
}

// ioPoints are the dry contacts: io.* points, inputs read-only, outputs
// writable.
export function ioPoints(points: PointMeta[]): IOPoints {
  const io = points.filter(
    (m) =>
      m.kind === 'bool' &&
      /^(io\.|di\d|do\d|input|output)/.test(quantity(m.key))
  )
  return {
    inputs: io.filter((m) => !m.writable),
    outputs: io.filter((m) => m.writable),
  }
}

// upsDevices are the devices with UPS points, by device id.
export function upsDevices(points: PointMeta[]): string[] {
  const ids = new Set<string>()
  for (const m of points) {
    if (quantity(m.key).startsWith('ups.')) ids.add(device(m.key))
  }
  return [...ids]
}

interface EnergyDevice {
  id: string
  keys: Record<string, string | undefined>
  loadpoints: number[]
}

const energyQuantities = [
  'pv.power',
  'battery.soc',
  'battery.power',
  'grid.power',
  'home.power',
  'ac.power',
  'bms.soc',
]

// energyDevices are the devices with the conventional energy quantities:
// inverters (Deye, SunSpec), evcc, meters. The DC bus device is shown by
// the DC panel instead.
export function energyDevices(
  points: PointMeta[],
  dcDevice?: string
): EnergyDevice[] {
  const by = new Map<string, EnergyDevice>()
  for (const m of points) {
    const d = device(m.key)
    if (d === dcDevice || d === 'dc' || d === 'env' || d === 'site') continue
    const q = quantity(m.key)
    const lp = /^lp(\d+)\.charge_power$/.exec(q)
    if (!energyQuantities.includes(q) && !lp) continue
    const e = by.get(d) ?? { id: d, keys: {}, loadpoints: [] }
    if (lp) e.loadpoints.push(Number(lp[1]))
    else e.keys[q] = m.key
    by.set(d, e)
  }
  return [...by.values()]
}

// relayDevices are the iON Smart Relays: four switched and metered
// channels each.
export function relayDevices(devices: DeviceHealth[]): DeviceHealth[] {
  return devices.filter((d) => d.driver === 'ionlan' || d.category === 'relay')
}

// actionFor returns the command that switches a writable boolean point on
// its device: the device's own output command, or the generic point write.
export function actionFor(dev: DeviceHealth | undefined): string | undefined {
  const names = (dev?.actions ?? []).map((a) => a.name)
  if (names.includes('io.set')) return 'io.set'
  if (names.includes('point.write')) return 'point.write'
  return undefined
}

export function deviceOf(key: string) {
  return device(key)
}
