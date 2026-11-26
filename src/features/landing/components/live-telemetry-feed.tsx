import { useEffect, useState, useRef } from 'react'

const SENSOR_NAMES = [
  'temp-rack-A1',
  'hum-zone-B2',
  'pwr-pdu-C3',
  'temp-inlet-D4',
  'pres-diff-E5',
  'temp-rack-F6',
  'hum-zone-G7',
  'leak-floor-H8',
  'temp-exhaust-I9',
  'smoke-ceil-J10',
]

const READINGS = [
  'Cold aisle inlet — rack row A',
  'Hot aisle exhaust — rack row B',
  'Differential pressure across containment',
  'PDU-3A branch circuit 12 load',
  'Under-floor plenum temperature',
  'CRAC unit return air temp',
  'Cabinet door contact — rack C7',
  'Humidity probe — zone 2 east wall',
  'Water leak detection — tile B4-B6',
  'Smoke detector — ceiling grid E',
  'UPS output voltage — bus A',
  'Generator transfer switch status',
  'Fire suppression pre-action valve',
  'Chilled water supply temperature',
]

const ZONES = ['zone-1', 'zone-2', 'zone-3', 'zone-4', 'mech-rm']
const STATUSES = [
  { label: 'nominal', color: '#4ade80' },
  { label: 'nominal', color: '#4ade80' },
  { label: 'nominal', color: '#4ade80' },
  { label: 'warning', color: '#facc15' },
  { label: 'logged', color: '#60a5fa' },
]

type SensorRow = {
  id: string
  name: string
  reading: string
  zone: string
  status: (typeof STATUSES)[number]
  value: string
  key: number
}

function randomRow(key: number): SensorRow {
  const sensorType =
    SENSOR_NAMES[Math.floor(Math.random() * SENSOR_NAMES.length)]
  let value = ''
  if (sensorType.startsWith('temp')) {
    value = `${(18 + Math.random() * 14).toFixed(1)}°C`
  } else if (sensorType.startsWith('hum')) {
    value = `${(35 + Math.random() * 30).toFixed(0)}% RH`
  } else if (sensorType.startsWith('pwr')) {
    value = `${(0.5 + Math.random() * 4.5).toFixed(2)} kW`
  } else if (sensorType.startsWith('pres')) {
    value = `${(0.01 + Math.random() * 0.08).toFixed(3)}" WC`
  } else {
    value = Math.random() > 0.5 ? 'CLOSED' : 'NORMAL'
  }

  return {
    id: Math.random().toString(36).slice(2, 8).toUpperCase(),
    name: sensorType,
    reading: READINGS[Math.floor(Math.random() * READINGS.length)],
    zone: ZONES[Math.floor(Math.random() * ZONES.length)],
    status: STATUSES[Math.floor(Math.random() * STATUSES.length)],
    value,
    key,
  }
}

// Animated value bar
function ValueBar({ value }: { value: string }) {
  const numMatch = value.match(/[\d.]+/)
  const num = numMatch ? parseFloat(numMatch[0]) : 50
  const pct = Math.min(95, Math.max(5, (num / 35) * 100))

  return (
    <div
      style={{
        width: '100%',
        height: 2,
        background: 'rgba(0,0,0,0.08)',
        borderRadius: 9,
      }}
      className='dark:bg-white/10'
    >
      <div
        style={{
          height: '100%',
          borderRadius: 9,
          width: `${pct}%`,
          background: 'rgba(0,0,0,0.35)',
          transition: 'width 0.5s linear',
        }}
        className='dark:!bg-white/35'
      />
    </div>
  )
}

const SEED_ROWS: SensorRow[] = [
  {
    id: 'A1B2C3',
    name: 'temp-rack-A1',
    reading: 'Cold aisle inlet — rack row A',
    zone: 'zone-1',
    status: STATUSES[0],
    value: '22.4°C',
    key: 0,
  },
  {
    id: 'D4E5F6',
    name: 'hum-zone-B2',
    reading: 'Humidity probe — zone 2 east wall',
    zone: 'zone-2',
    status: STATUSES[0],
    value: '48% RH',
    key: 1,
  },
  {
    id: 'G7H8I9',
    name: 'pwr-pdu-C3',
    reading: 'PDU-3A branch circuit 12 load',
    zone: 'zone-3',
    status: STATUSES[3],
    value: '3.21 kW',
    key: 2,
  },
  {
    id: 'J0K1L2',
    name: 'temp-inlet-D4',
    reading: 'Under-floor plenum temperature',
    zone: 'zone-1',
    status: STATUSES[0],
    value: '19.8°C',
    key: 3,
  },
  {
    id: 'M3N4O5',
    name: 'pres-diff-E5',
    reading: 'Differential pressure across containment',
    zone: 'zone-2',
    status: STATUSES[0],
    value: '0.045" WC',
    key: 4,
  },
  {
    id: 'P6Q7R8',
    name: 'temp-exhaust-I9',
    reading: 'Hot aisle exhaust — rack row B',
    zone: 'zone-4',
    status: STATUSES[4],
    value: '29.1°C',
    key: 5,
  },
]

export function LiveTelemetryFeed() {
  const [rows, setRows] = useState<SensorRow[]>(SEED_ROWS)
  const keyRef = useRef(100)

  useEffect(() => {
    setRows(Array.from({ length: 6 }, (_, i) => randomRow(i)))

    const t = setInterval(() => {
      keyRef.current++
      setRows((prev) => [...prev.slice(1), randomRow(keyRef.current)])
    }, 2800)
    return () => clearInterval(t)
  }, [])

  return (
    <div className='overflow-hidden rounded-2xl border border-border/30 bg-card/70'>
      {/* Table header */}
      <div
        style={{
          display: 'grid',
          gridTemplateColumns: '90px 1fr 80px 70px',
          padding: '8px 16px',
          borderBottom: '1px solid',
        }}
        className='border-border/30 bg-foreground/[0.03]'
      >
        {['SENSOR', 'READING', 'ZONE', 'STATUS'].map((h) => (
          <span
            key={h}
            className='font-mono text-[8px] tracking-[0.16em] text-foreground/30'
          >
            {h}
          </span>
        ))}
      </div>

      {/* Rows */}
      <div style={{ overflow: 'hidden' }}>
        {rows.map((row, i) => (
          <div
            key={row.key}
            style={{
              display: 'grid',
              gridTemplateColumns: '90px 1fr 80px 70px',
              padding: '10px 16px',
              gap: 8,
              alignItems: 'center',
              animation:
                i === rows.length - 1
                  ? 'rowSlideIn 0.4s cubic-bezier(0.16,1,0.3,1) both'
                  : 'none',
            }}
            className='border-b border-border/20'
          >
            {/* Sensor */}
            <div>
              <div className='mb-[1px] font-mono text-[9px] text-foreground/65'>
                {row.name}
              </div>
              <div className='font-mono text-[7.5px] text-foreground/25'>
                #{row.id}
              </div>
            </div>

            {/* Reading + value */}
            <div style={{ minWidth: 0 }}>
              <div className='mb-[5px] overflow-hidden text-ellipsis whitespace-nowrap text-[9px] leading-tight text-foreground/50'>
                {row.reading}
              </div>
              <ValueBar value={row.value} />
            </div>

            {/* Zone */}
            <div className='font-mono text-[8px] text-foreground/30'>
              {row.zone}
            </div>

            {/* Status */}
            <div className='flex items-center gap-[5px]'>
              <span
                style={{
                  width: 5,
                  height: 5,
                  borderRadius: '50%',
                  background: row.status.color,
                  boxShadow:
                    row.status.label === 'nominal'
                      ? `0 0 6px ${row.status.color}`
                      : 'none',
                  animation:
                    row.status.label === 'nominal'
                      ? 'statusPulse 2s ease-in-out infinite'
                      : 'none',
                  flexShrink: 0,
                }}
              />
              <span className='font-mono text-[8px] text-foreground/35'>
                {row.status.label}
              </span>
            </div>
          </div>
        ))}
      </div>
    </div>
  )
}

export function LiveSensorCounter() {
  const [count, setCount] = useState(14247)
  const [mounted, setMounted] = useState(false)

  useEffect(() => {
    setMounted(true)
    const t = setInterval(() => {
      setCount((v) => v + Math.floor(Math.random() * 3 - 1))
    }, 1200)
    return () => clearInterval(t)
  }, [])

  return (
    <span
      className='font-mono font-light text-foreground/85'
      style={{
        fontSize: 'clamp(3rem, 6vw, 5rem)',
        lineHeight: 1,
        letterSpacing: '-0.02em',
        transition: 'color 0.3s ease',
      }}
    >
      {mounted ? count.toLocaleString('en-US') : '14,247'}
    </span>
  )
}
