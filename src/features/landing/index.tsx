import React, { useRef, useEffect, useState, useCallback } from 'react'
import {
  IntroAnimation,
  HERO_REVEAL_MS,
} from './components/intro-animation'
import { PixelIcon } from './components/pixel-icon'
import {
  LiveTelemetryFeed,
  LiveSensorCounter,
} from './components/live-telemetry-feed'
import { RevealText } from './components/reveal-text'
import { StackingCards } from './components/stacking-cards'
import { LandingNav } from './components/landing-nav'
import { TechSpecsSection } from './components/tech-specs-section'
import { DashboardTransition } from './components/dashboard-transition'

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
      className={`group relative rounded-2xl border border-border/30 bg-card overflow-hidden transition-all duration-700 hover:border-border/60 hover:bg-card/90 ${className}`}
      style={{
        opacity: inView ? 1 : 0,
        transform: inView ? 'translateY(0)' : 'translateY(28px)',
        transition: `opacity 0.7s ease ${delay}ms, transform 0.7s ease ${delay}ms, border-color 0.3s ease, background-color 0.3s ease`,
      }}
    >
      {/* Hover glow spot */}
      <div
        className='pointer-events-none absolute inset-0 opacity-0 group-hover:opacity-100 transition-opacity duration-500'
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
    <span className='inline-flex items-center gap-1.5 px-3 py-1 rounded-full text-[11px] tracking-widest font-sans text-foreground/40 bg-foreground/[0.04]'>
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
    <div className='bg-background text-foreground min-h-screen font-ibm-plex antialiased'>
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
          className='absolute inset-0 w-full h-full object-cover z-0'
          src='https://hebbkx1anhila5yf.public.blob.vercel-storage.com/agentic-hero-9yW3wnTNMfn2U6lsVhTTZSJFEvAoSj.mp4'
          style={{
            transform: videoReady ? 'scale(1.05)' : 'scale(0.85)',
            transition:
              'transform 2s cubic-bezier(0.16, 1, 0.3, 1)',
          }}
        />

        {/* Progressive blur + gradient from bottom */}
        <div
          className='absolute inset-x-0 bottom-0 z-10 pointer-events-none'
          style={{
            height: '65%',
            background:
              'linear-gradient(to top, hsl(var(--background)) 0%, hsl(var(--background)) 18%, hsl(var(--background) / 0.85) 35%, hsl(var(--background) / 0.5) 55%, hsl(var(--background) / 0.15) 75%, transparent 100%)',
          }}
        />
        <div
          className='absolute inset-x-0 bottom-0 z-10 pointer-events-none'
          style={{
            height: '20%',
            backdropFilter: 'blur(12px)',
            WebkitBackdropFilter: 'blur(12px)',
            maskImage:
              'linear-gradient(to top, black 0%, transparent 100%)',
            WebkitMaskImage:
              'linear-gradient(to top, black 0%, transparent 100%)',
          }}
        />
        <div
          className='absolute inset-x-0 bottom-0 z-10 pointer-events-none'
          style={{
            height: '38%',
            backdropFilter: 'blur(6px)',
            WebkitBackdropFilter: 'blur(6px)',
            maskImage:
              'linear-gradient(to top, black 0%, transparent 100%)',
            WebkitMaskImage:
              'linear-gradient(to top, black 0%, transparent 100%)',
          }}
        />
        <div
          className='absolute inset-x-0 bottom-0 z-10 pointer-events-none'
          style={{
            height: '55%',
            backdropFilter: 'blur(2px)',
            WebkitBackdropFilter: 'blur(2px)',
            maskImage:
              'linear-gradient(to top, black 0%, transparent 100%)',
            WebkitMaskImage:
              'linear-gradient(to top, black 0%, transparent 100%)',
          }}
        />

        <div className='h-20' />

        {/* Title + metrics */}
        <div className='absolute inset-x-0 bottom-0 z-30 flex flex-col px-6 md:px-12 pb-12 max-w-3xl'>
          <h1
            className='text-6xl sm:text-7xl md:text-8xl font-light leading-[1.0] tracking-tight mb-10'
            style={{
              fontFamily: '"IBM Plex Sans", sans-serif',
              opacity: heroReady ? 1 : 0,
              filter: heroReady ? 'blur(0px)' : 'blur(24px)',
              transform: heroReady
                ? 'translateY(0px)'
                : 'translateY(32px)',
              transition:
                'opacity 1s cubic-bezier(0.16,1,0.3,1) 0ms, filter 1s cubic-bezier(0.16,1,0.3,1) 0ms, transform 1s cubic-bezier(0.16,1,0.3,1) 0ms',
            }}
          >
            Environmental
            <br />
            telemetry for
            <br />
            critical facilities.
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
                  filter: heroReady
                    ? 'blur(0px)'
                    : 'blur(16px)',
                  transform: heroReady
                    ? 'translateY(0px)'
                    : 'translateY(20px)',
                  transition: `opacity 0.8s cubic-bezier(0.16,1,0.3,1) ${120 + i * 80}ms, filter 0.8s cubic-bezier(0.16,1,0.3,1) ${120 + i * 80}ms, transform 0.8s cubic-bezier(0.16,1,0.3,1) ${120 + i * 80}ms`,
                }}
              >
                <div
                  className='text-3xl sm:text-4xl font-light tracking-tight'
                  style={{
                    fontFamily: '"IBM Plex Sans", sans-serif',
                  }}
                >
                  {stat.value}
                </div>
                <div
                  className='text-xs text-foreground/40 tracking-widest uppercase mt-1'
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
      <section id='sensors' className='py-32 px-6 md:px-12 lg:px-20'>
        <div className='max-w-6xl mx-auto'>
          <div className='mb-16'>
            <PixelIcon type='sensors' size={40} />
            <div className='mt-4'>
              <Tag>SENSOR PLATFORM</Tag>
            </div>
            <RevealText className='mt-5 text-4xl md:text-5xl lg:text-6xl font-light tracking-tight leading-[1.05]'>
              {'Rack-level visibility\nacross every zone.'}
            </RevealText>
          </div>

          <div
            className='grid grid-cols-12 grid-rows-auto gap-3'
            onMouseMove={handleMouse}
          >
            {/* Big top card */}
            <BentoCard
              className='col-span-12 p-8 min-h-[200px] flex flex-col justify-between relative overflow-hidden'
              delay={0}
            >
              <div className='relative z-10'>
                <div className='w-10 h-10 rounded-xl border border-border/40 bg-card/60 flex items-center justify-center mb-6'>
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
                <h3 className='text-xl font-light mb-3'>
                  Sensor Array Management
                </h3>
                <p className='text-sm text-foreground/45 leading-relaxed max-w-sm'>
                  Centralised registration of temperature, humidity, differential pressure, and power sensors across all rack positions. Modbus TCP/RTU and BACnet auto-discovery with configurable polling intervals.
                </p>
              </div>
            </BentoCard>

            {/* Bottom row */}
            <BentoCard
              className='col-span-12 md:col-span-4 p-8 min-h-[200px]'
              delay={120}
            >
              <div className='w-10 h-10 rounded-xl border border-border/40 flex items-center justify-center mb-5'>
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
              <h3 className='text-lg font-light mb-2'>
                Threshold Auditing
              </h3>
              <p className='text-sm text-foreground/45 leading-relaxed'>
                ASHRAE-compliant threshold enforcement with full audit trail. Every breach logged with timestamp, duration, and zone context.
              </p>
            </BentoCard>

            <BentoCard
              className='col-span-12 md:col-span-4 p-8 min-h-[200px]'
              delay={160}
            >
              <div className='w-10 h-10 rounded-xl border border-border/40 flex items-center justify-center mb-5'>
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
              <h3 className='text-lg font-light mb-2'>
                Alert Escalation
              </h3>
              <p className='text-sm text-foreground/45 leading-relaxed'>
                Multi-tier notification chains — SMTP, SMS, voice. Configurable delay-per-level with acknowledgement tracking and automatic de-escalation.
              </p>
            </BentoCard>

            <BentoCard
              className='col-span-12 md:col-span-4 p-8 min-h-[200px]'
              delay={200}
            >
              <div className='w-10 h-10 rounded-xl border border-border/40 flex items-center justify-center mb-5'>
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
              <h3 className='text-lg font-light mb-2'>
                Redundant Sensor Arrays
              </h3>
              <p className='text-sm text-foreground/45 leading-relaxed'>
                Dual-path sensor redundancy with automatic failover. Sensor drift detection and calibration scheduling per NIST traceability requirements.
              </p>
            </BentoCard>
          </div>
        </div>
      </section>

      {/* ── SUBSYSTEMS (stacking cards) ────────────────────────────────────── */}
      <section
        className='py-32 px-6 md:px-12 lg:px-20 border-t border-border/30'
      >
        <div className='max-w-6xl mx-auto'>
          <div className='flex flex-col md:flex-row md:items-end md:justify-between gap-8 mb-16'>
            <div>
              <PixelIcon type='telemetry' size={40} />
              <div className='mt-4'>
                <Tag>SUBSYSTEMS</Tag>
              </div>
              <RevealText className='mt-5 text-4xl md:text-5xl font-light tracking-tight leading-[1.05]'>
                {'Four monitoring domains.\nOne consolidated view.'}
              </RevealText>
            </div>
            <p className='text-sm text-foreground/45 leading-relaxed max-w-xs'>
              Each subsystem operates independently with its own sensor bus and threshold envelope. Data converges at the appliance for cross-domain correlation.
            </p>
          </div>

          <StackingCards />
        </div>
      </section>

      {/* ── DEPLOYMENT STEPS ──────────────────────────────────────────────── */}
      <section
        id='deployment'
        className='py-32 px-6 md:px-12 lg:px-20 border-t border-border/30 overflow-hidden'
      >
        <div className='max-w-6xl mx-auto'>
          <div className='mb-16'>
            <PixelIcon type='deployment' size={40} />
            <div className='mt-4'>
              <Tag>DEPLOYMENT</Tag>
            </div>
            <RevealText className='mt-5 text-4xl md:text-5xl font-light tracking-tight leading-[1.05]'>
              {'From rack survey to\nfull commissioning.'}
            </RevealText>
          </div>

          <div
            className='grid grid-cols-1 md:grid-cols-4 gap-3'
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
                className='relative overflow-hidden flex flex-col min-h-[320px]'
                delay={step.delay}
              >
                <div className='absolute inset-x-0 top-0 h-56 pointer-events-none'>
                  <img
                    src={step.img}
                    alt={step.title}
                    className='w-full h-full object-cover object-top'
                    style={{
                      maskImage:
                        'linear-gradient(to bottom, black 0%, black 30%, transparent 80%)',
                      WebkitMaskImage:
                        'linear-gradient(to bottom, black 0%, black 30%, transparent 80%)',
                    }}
                  />
                </div>
                <div className='relative z-10 p-7'>
                  <span className='font-pixel text-[11px] text-foreground/20 tracking-widest block'>
                    {step.n}
                  </span>
                </div>
                <div className='relative z-10 px-7 pb-7 mt-auto pt-16'>
                  <h3 className='text-2xl font-light mb-3'>
                    {step.title}
                  </h3>
                  <p className='text-sm text-foreground/45 leading-relaxed'>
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
        className='py-32 px-6 md:px-12 lg:px-20 border-t border-border/30'
      >
        <div className='max-w-6xl mx-auto'>
          <div className='flex flex-col md:flex-row md:items-end md:justify-between gap-8 mb-16'>
            <div>
              <PixelIcon type='protocols' size={40} />
              <div className='mt-4'>
                <Tag>PROTOCOLS</Tag>
              </div>
              <RevealText className='mt-5 text-4xl md:text-5xl font-light tracking-tight leading-[1.05]'>
                {'Native protocol compliance.\nNo translation layers.'}
              </RevealText>
            </div>
            <p className='text-sm text-foreground/45 leading-relaxed max-w-xs'>
              Direct register-level communication with field devices. No middleware, no protocol gateways, no added latency.
            </p>
          </div>

          <div
            className='rounded-2xl overflow-hidden border border-border/30 flex flex-col md:block md:relative'
            onMouseMove={handleMouse}
          >
            <div className='relative w-full h-[280px] md:h-[480px] shrink-0'>
              <img
                src='https://hebbkx1anhila5yf.public.blob.vercel-storage.com/Org%20Arc%20-%20Upscaled-Sk90jShfu7nltLnhoQbaMJC1YaQKuU.png'
                alt='Protocol architecture'
                className='absolute inset-0 w-full h-full object-cover object-center'
              />
            </div>

            <div className='flex flex-col gap-3 p-4 md:absolute md:bottom-4 md:right-4 md:p-0 md:w-72'>
              <div
                className='rounded-xl border border-card/50 p-6'
                style={{
                  backdropFilter: 'blur(24px)',
                  WebkitBackdropFilter: 'blur(24px)',
                  background: 'hsl(var(--card) / 0.60)',
                }}
              >
                <Tag>NATIVE</Tag>
                <h3 className='mt-3 text-lg font-light mb-2'>
                  Modbus TCP / RTU
                </h3>
                <p className='text-xs text-foreground/45 leading-relaxed mb-4'>
                  Direct register reads at configurable intervals. Function codes 03/04 for holding and input registers. RS-485 serial and TCP/IP.
                </p>
                <div className='bg-foreground/[0.05] rounded-lg border border-border/30 p-3 font-mono text-[11px] text-foreground/50 leading-relaxed'>
                  <span className='text-foreground/25'>
                    # register map
                  </span>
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
                <div className='flex items-center gap-2 mb-2'>
                  <div className='w-2 h-2 rounded-full bg-emerald-500/80 animate-pulse' />
                  <span className='text-xs text-foreground/40 tracking-widest'>
                    BACnet · SNMP · OPC UA
                  </span>
                </div>
                <p className='text-sm text-foreground/45'>
                  Full BACnet/IP object support. SNMP v2c/v3 trap receiver. OPC UA client for integration with BMS and SCADA systems.
                </p>
              </div>
            </div>
          </div>
        </div>
      </section>

      {/* ── COMPLIANCE & AUDIT ──────────────────────────────────────────────── */}
      <section
        id='compliance'
        className='py-32 px-6 md:px-12 lg:px-20 border-t border-border/30'
      >
        <div className='max-w-6xl mx-auto'>
          <div className='mb-16'>
            <PixelIcon type='compliance' size={40} />
            <div className='mt-4'>
              <Tag>COMPLIANCE</Tag>
            </div>
            <RevealText className='mt-5 text-4xl md:text-5xl font-light tracking-tight leading-[1.05]'>
              {'Full audit trail.\nEvery reading, every threshold.'}
            </RevealText>
          </div>

          <div className='grid grid-cols-1 lg:grid-cols-2 gap-8'>
            <div className='space-y-6'>
              <p className='text-sm text-foreground/45 leading-relaxed'>
                Every sensor reading is stored with microsecond timestamps. Every threshold breach generates a tamper-evident audit record suitable for regulatory inspection.
              </p>

              <div className='space-y-4'>
                {[
                  {
                    label: 'ASHRAE A1/A2 Compliance',
                    desc: 'Continuous envelope verification against published thermal guidelines',
                  },
                  {
                    label: 'Tamper-Evident Logging',
                    desc: 'Hash-chained audit records with cryptographic integrity verification',
                  },
                  {
                    label: 'Historical Trending',
                    desc: 'Up to 10 years of environmental data at full resolution for capacity planning',
                  },
                ].map((item) => (
                  <div key={item.label} className='flex gap-4'>
                    <div className='w-1 bg-foreground/10 rounded-full shrink-0' />
                    <div>
                      <h3 className='text-sm font-light mb-1'>
                        {item.label}
                      </h3>
                      <p className='text-xs text-foreground/35'>
                        {item.desc}
                      </p>
                    </div>
                  </div>
                ))}
              </div>

              <div className='pt-4 flex flex-col gap-2'>
                {[
                  'ASHRAE TC 9.9',
                  'EN 50600',
                  'TIA-942',
                  'ISO 27001 Annex A',
                ].map((badge) => (
                  <div
                    key={badge}
                    className='flex items-center gap-2 text-xs text-foreground/25'
                  >
                    <span className='w-1 h-1 rounded-full bg-foreground/25' />
                    {badge}
                  </div>
                ))}
              </div>
            </div>

            {/* Live audit log */}
            <BentoCard className='p-6' delay={0}>
              <div className='text-xs text-foreground/30 tracking-widest uppercase mb-4'>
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
                    className='flex items-center gap-3 px-3 py-2.5 rounded-lg bg-foreground/[0.02] hover:bg-foreground/[0.04] transition-colors border border-border/20 group cursor-pointer'
                    style={{
                      animation: `fadeInUp 0.5s cubic-bezier(0.16,1,0.3,1) ${i * 80}ms both`,
                    }}
                  >
                    <span className='text-[10px] text-foreground/25 font-mono min-w-[60px]'>
                      {log.time}
                    </span>
                    <span className='text-[11px] text-foreground/50 font-light flex-1'>
                      {log.action}
                    </span>
                    <span className='w-1.5 h-1.5 rounded-full bg-green-500/60 group-hover:bg-green-500 transition-colors' />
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
      <section className='py-0 border-t border-border/30 overflow-hidden select-none'>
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
                  className='flex items-center gap-6 px-10 py-5 border-r border-border/30 shrink-0'
                >
                  <span className='w-1.5 h-1.5 rounded-full bg-foreground/20 shrink-0' />
                  <span className='text-sm text-foreground/45 whitespace-nowrap tracking-wide'>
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
                'PUE Calculation',
                'Capacity Planning',
                'Cable Sensing',
                'Seismic Monitor',
              ].map((cap) => (
                <div
                  key={cap}
                  className='flex items-center gap-6 px-10 py-5 border-r border-border/30 shrink-0'
                >
                  <span className='w-1.5 h-1.5 rounded-full bg-foreground/12 shrink-0' />
                  <span className='text-sm text-foreground/30 whitespace-nowrap tracking-wide'>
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
        className='py-32 px-6 md:px-12 lg:px-20 border-t border-border/30'
      >
        <div className='max-w-6xl mx-auto'>
          <div className='grid grid-cols-1 lg:grid-cols-2 gap-20 items-center'>
            <div>
              <PixelIcon type='telemetry' size={40} />
              <div className='mt-4'>
                <Tag>LIVE TELEMETRY</Tag>
              </div>
              <RevealText className='mt-5 text-4xl md:text-5xl lg:text-6xl font-light tracking-tight leading-[1.05]'>
                {'Continuous monitoring.\n24 / 7 / 365.'}
              </RevealText>
              <p className='mt-6 text-base text-foreground/40 leading-relaxed max-w-sm'>
                Every sensor in the facility reports at sub-second intervals. The appliance processes, validates, and stores all readings without external dependencies.
              </p>
              <div className='mt-10 flex items-end gap-2'>
                <LiveSensorCounter />
                <span className='text-foreground/30 text-sm mb-1 tracking-wide'>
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
      <footer className='py-10 px-6 md:px-12 lg:px-20 border-t border-border/30'>
        <div className='max-w-6xl mx-auto flex flex-col md:flex-row items-start md:items-center justify-between gap-8'>
          <span className='font-pixel text-xs tracking-[0.25em] text-foreground/50'>
            DC EMS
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
                  if (el) el.scrollIntoView({ behavior: 'smooth', block: 'start' })
                }}
                className='text-xs text-foreground/35 hover:text-foreground/70 transition-colors tracking-widest bg-transparent border-none cursor-pointer'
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
                href: 'https://semitronica.pt/dc',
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
                className='text-xs text-foreground/25 hover:text-foreground/55 transition-colors tracking-widest'
              >
                {l.label}
              </a>
            ))}
          </div>
        </div>
        <div className='max-w-6xl mx-auto mt-8 pt-6 border-t border-border/20'>
          <span className='text-xs text-foreground/20'>
            © 2026 Semitrónica Lda. All rights reserved.
          </span>
        </div>
      </footer>
    </div>
  )
}
