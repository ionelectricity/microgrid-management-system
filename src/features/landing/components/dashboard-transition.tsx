import { useState, useCallback } from 'react'
import { useNavigate } from '@tanstack/react-router'

// 1. IMPORT THIS

export function DashboardTransition() {
  const [transitioning, setTransitioning] = useState(false)
  const navigate = useNavigate() // 2. INITIALIZE THE HOOK

  const handleInitialize = useCallback(() => {
    setTransitioning(true)

    // After the transition animation completes, navigate to the dashboard
    setTimeout(() => {
      navigate({ to: '/dashboard' }) // 3. USE THE ROUTER INSTEAD OF WINDOW.LOCATION
    }, 900)
  }, [navigate])

  return (
    <section
      id='interface'
      className='relative overflow-hidden border-t border-border/30 px-6 py-32 md:px-12 lg:px-20'
    >
      {/* Background glow */}
      <div
        className='pointer-events-none absolute inset-0'
        style={{
          background:
            'radial-gradient(ellipse 80% 50% at 50% 100%, hsl(var(--primary) / 0.05), transparent 70%)',
        }}
      />

      <div className='relative z-10 mx-auto max-w-4xl text-center'>
        <h2 className='mb-6 text-4xl font-light leading-[1.05] tracking-tight md:text-5xl lg:text-6xl'>
          Access the monitoring
          <br />
          interface.
        </h2>
        <p className='mx-auto mb-10 max-w-lg text-sm leading-relaxed text-foreground/45'>
          The Digital Current Environment Monitoring System provides rack-level
          across all monitored zones. Temperature, humidity, power, and access
          data — consolidated into a single operational view.
        </p>

        {/* Dashboard preview card */}
        <div
          className='group relative mx-auto mb-10 max-w-3xl cursor-pointer overflow-hidden rounded-2xl border border-border/30'
          onClick={handleInitialize}
          style={{
            background: 'hsl(var(--card))',
            boxShadow:
              '0 28px 70px rgba(0,0,0,0.12), 0 1px 0 hsl(var(--card) / 0.95) inset',
            transform: transitioning ? 'scale(1.05)' : 'scale(1)',
            filter: transitioning ? 'blur(8px)' : 'blur(0px)',
            opacity: transitioning ? 0 : 1,
            transition:
              'transform 0.8s cubic-bezier(0.16,1,0.3,1), filter 0.8s cubic-bezier(0.16,1,0.3,1), opacity 0.8s ease',
          }}
        >
          {/* Mock titlebar */}
          <div className='flex items-center border-b border-border/30 bg-card/80 px-4 py-3'>
            <div className='flex gap-1.5'>
              <span className='h-2.5 w-2.5 rounded-full bg-red-400/60' />
              <span className='h-2.5 w-2.5 rounded-full bg-yellow-400/60' />
              <span className='h-2.5 w-2.5 rounded-full bg-green-400/60' />
            </div>
            <span className='text-foreground/28 mx-auto font-mono text-[10px] tracking-[0.18em]'>
              digital-current / dashboard — main
            </span>
            <div className='flex items-center gap-2'>
              <span className='relative inline-flex h-[7px] w-[7px]'>
                <span className='absolute inset-0 animate-ping rounded-full bg-emerald-500 opacity-40' />
                <span className='h-full w-full rounded-full bg-emerald-500' />
              </span>
              <span className='font-mono text-[8px] tracking-[0.16em] text-emerald-600/80'>
                ALL SENSORS NOMINAL
              </span>
            </div>
          </div>

          {/* Mock dashboard content */}
          <div className='p-6'>
            <div className='mb-4 grid grid-cols-4 gap-3'>
              {[
                { label: 'Cold Aisle', value: '22.4°C', sub: 'Nominal' },
                { label: 'Hot Aisle', value: '28.1°C', sub: 'Nominal' },
                { label: 'Humidity', value: '48% RH', sub: 'In range' },
                { label: 'Diff. Pressure', value: '0.045"', sub: 'Nominal' },
              ].map((m) => (
                <div
                  key={m.label}
                  className='rounded-xl border border-border/20 bg-background/50 p-3'
                >
                  <div className='mb-1 font-mono text-[8px] uppercase tracking-widest text-foreground/30'>
                    {m.label}
                  </div>
                  <div className='mb-0.5 font-mono text-lg font-light text-foreground/80'>
                    {m.value}
                  </div>
                  <div className='font-mono text-[8px] text-emerald-600/60'>
                    {m.sub}
                  </div>
                </div>
              ))}
            </div>

            {/* Mock chart area */}
            <div className='flex h-32 items-end gap-1 rounded-xl border border-border/20 bg-background/50 p-4'>
              {Array.from({ length: 24 }, (_, i) => {
                const h = 15 + Math.sin(i * 0.5) * 40 + Math.random() * 20
                return (
                  <div
                    key={i}
                    className='flex-1 rounded-sm bg-foreground/10 transition-all duration-300'
                    style={{ height: `${h}%` }}
                  />
                )
              })}
            </div>
          </div>

          {/* Hover overlay */}
          <div className='absolute inset-0 flex items-center justify-center bg-foreground/[0.02] opacity-0 transition-opacity duration-300 group-hover:opacity-100'>
            <div className='rounded-xl bg-foreground/90 px-8 py-3 text-sm font-medium tracking-widest text-background'>
              INITIALIZE INTERFACE
            </div>
          </div>
        </div>

        {/* CTA button */}
        <button
          onClick={handleInitialize}
          disabled={transitioning}
          className='rounded-xl bg-foreground px-10 py-4 text-sm font-medium tracking-widest text-background transition-all duration-200 hover:bg-foreground/80 disabled:opacity-50'
        >
          {transitioning ? 'INITIALIZING...' : 'INITIALIZE INTERFACE'}
        </button>
      </div>
    </section>
  )
}
