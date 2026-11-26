import React, { useRef, useEffect, useState, useCallback } from 'react'
import { DashboardTransition } from './components/dashboard-transition'
import { IntroAnimation, HERO_REVEAL_MS } from './components/intro-animation'
import { LandingNav } from './components/landing-nav'
import {
  LiveTelemetryFeed,
  LiveSensorCounter,
} from './components/live-telemetry-feed'
import { PixelIcon } from './components/pixel-icon'
import { RevealText } from './components/reveal-text'
import { StackingCards } from './components/stacking-cards'
import { TechSpecsSection } from './components/tech-specs-section'

// ─── Intersection Observer hook ──────────────────────────────────────────────
function useInView(threshold = 0.15) {
  const ref = useRef<HTMLDivElement>(null)
  const [inView, setInView] = useState(false)
  useEffect(() => {
    const el = ref.current
    if (!el) return
    const obs = new IntersectionObserver(
      ([e]) => {
        if (e.isIntersecting) setInView(true)
      },
      { threshold }
    )
    obs.observe(el)
    return () => obs.disconnect()
  }, [threshold])
  return { ref, inView }
}

// ─── Bento card ──────────────────────────────────────────────────────────────
function BentoCard({
  children,
  className = '',
  delay = 0,
}: {
  children: React.ReactNode
  className?: string
  delay?: number
}) {
  const { ref, inView } = useInView(0.1)
  return (
    <div
      ref={ref}
      className={`group relative overflow-hidden rounded-2xl border border-border/30 bg-card transition-all duration-700 hover:border-border/60 hover:bg-card/90 ${className}`}
      style={{
        opacity: inView ? 1 : 0,
        transform: inView ? 'translateY(0)' : 'translateY(28px)',
        transition: `opacity 0.7s ease ${delay}ms, transform 0.7s ease ${delay}ms, border-color 0.3s ease, background-color 0.3s ease`,
      }}
    >
      {/* Hover glow spot */}
      <div
        className='pointer-events-none absolute inset-0 opacity-0 transition-opacity duration-500 group-hover:opacity-100'
        style={{
          background:
            'radial-gradient(400px circle at var(--mouse-x, 50%) var(--mouse-y, 50%), hsl(var(--foreground) / 0.03), transparent 60%)',
        }}
      />
      {children}
    </div>
  )
}

// ─── Pill tag ─────────────────────────────────────────────────────────────────
function Tag({ children }: { children: React.ReactNode }) {
  return (
    <span className='inline-flex items-center gap-1.5 rounded-full bg-foreground/[0.04] px-3 py-1 font-sans text-[11px] tracking-widest text-foreground/40'>
      {children}
    </span>
  )
}

// ─── Main page ────────────────────────────────────────────────────────────────
export default function LandingPage() {
  const [heroReady, setHeroReady] = useState(false)
  const [videoReady, setVideoReady] = useState(false)
  const handleIntroDone = useCallback(() => {
    setHeroReady(true)
  }, [])

  useEffect(() => {
    const t = setTimeout(() => setVideoReady(true), HERO_REVEAL_MS)
    return () => clearTimeout(t)
  }, [])

  const handleMouse = (e: React.MouseEvent<HTMLDivElement>) => {
    const el = e.currentTarget
    const rect = el.getBoundingClientRect()
    el.style.setProperty('--mouse-x', `${e.clientX - rect.left}px`)
    el.style.setProperty('--mouse-y', `${e.clientY - rect.top}px`)
  }

  return (
    <div className='landing-light min-h-screen bg-background font-ibm-plex text-foreground antialiased'>
      {/* ── INTRO ANIMATION ───────────────────────────────────────────────── */}
      <IntroAnimation onDone={handleIntroDone} />

      {/* ── STICKY NAV ────────────────────────────────────────────────────── */}
      <LandingNav />

      {/* ── HERO ──────────────────────────────────────────────────────────── */}
      <section className='relative h-screen overflow-hidden'>
        {/* Video background */}
        <video
          autoPlay
          loop
          muted
          playsInline
          className='absolute inset-0 z-0 h-full w-full object-cover'
          src='https://hebbkx1anhila5yf.public.blob.vercel-storage.com/agentic-hero-9yW3wnTNMfn2U6lsVhTTZSJFEvAoSj.mp4'
          style={{
            transform: videoReady ? 'scale(1.05)' : 'scale(0.85)',
            transition: 'transform 2s cubic-bezier(0.16, 1, 0.3, 1)',
          }}
        />

        {/* Progressive blur + gradient from bottom */}
        <div
          className='pointer-events-none absolute inset-x-0 bottom-0 z-10'
          style={{
            height: '65%',
            background:
              'linear-gradient(to top, hsl(var(--background)) 0%, hsl(var(--background)) 18%, hsl(var(--background) / 0.85) 35%, hsl(var(--background) / 0.5) 55%, hsl(var(--background) / 0.15) 75%, transparent 100%)',
          }}
        />
        <div
          className='pointer-events-none absolute inset-x-0 bottom-0 z-10'
          style={{
            height: '20%',
            backdropFilter: 'blur(12px)',
            WebkitBackdropFilter: 'blur(12px)',
            maskImage: 'linear-gradient(to top, black 0%, transparent 100%)',
            WebkitMaskImage:
              'linear-gradient(to top, black 0%, transparent 100%)',
          }}
        />
        <div
          className='pointer-events-none absolute inset-x-0 bottom-0 z-10'
          style={{
            height: '38%',
            backdropFilter: 'blur(6px)',
            WebkitBackdropFilter: 'blur(6px)',
            maskImage: 'linear-gradient(to top, black 0%, transparent 100%)',
            WebkitMaskImage:
              'linear-gradient(to top, black 0%, transparent 100%)',
          }}
        />
        <div
          className='pointer-events-none absolute inset-x-0 bottom-0 z-10'
          style={{
            height: '55%',
            backdropFilter: 'blur(2px)',
            WebkitBackdropFilter: 'blur(2px)',
            maskImage: 'linear-gradient(to top, black 0%, transparent 100%)',
            WebkitMaskImage:
              'linear-gradient(to top, black 0%, transparent 100%)',
          }}
        />

        <div className='h-20' />

        {/* Title + metrics */}
        <div className='absolute inset-x-0 bottom-0 z-30 flex max-w-3xl flex-col px-6 pb-12 md:px-12'>
          <h1
            className='mb-10 text-6xl font-light leading-[1.0] tracking-tight sm:text-7xl md:text-8xl'
            style={{
              fontFamily: '"IBM Plex Sans", sans-serif',
              opacity: heroReady ? 1 : 0,
              filter: heroReady ? 'blur(0px)' : 'blur(24px)',
              transform: heroReady ? 'translateY(0px)' : 'translateY(32px)',
              transition:
                'opacity 1s cubic-bezier(0.16,1,0.3,1) 0ms, filter 1s cubic-bezier(0.16,1,0.3,1) 0ms, transform 1s cubic-bezier(0.16,1,0.3,1) 0ms',
            }}
          >
            Environmental
            <br />
            monitoring for
            <br />
            data centers.
          </h1>

          <div className='flex gap-8 sm:gap-12'>
            {[
              { value: '14,000+', label: 'Sensors' },
              { value: '99.97%', label: 'Uptime' },
              { value: 'Air-gapped', label: 'Operation' },
            ].map((stat, i) => (
              <div
                key={i}
                style={{
                  opacity: heroReady ? 1 : 0,
                  filter: heroReady ? 'blur(0px)' : 'blur(16px)',
                  transform: heroReady ? 'translateY(0px)' : 'translateY(20px)',
                  transition: `opacity 0.8s cubic-bezier(0.16,1,0.3,1) ${120 + i * 80}ms, filter 0.8s cubic-bezier(0.16,1,0.3,1) ${120 + i * 80}ms, transform 0.8s cubic-bezier(0.16,1,0.3,1) ${120 + i * 80}ms`,
                }}
              >
                <div
                  className='text-3xl font-light tracking-tight sm:text-4xl'
                  style={{
                    fontFamily: '"IBM Plex Sans", sans-serif',
                  }}
                >
                  {stat.value}
                </div>
                <div
                  className='mt-1 text-xs uppercase tracking-widest text-foreground/40'
                  style={{
                    fontFamily: '"IBM Plex Sans", sans-serif',
                  }}
                >
                  {stat.label}
                </div>
              </div>
            ))}
          </div>
        </div>
      </section>

      {/* ── PLATFORM OVERVIEW (bento) ──────────────────────────────────────── */}
      <section id='sensors' className='px-6 py-32 md:px-12 lg:px-20'>
        <div className='mx-auto max-w-6xl'>
          <div className='mb-16'>
            <PixelIcon type='sensors' size={40} />
            <div className='mt-4'>
              <Tag>SENSOR PLATFORM</Tag>
            </div>
            <RevealText className='mt-5 text-4xl font-light leading-[1.05] tracking-tight md:text-5xl lg:text-6xl'>
              {'Rack-level visibility\nacross every zone.'}
            </RevealText>
          </div>

          <div
            className='grid-rows-auto grid grid-cols-12 gap-3'
            onMouseMove={handleMouse}
          >
            {/* Big top card */}
            <BentoCard
              className='relative col-span-12 flex min-h-[200px] flex-col justify-between overflow-hidden p-8'
              delay={0}
            >
              <div className='relative z-10'>
                <div className='mb-6 flex h-10 w-10 items-center justify-center rounded-xl border border-border/40 bg-card/60'>
                  <svg
                    width='18'
                    height='18'
                    viewBox='0 0 24 24'
                    fill='none'
                    stroke='currentColor'
                    strokeWidth='1.5'
                  >
                    <circle cx='12' cy='12' r='3' />
                    <path d='M12 2v3M12 19v3M2 12h3M19 12h3' />
                    <path d='m4.93 4.93 2.12 2.12M16.95 16.95l2.12 2.12M4.93 19.07l2.12-2.12M16.95 7.05l2.12-2.12' />
                  </svg>
                </div>
                <h3 className='mb-3 text-xl font-light'>
                  Sensor Array Management
                </h3>
                <p className='max-w-sm text-sm leading-relaxed text-foreground/45'>
                  Centralised registration of temperature, humidity,
                  differential pressure, and power sensors across all rack
                  positions. Modbus TCP/RTU and BACnet auto-discovery with
                  configurable polling intervals.
                </p>
              </div>
            </BentoCard>

            {/* Bottom row */}
            <BentoCard
              className='col-span-12 min-h-[200px] p-8 md:col-span-4'
              delay={120}
            >
              <div className='mb-5 flex h-10 w-10 items-center justify-center rounded-xl border border-border/40'>
                <svg
                  width='18'
                  height='18'
                  viewBox='0 0 24 24'
                  fill='none'
                  stroke='currentColor'
                  strokeWidth='1.5'
                >
                  <polyline points='22 12 18 12 15 21 9 3 6 12 2 12' />
                </svg>
              </div>
              <h3 className='mb-2 text-lg font-light'>Threshold Auditing</h3>
              <p className='text-sm leading-relaxed text-foreground/45'>
                Configurable threshold enforcement with full audit trail. Every
                breach logged with timestamp, duration, and zone context.
              </p>
            </BentoCard>

            <BentoCard
              className='col-span-12 min-h-[200px] p-8 md:col-span-4'
              delay={160}
            >
              <div className='mb-5 flex h-10 w-10 items-center justify-center rounded-xl border border-border/40'>
                <svg
                  width='18'
                  height='18'
                  viewBox='0 0 24 24'
                  fill='none'
                  stroke='currentColor'
                  strokeWidth='1.5'
                >
                  <rect x='3' y='3' width='18' height='18' rx='2' />
                  <path d='M8 10h8M8 14h5' />
                </svg>
              </div>
              <h3 className='mb-2 text-lg font-light'>Alert Escalation</h3>
              <p className='text-sm leading-relaxed text-foreground/45'>
                Multi-tier notification chains — SMTP, SMS, voice. Configurable
                delay-per-level with acknowledgement tracking and automatic
                de-escalation.
              </p>
            </BentoCard>

            <BentoCard
              className='col-span-12 min-h-[200px] p-8 md:col-span-4'
              delay={200}
            >
              <div className='mb-5 flex h-10 w-10 items-center justify-center rounded-xl border border-border/40'>
                <svg
                  width='18'
                  height='18'
                  viewBox='0 0 24 24'
                  fill='none'
                  stroke='currentColor'
                  strokeWidth='1.5'
                >
                  <path d='M12 22s8-4 8-10V5l-8-3-8 3v7c0 6 8 10 8 10z' />
                </svg>
              </div>
              <h3 className='mb-2 text-lg font-light'>
                Redundant Sensor Arrays
              </h3>
              <p className='text-sm leading-relaxed text-foreground/45'>
                Dual-path sensor redundancy with automatic failover. Sensor
                drift detection and calibration scheduling per NIST traceability
                requirements.
              </p>
            </BentoCard>
          </div>
        </div>
      </section>

      {/* ── SUBSYSTEMS (stacking cards) ────────────────────────────────────── */}
      <section className='border-t border-border/30 px-6 py-32 md:px-12 lg:px-20'>
        <div className='mx-auto max-w-6xl'>
          <div className='mb-16 flex flex-col gap-8 md:flex-row md:items-end md:justify-between'>
            <div>
              <PixelIcon type='telemetry' size={40} />
              <div className='mt-4'>
                <Tag>SUBSYSTEMS</Tag>
              </div>
              <RevealText className='mt-5 text-4xl font-light leading-[1.05] tracking-tight md:text-5xl'>
                {'Four monitoring domains.\nOne consolidated view.'}
              </RevealText>
            </div>
            <p className='max-w-xs text-sm leading-relaxed text-foreground/45'>
              Each subsystem operates independently with its own sensor bus and
              threshold envelope. Data converges at the appliance for
              cross-domain correlation.
            </p>
          </div>

          <StackingCards />
        </div>
      </section>

      {/* ── DEPLOYMENT STEPS ──────────────────────────────────────────────── */}
      <section
        id='deployment'
        className='overflow-hidden border-t border-border/30 px-6 py-32 md:px-12 lg:px-20'
      >
        <div className='mx-auto max-w-6xl'>
          <div className='mb-16'>
            <PixelIcon type='deployment' size={40} />
            <div className='mt-4'>
              <Tag>DEPLOYMENT</Tag>
            </div>
            <RevealText className='mt-5 text-4xl font-light leading-[1.05] tracking-tight md:text-5xl'>
              {'From rack survey to\nfull commissioning.'}
            </RevealText>
          </div>

          <div
            className='grid grid-cols-1 gap-3 md:grid-cols-4'
            onMouseMove={handleMouse}
          >
            {[
              {
                n: '01',
                title: 'Survey',
                desc: 'Rack inventory and sensor placement mapping. Cable path planning for each monitoring zone.',
                delay: 0,
                img: 'https://hebbkx1anhila5yf.public.blob.vercel-storage.com/define-5aafAmGBrxZpOqJ3XLHY3n3qzC2I5K.png',
              },
              {
                n: '02',
                title: 'Configure',
                desc: 'Protocol assignments, threshold envelopes, and escalation chains. Declarative YAML configuration.',
                delay: 80,
                img: 'https://hebbkx1anhila5yf.public.blob.vercel-storage.com/compose-5RT5VR4f1Y3GoFmovqTKLTG4UXp3g2.png',
              },
              {
                n: '03',
                title: 'Commission',
                desc: 'Automated sensor validation, bus integrity checks, and threshold compliance verification.',
                delay: 140,
                img: 'https://hebbkx1anhila5yf.public.blob.vercel-storage.com/test-zm8guZwxJHtwWsJ7XO4B0CF7GzlNK8.png',
              },
              {
                n: '04',
                title: 'Monitor',
                desc: 'Continuous environmental telemetry with historical trending and predictive threshold analysis.',
                delay: 200,
                img: 'https://hebbkx1anhila5yf.public.blob.vercel-storage.com/deploy-an8fgHSLzniojkcmRyGGIFQUJF9T5J.png',
              },
            ].map((step) => (
              <BentoCard
                key={step.n}
                className='relative flex min-h-[320px] flex-col overflow-hidden'
                delay={step.delay}
              >
                <div className='pointer-events-none absolute inset-x-0 top-0 h-56'>
                  <img
                    src={step.img}
                    alt={step.title}
                    className='h-full w-full object-cover object-top'
                    style={{
                      maskImage:
                        'linear-gradient(to bottom, black 0%, black 30%, transparent 80%)',
                      WebkitMaskImage:
                        'linear-gradient(to bottom, black 0%, black 30%, transparent 80%)',
                    }}
                  />
                </div>
                <div className='relative z-10 p-7'>
                  <span className='block font-pixel text-[11px] tracking-widest text-foreground/20'>
                    {step.n}
                  </span>
                </div>
                <div className='relative z-10 mt-auto px-7 pb-7 pt-16'>
                  <h3 className='mb-3 text-2xl font-light'>{step.title}</h3>
                  <p className='text-sm leading-relaxed text-foreground/45'>
                    {step.desc}
                  </p>
                </div>
              </BentoCard>
            ))}
          </div>
        </div>
      </section>

      {/* ── PROTOCOL INTEGRATIONS ──────────────────────────────────────────── */}
      <section
        id='protocols'
        className='border-t border-border/30 px-6 py-32 md:px-12 lg:px-20'
      >
        <div className='mx-auto max-w-6xl'>
          <div className='mb-16 flex flex-col gap-8 md:flex-row md:items-end md:justify-between'>
            <div>
              <PixelIcon type='protocols' size={40} />
              <div className='mt-4'>
                <Tag>PROTOCOLS</Tag>
              </div>
              <RevealText className='mt-5 text-4xl font-light leading-[1.05] tracking-tight md:text-5xl'>
                {'Native protocol compliance.\nNo translation layers.'}
              </RevealText>
            </div>
            <p className='max-w-xs text-sm leading-relaxed text-foreground/45'>
              Direct register-level communication with field devices. No
              middleware, no protocol gateways, no added latency.
            </p>
          </div>

          <div
            className='flex flex-col overflow-hidden rounded-2xl border border-border/30 md:relative md:block'
            onMouseMove={handleMouse}
          >
            <div className='relative h-[280px] w-full shrink-0 md:h-[480px]'>
              <img
                src='https://hebbkx1anhila5yf.public.blob.vercel-storage.com/Org%20Arc%20-%20Upscaled-Sk90jShfu7nltLnhoQbaMJC1YaQKuU.png'
                alt='Protocol architecture'
                className='absolute inset-0 h-full w-full object-cover object-center'
              />
            </div>

            <div className='flex flex-col gap-3 p-4 md:absolute md:bottom-4 md:right-4 md:w-72 md:p-0'>
              <div
                className='rounded-xl border border-card/50 p-6'
                style={{
                  backdropFilter: 'blur(24px)',
                  WebkitBackdropFilter: 'blur(24px)',
                  background: 'hsl(var(--card) / 0.60)',
                }}
              >
                <Tag>NATIVE</Tag>
                <h3 className='mb-2 mt-3 text-lg font-light'>
                  Modbus TCP / RTU
                </h3>
                <p className='mb-4 text-xs leading-relaxed text-foreground/45'>
                  Direct register reads at configurable intervals. RS-485 serial
                  and TCP/IP.
                </p>
                <div className='rounded-lg border border-border/30 bg-foreground/[0.05] p-3 font-mono text-[11px] leading-relaxed text-foreground/50'>
                  <span className='text-foreground/25'># register map</span>
                  <br />
                  <span className='text-blue-600/70 dark:text-blue-400'>
                    40001
                  </span>
                  : inlet_temp (float32)
                  <br />
                  <span className='text-blue-600/70 dark:text-blue-400'>
                    40003
                  </span>
                  : humidity (float32)
                  <br />
                  <span className='text-blue-600/70 dark:text-blue-400'>
                    40005
                  </span>
                  : diff_pressure (float32)
                </div>
              </div>

              <div
                className='rounded-xl border border-card/50 p-6'
                style={{
                  backdropFilter: 'blur(24px)',
                  WebkitBackdropFilter: 'blur(24px)',
                  background: 'hsl(var(--card) / 0.60)',
                }}
              >
                <div className='mb-2 flex items-center gap-2'>
                  <div className='h-2 w-2 animate-pulse rounded-full bg-emerald-500/80' />
                  <span className='text-xs tracking-widest text-foreground/40'>
                    BACnet · SNMP · OPC UA
                  </span>
                </div>
                <p className='text-sm text-foreground/45'>
                  BACnet/IP object support. SNMP v2c/v3 trap receiver. OPC UA
                  client for external integrations.
                </p>
              </div>
            </div>
          </div>
        </div>
      </section>

      {/* ── COMPLIANCE & AUDIT ──────────────────────────────────────────────── */}
      <section
        id='compliance'
        className='border-t border-border/30 px-6 py-32 md:px-12 lg:px-20'
      >
        <div className='mx-auto max-w-6xl'>
          <div className='mb-16'>
            <PixelIcon type='compliance' size={40} />
            <div className='mt-4'>
              <Tag>COMPLIANCE</Tag>
            </div>
            <RevealText className='mt-5 text-4xl font-light leading-[1.05] tracking-tight md:text-5xl'>
              {'Full audit trail.\nEvery reading, every threshold.'}
            </RevealText>
          </div>

          <div className='grid grid-cols-1 gap-8 lg:grid-cols-2'>
            <div className='space-y-6'>
              <p className='text-sm leading-relaxed text-foreground/45'>
                Every sensor reading is stored with microsecond timestamps.
                Every threshold breach generates a tamper-evident audit record
                suitable for regulatory inspection.
              </p>

              <div className='space-y-4'>
                {[
                  {
                    label: 'Configurable Threshold Envelopes',
                    desc: 'Continuous envelope verification against user-defined thermal and humidity boundaries',
                  },
                  {
                    label: 'Tamper-Evident Logging',
                    desc: 'Hash-chained audit records with cryptographic integrity verification',
                  },
                  {
                    label: 'Historical Trending',
                    desc: 'Long-term environmental data storage at full resolution for operational review',
                  },
                ].map((item) => (
                  <div key={item.label} className='flex gap-4'>
                    <div className='w-1 shrink-0 rounded-full bg-foreground/10' />
                    <div>
                      <h3 className='mb-1 text-sm font-light'>{item.label}</h3>
                      <p className='text-xs text-foreground/35'>{item.desc}</p>
                    </div>
                  </div>
                ))}
              </div>

              <div className='flex flex-col gap-2 pt-4'>
                {[
                  'Embedded Linux Appliance',
                  'ARM Cortex-A8 SoC',
                  'Modbus TCP / RTU',
                  'BACnet/IP · SNMP v3',
                ].map((badge) => (
                  <div
                    key={badge}
                    className='flex items-center gap-2 text-xs text-foreground/25'
                  >
                    <span className='h-1 w-1 rounded-full bg-foreground/25' />
                    {badge}
                  </div>
                ))}
              </div>
            </div>

            {/* Live audit log */}
            <BentoCard className='p-6' delay={0}>
              <div className='mb-4 text-xs uppercase tracking-widest text-foreground/30'>
                Live Audit Trail
              </div>
              <div className='space-y-2'>
                {[
                  {
                    time: '12:34:21',
                    action: 'threshold_checked',
                    status: 'pass',
                  },
                  {
                    time: '12:34:18',
                    action: 'sensor_polled',
                    status: 'nominal',
                  },
                  {
                    time: '12:34:15',
                    action: 'reading_stored',
                    status: 'committed',
                  },
                  {
                    time: '12:34:12',
                    action: 'calibration_verified',
                    status: 'pass',
                  },
                  {
                    time: '12:34:09',
                    action: 'hash_chain_extended',
                    status: 'valid',
                  },
                ].map((log, i) => (
                  <div
                    key={i}
                    className='group flex cursor-pointer items-center gap-3 rounded-lg border border-border/20 bg-foreground/[0.02] px-3 py-2.5 transition-colors hover:bg-foreground/[0.04]'
                    style={{
                      animation: `fadeInUp 0.5s cubic-bezier(0.16,1,0.3,1) ${i * 80}ms both`,
                    }}
                  >
                    <span className='min-w-[60px] font-mono text-[10px] text-foreground/25'>
                      {log.time}
                    </span>
                    <span className='flex-1 text-[11px] font-light text-foreground/50'>
                      {log.action}
                    </span>
                    <span className='h-1.5 w-1.5 rounded-full bg-green-500/60 transition-colors group-hover:bg-green-500' />
                  </div>
                ))}
              </div>
            </BentoCard>
          </div>
        </div>
      </section>

      {/* ── TECHNICAL SPECIFICATIONS ───────────────────────────────────────── */}
      <TechSpecsSection />

      {/* ── MARQUEE CAPABILITIES ───────────────────────────────────────────── */}
      <section className='select-none overflow-hidden border-t border-border/30 py-0'>
        <div
          className='flex border-b border-border/30'
          style={{ animation: 'marqueeLeft 28s linear infinite' }}
        >
          {[...Array(3)].map((_, rep) => (
            <div key={rep} className='flex shrink-0'>
              {[
                'Temperature',
                'Humidity',
                'Differential Pressure',
                'Power Usage',
                'Smoke Detection',
                'Water Leak',
                'Door Contact',
                'Cabinet Lock',
                'Air Flow',
                'Dew Point',
              ].map((cap) => (
                <div
                  key={cap}
                  className='flex shrink-0 items-center gap-6 border-r border-border/30 px-10 py-5'
                >
                  <span className='h-1.5 w-1.5 shrink-0 rounded-full bg-foreground/20' />
                  <span className='whitespace-nowrap text-sm tracking-wide text-foreground/45'>
                    {cap}
                  </span>
                </div>
              ))}
            </div>
          ))}
        </div>
        <div
          className='flex'
          style={{ animation: 'marqueeRight 22s linear infinite' }}
        >
          {[...Array(3)].map((_, rep) => (
            <div key={rep} className='flex shrink-0'>
              {[
                'Modbus TCP',
                'Modbus RTU',
                'BACnet/IP',
                'SNMP v3',
                'OPC UA',
                'Alarm Relay',
                'Dry Contact I/O',
                'PRU Real-Time',
                'Cable Sensing',
                'Seismic Monitor',
              ].map((cap) => (
                <div
                  key={cap}
                  className='flex shrink-0 items-center gap-6 border-r border-border/30 px-10 py-5'
                >
                  <span className='bg-foreground/12 h-1.5 w-1.5 shrink-0 rounded-full' />
                  <span className='whitespace-nowrap text-sm tracking-wide text-foreground/30'>
                    {cap}
                  </span>
                </div>
              ))}
            </div>
          ))}
        </div>
      </section>

      {/* ── LIVE TELEMETRY ─────────────────────────────────────────────────── */}
      <section
        id='telemetry'
        className='border-t border-border/30 px-6 py-32 md:px-12 lg:px-20'
      >
        <div className='mx-auto max-w-6xl'>
          <div className='grid grid-cols-1 items-center gap-20 lg:grid-cols-2'>
            <div>
              <PixelIcon type='telemetry' size={40} />
              <div className='mt-4'>
                <Tag>LIVE TELEMETRY</Tag>
              </div>
              <RevealText className='mt-5 text-4xl font-light leading-[1.05] tracking-tight md:text-5xl lg:text-6xl'>
                {'Continuous monitoring.\n24 / 365.'}
              </RevealText>
              <p className='mt-6 max-w-sm text-base leading-relaxed text-foreground/40'>
                Every sensor in the facility reports at sub-second intervals.
                The appliance processes, validates, and stores all readings
                without external dependencies.
              </p>
              <div className='mt-10 flex items-end gap-2'>
                <LiveSensorCounter />
                <span className='mb-1 text-sm tracking-wide text-foreground/30'>
                  readings per hour
                </span>
              </div>
            </div>
            <div className='relative'>
              <LiveTelemetryFeed />
            </div>
          </div>
        </div>
      </section>

      {/* ── DASHBOARD TRANSITION / CTA ─────────────────────────────────────── */}
      <DashboardTransition />

      {/* ── FOOTER ──────────────────────────────────────────────────────────── */}
      <footer className='border-t border-border/30 px-6 py-10 md:px-12 lg:px-20'>
        <div className='mx-auto flex max-w-6xl flex-col items-start justify-between gap-8 md:flex-row md:items-center'>
          <span className='font-pixel text-xs tracking-[0.25em] text-foreground/50'>
            Digital Current
          </span>

          {/* Nav sections */}
          <div className='flex flex-wrap items-center gap-x-8 gap-y-3'>
            {[
              { label: 'Sensors', target: 'sensors' },
              { label: 'Protocols', target: 'protocols' },
              { label: 'Compliance', target: 'compliance' },
              { label: 'Telemetry', target: 'telemetry' },
              { label: 'Specifications', target: 'specs' },
            ].map((l) => (
              <button
                key={l.label}
                onClick={() => {
                  const el = document.getElementById(l.target)
                  if (el)
                    el.scrollIntoView({ behavior: 'smooth', block: 'start' })
                }}
                className='cursor-pointer border-none bg-transparent text-xs tracking-widest text-foreground/35 transition-colors hover:text-foreground/70'
              >
                {l.label}
              </button>
            ))}
          </div>

          {/* External links */}
          <div className='flex flex-wrap items-center gap-6'>
            {[
              {
                label: 'Semitrónica Lda.',
                href: 'https://semitronica.pt',
              },
              {
                label: 'DC: Digital Current',
                href: 'https://dc.semitronica.pt/',
              },
              {
                label: 'IoT R&D Program',
                href: 'https://semitronica.pt/iot-program',
              },
              {
                label: 'iON Electricity',
                href: 'https://ionelectricity.com',
              },
            ].map((l) => (
              <a
                key={l.label}
                href={l.href}
                target='_blank'
                rel='noopener noreferrer'
                className='text-xs tracking-widest text-foreground/25 transition-colors hover:text-foreground/55'
              >
                {l.label}
              </a>
            ))}
          </div>
        </div>
        <div className='mx-auto mt-8 max-w-6xl border-t border-border/20 pt-6'>
          <span className='text-xs text-foreground/20'>
            © 2026 Semitrónica Lda. All rights reserved.
          </span>
        </div>
      </footer>
    </div>
  )
}
