import React, { useEffect, useRef, useState } from 'react'

const SUBSYSTEMS = [
  {
    label: 'TEMPERATURE',
    title: 'Rack-level temperature mapping',
    desc: 'Dual-sensor arrays per rack unit — inlet and exhaust. Continuous differential monitoring across hot and cold aisles with per-zone threshold enforcement.',
    stats: [
      { v: '±0.3°C', l: 'accuracy' },
      { v: '1s', l: 'poll interval' },
    ],
    img: 'https://hebbkx1anhila5yf.public.blob.vercel-storage.com/researcher-CvhqOuV6irGwBOnJoTGFlXdbyYBRjb.png',
  },
  {
    label: 'HUMIDITY',
    title: 'Psychrometric compliance monitoring',
    desc: 'ASHRAE-compliant humidity tracking with dew point calculation. Automatic alerting when conditions approach condensation thresholds or static discharge risk zones.',
    stats: [
      { v: '±2% RH', l: 'precision' },
      { v: '40–60%', l: 'target range' },
    ],
    img: 'https://hebbkx1anhila5yf.public.blob.vercel-storage.com/coder-9bItvCegU6TXUqbX3tUXGBAtvkBkXp.png',
  },
  {
    label: 'POWER',
    title: 'Per-circuit power distribution analysis',
    desc: 'Branch circuit monitoring with kW/kVA/PF telemetry per PDU. Historical trending for capacity planning and PUE benchmarking against facility baselines.',
    stats: [
      { v: '3-phase', l: 'metering' },
      { v: '0.1%', l: 'accuracy class' },
    ],
    img: 'https://hebbkx1anhila5yf.public.blob.vercel-storage.com/analyst-Ysxnqg7Fpy2cfA56PiIttv1KximMhT.png',
  },
  {
    label: 'ACCESS & SECURITY',
    title: 'Physical access audit logging',
    desc: 'Door contact sensors, cabinet lock monitoring, and environmental intrusion detection. Full chain-of-custody logging with tamper-evident timestamps.',
    stats: [
      { v: '<100ms', l: 'event latency' },
      { v: '365 days', l: 'log retention' },
    ],
    img: 'https://hebbkx1anhila5yf.public.blob.vercel-storage.com/executor-o1q6509qMLXMtpBIGo49vcgOu34sI1.png',
  },
]

const STICKY_TOP = 80
const STICKY_STEP = 16
const SCALE_STEP = 0.04
const OFFSET_STEP = 8

function Tag({ children }: { children: React.ReactNode }) {
  return (
    <span className='inline-flex items-center px-3 py-1 rounded-full text-[11px] tracking-widest font-sans text-foreground/40 bg-foreground/[0.04]'>
      {children}
    </span>
  )
}

export function StackingCards() {
  const cardRefs = useRef<(HTMLDivElement | null)[]>([])
  const [depth, setDepth] = useState<number[]>(SUBSYSTEMS.map(() => 0))

  useEffect(() => {
    function onScroll() {
      const nextDepth = SUBSYSTEMS.map((_, i) => {
        let count = 0
        for (let j = i + 1; j < SUBSYSTEMS.length; j++) {
          const el = cardRefs.current[j]
          if (!el) continue
          const rect = el.getBoundingClientRect()
          const stickyTopJ = STICKY_TOP + j * STICKY_STEP
          if (rect.top <= stickyTopJ + 2) count++
        }
        return count
      })
      setDepth(nextDepth)
    }

    window.addEventListener('scroll', onScroll, { passive: true })
    onScroll()
    return () => window.removeEventListener('scroll', onScroll)
  }, [])

  return (
    <div
      className='flex flex-col'
      style={{ perspective: '1400px', perspectiveOrigin: '50% 0%' }}
    >
      {SUBSYSTEMS.map((sub, i) => {
        const d = depth[i]
        const scale = 1 - d * SCALE_STEP
        const translateY = d * OFFSET_STEP

        return (
          <div
            key={sub.label}
            ref={(el) => {
              cardRefs.current[i] = el
            }}
            className='sticky mb-4'
            style={{
              top: `${STICKY_TOP + i * STICKY_STEP}px`,
              zIndex: 10 + i,
            }}
          >
            <div
              style={{
                transform: `scale(${scale}) translateY(${translateY}px)`,
                transformOrigin: 'top center',
                transition:
                  'transform 0.3s cubic-bezier(0.16,1,0.3,1)',
                willChange: 'transform',
              }}
            >
              <div className='group relative bg-card rounded-2xl border border-border/30 overflow-hidden cursor-pointer'>
                {/* ── MOBILE: image top, fades out at bottom ── */}
                {sub.img && (
                  <div className='relative w-full h-52 pointer-events-none md:hidden'>
                    <img
                      src={sub.img}
                      alt={sub.label}
                      className='absolute inset-0 w-full h-full object-cover object-center'
                      style={{
                        maskImage:
                          'linear-gradient(to bottom, black 0%, black 35%, transparent 85%)',
                        WebkitMaskImage:
                          'linear-gradient(to bottom, black 0%, black 35%, transparent 85%)',
                      }}
                    />
                  </div>
                )}

                {/* ── DESKTOP: image right, fades out at left ── */}
                {sub.img && (
                  <div className='hidden md:block absolute inset-y-0 right-0 w-1/2 pointer-events-none'>
                    <img
                      src={sub.img}
                      alt={sub.label}
                      className='w-full h-full object-cover object-center'
                    />
                    <div
                      className='absolute inset-0'
                      style={{
                        background:
                          'linear-gradient(to right, hsl(var(--card)) 0%, transparent 55%)',
                      }}
                    />
                  </div>
                )}

                {/* Text content */}
                <div className='relative z-10 p-8'>
                  <div className='md:max-w-[60%]'>
                    <div className='flex items-start justify-between mb-6'>
                      <Tag>{sub.label}</Tag>
                    </div>
                    <h3 className='text-xl font-light mb-3'>
                      {sub.title}
                    </h3>
                    <p className='text-sm text-foreground/45 leading-relaxed mb-8'>
                      {sub.desc}
                    </p>
                  </div>
                  <div className='flex gap-8 pt-6 border-t border-border/30'>
                    {sub.stats.map((s) => (
                      <div key={s.l}>
                        <div className='text-2xl font-light'>
                          {s.v}
                        </div>
                        <div className='text-[11px] text-foreground/35 tracking-widest mt-0.5'>
                          {s.l}
                        </div>
                      </div>
                    ))}
                  </div>
                </div>
              </div>
            </div>
          </div>
        )
      })}
    </div>
  )
}
