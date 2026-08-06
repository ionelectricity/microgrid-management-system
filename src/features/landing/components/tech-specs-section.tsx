import { useState, useEffect } from 'react'

const STEPS = [
  {
    num: '01',
    title: 'Sensor Registration',
    desc: 'Modbus/BACnet auto-discovery',
    file: 'config/sensors.yaml',
    lang: 'yaml',
    code: [
      { type: 'comment', text: '# Sensor array configuration' },
      { type: 'plain', text: 'sensors:' },
      { type: 'prop', key: '  protocol', val: 'modbus_tcp' },
      { type: 'prop', key: '  address', val: '192.168.10.0/24' },
      { type: 'prop', key: '  poll_interval', val: '1s' },
      { type: 'gap' },
      { type: 'plain', text: '  registers:' },
      { type: 'prop', key: '    - name', val: 'inlet_temp' },
      { type: 'prop', key: '      address', val: '40001' },
      { type: 'prop', key: '      type', val: 'float32' },
      { type: 'prop', key: '      unit', val: '°C' },
    ],
  },
  {
    num: '02',
    title: 'Threshold Rules',
    desc: 'Configurable boundaries',
    file: 'config/thresholds.yaml',
    lang: 'yaml',
    code: [
      { type: 'comment', text: '# Threshold envelope configuration' },
      { type: 'plain', text: 'thresholds:' },
      { type: 'plain', text: '  temperature:' },
      { type: 'prop', key: '    warning_high', val: '27.0°C' },
      { type: 'prop', key: '    critical_high', val: '32.0°C' },
      { type: 'prop', key: '    warning_low', val: '15.0°C' },
      { type: 'gap' },
      { type: 'plain', text: '  humidity:' },
      { type: 'prop', key: '    warning_high', val: '60% RH' },
      { type: 'prop', key: '    warning_low', val: '20% RH' },
      { type: 'prop', key: '    dew_point_max', val: '15.0°C' },
    ],
  },
  {
    num: '03',
    title: 'Alert Escalation',
    desc: 'Multi-tier notification chains',
    file: 'config/alerts.yaml',
    lang: 'yaml',
    code: [
      { type: 'comment', text: '# Escalation policy' },
      { type: 'plain', text: 'escalation:' },
      { type: 'plain', text: '  - level: 1' },
      { type: 'prop', key: '    delay', val: '0s' },
      { type: 'prop', key: '    notify', val: 'ops-team@smtp' },
      { type: 'gap' },
      { type: 'plain', text: '  - level: 2' },
      { type: 'prop', key: '    delay', val: '5m' },
      { type: 'prop', key: '    notify', val: 'facility-mgr@sms' },
      { type: 'gap' },
      { type: 'plain', text: '  - level: 3' },
      { type: 'prop', key: '    delay', val: '15m' },
      { type: 'prop', key: '    notify', val: 'on-call@voice' },
    ],
  },
  {
    num: '04',
    title: 'Commission',
    desc: 'Validation and go-live',
    file: 'terminal',
    lang: 'bash',
    code: [
      { type: 'comment', text: '# Commission the monitoring appliance' },
      { type: 'command', text: 'dc-ems validate --config /etc/dc-ems/' },
      { type: 'gap' },
      { type: 'output', text: '  Discovering sensors...' },
      { type: 'output', text: '  Found 48 Modbus registers' },
      { type: 'output', text: '  Found 12 BACnet objects' },
      { type: 'output', text: '  Validating thresholds...' },
      { type: 'gap' },
      { type: 'success', text: '✓ All sensors responding' },
      { type: 'success', text: '✓ Thresholds within configured envelope' },
      { type: 'output', text: '  System commissioned. Monitoring active.' },
    ],
  },
]

type CodeLineType = {
  type: string
  text?: string
  key?: string
  val?: string
}

function CodeLine({ line }: { line: CodeLineType }) {
  if (line.type === 'gap') return <div className='h-3' />
  if (line.type === 'comment')
    return <div className='text-foreground/30'>{line.text}</div>
  if (line.type === 'output')
    return <div className='text-foreground/40'>{line.text}</div>
  if (line.type === 'success')
    return <div className='text-emerald-600 dark:text-emerald-400'>{line.text}</div>
  if (line.type === 'command')
    return (
      <div>
        <span className='text-emerald-600 dark:text-emerald-400'>$ </span>
        <span className='text-foreground/80'>{line.text}</span>
      </div>
    )
  if (line.type === 'plain')
    return <div className='text-foreground/80'>{line.text}</div>
  if (line.type === 'prop')
    return (
      <div>
        <span className='text-blue-600 dark:text-blue-400'>{line.key}</span>
        <span className='text-foreground/80'>: </span>
        <span className='text-emerald-700 dark:text-emerald-400'>{line.val}</span>
      </div>
    )
  return null
}

export function TechSpecsSection() {
  const [active, setActive] = useState(0)
  const [visible, setVisible] = useState(true)

  function selectStep(i: number) {
    if (i === active) return
    setVisible(false)
    setTimeout(() => {
      setActive(i)
      setVisible(true)
    }, 180)
  }

  // Auto-advance every 3.5s
  useEffect(() => {
    const t = setInterval(() => {
      setVisible(false)
      setTimeout(() => {
        setActive((prev) => (prev + 1) % STEPS.length)
        setVisible(true)
      }, 180)
    }, 3500)
    return () => clearInterval(t)
  }, [])

  const step = STEPS[active]

  return (
    <section
      id='specs'
      className='py-32 px-6 md:px-12 lg:px-20 border-t border-border/30'
    >
      <div className='max-w-6xl mx-auto'>
        <div className='mb-16'>
          <div className='mt-4 inline-flex items-center gap-2 px-3 py-1.5 rounded-full bg-foreground/[0.05] border border-border/30 text-[10px] tracking-widest text-foreground/40 uppercase'>
            Technical Configuration
          </div>
          <h2 className='mt-5 text-4xl md:text-5xl font-light tracking-tight leading-[1.05]'>
            Declarative configuration.
            <br />
            Deterministic behaviour.
          </h2>
        </div>

        <div className='grid grid-cols-1 lg:grid-cols-3 gap-3 items-stretch'>
          {/* Left — 4 clickable step cards */}
          <div className='flex flex-col gap-3'>
            {STEPS.map((s, i) => (
              <button
                key={s.num}
                onClick={() => selectStep(i)}
                className='flex-1 text-left rounded-2xl border transition-all duration-200 p-6 group'
                style={{
                  background:
                    active === i
                      ? 'hsl(var(--foreground) / 0.04)'
                      : 'hsl(var(--card) / 0.7)',
                  borderColor:
                    active === i
                      ? 'hsl(var(--foreground) / 0.12)'
                      : 'hsl(var(--border) / 0.3)',
                  boxShadow:
                    active === i
                      ? '0 1px 3px rgba(0,0,0,0.06)'
                      : '0 1px 2px rgba(0,0,0,0.03)',
                }}
              >
                <div className='flex gap-4 items-start'>
                  <div
                    className='flex items-center justify-center w-8 h-8 rounded-lg text-xs font-light shrink-0 transition-colors duration-200'
                    style={{
                      background:
                        active === i
                          ? 'hsl(var(--foreground) / 0.08)'
                          : 'hsl(var(--foreground) / 0.04)',
                      color:
                        active === i
                          ? 'hsl(var(--foreground) / 0.7)'
                          : 'hsl(var(--foreground) / 0.35)',
                    }}
                  >
                    {s.num}
                  </div>
                  <div className='min-w-0'>
                    <p
                      className='text-sm font-light transition-colors duration-200'
                      style={{
                        color:
                          active === i
                            ? 'hsl(var(--foreground) / 0.8)'
                            : 'hsl(var(--foreground) / 0.5)',
                      }}
                    >
                      {s.title}
                    </p>
                    <p className='text-xs mt-0.5 text-foreground/[0.28]'>
                      {s.desc}
                    </p>
                  </div>
                </div>
              </button>
            ))}
          </div>

          {/* Right — code panel */}
          <div
            className='lg:col-span-2 rounded-2xl border border-border/30 p-8 flex flex-col'
            style={{
              background: 'hsl(var(--card) / 0.7)',
              boxShadow: '0 1px 3px rgba(0,0,0,0.04)',
              minHeight: '360px',
            }}
          >
            {/* Header */}
            <div className='flex items-center justify-between mb-5 shrink-0'>
              <div
                className='text-[10px] tracking-widest uppercase text-foreground/30'
                style={{
                  opacity: visible ? 1 : 0,
                  filter: visible ? 'blur(0px)' : 'blur(4px)',
                  transition:
                    'opacity 200ms ease, filter 200ms ease',
                }}
              >
                {step.file}
              </div>
              <div className='flex gap-1.5'>
                {[0, 1, 2].map((d) => (
                  <div
                    key={d}
                    className='w-2 h-2 rounded-full transition-all duration-300'
                    style={{
                      background:
                        d === active % 3
                          ? 'hsl(var(--foreground) / 0.25)'
                          : 'hsl(var(--foreground) / 0.08)',
                    }}
                  />
                ))}
              </div>
            </div>

            {/* Code block */}
            <div
              className='flex-1 rounded-xl p-6 overflow-hidden border border-border/30'
              style={{
                background: 'hsl(var(--foreground) / 0.03)',
              }}
            >
              <div
                className='font-mono text-[12px] leading-6'
                style={{
                  opacity: visible ? 1 : 0,
                  filter: visible ? 'blur(0px)' : 'blur(6px)',
                  transform: visible
                    ? 'translateY(0)'
                    : 'translateY(6px)',
                  transition:
                    'opacity 220ms cubic-bezier(0.16,1,0.3,1), filter 220ms cubic-bezier(0.16,1,0.3,1), transform 220ms cubic-bezier(0.16,1,0.3,1)',
                }}
              >
                {step.code.map((line, i) => (
                  <CodeLine key={i} line={line} />
                ))}
              </div>
            </div>
          </div>
        </div>
      </div>
    </section>
  )
}
