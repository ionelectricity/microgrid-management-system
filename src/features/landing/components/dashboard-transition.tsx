import { useState, useCallback } from 'react'
import { useNavigate } from '@tanstack/react-router'

/**
 * Dashboard transition component — renders a stylized preview
 * of the dashboard that triggers a cinematic zoom/blur transition
 * into the real authenticated dashboard on click.
 */
export function DashboardTransition() {
  const navigate = useNavigate()
  const [transitioning, setTransitioning] = useState(false)

  const handleInitialize = useCallback(() => {
    setTransitioning(true)

    // After the transition animation completes, navigate to the dashboard
    setTimeout(() => {
      navigate({ to: '/dashboard' as string })
    }, 900)
  }, [navigate])

  return (
    <section
      id='interface'
      className='relative py-32 px-6 md:px-12 lg:px-20 border-t border-border/30 overflow-hidden'
    >
      {/* Background glow */}
      <div
        className='absolute inset-0 pointer-events-none'
        style={{
          background:
            'radial-gradient(ellipse 80% 50% at 50% 100%, hsl(var(--primary) / 0.05), transparent 70%)',
        }}
      />

      <div className='relative z-10 max-w-4xl mx-auto text-center'>
        <h2 className='text-4xl md:text-5xl lg:text-6xl font-light tracking-tight leading-[1.05] mb-6'>
          Access the monitoring
          <br />
          interface.
        </h2>
        <p className='text-sm text-foreground/45 leading-relaxed mb-10 max-w-lg mx-auto'>
          The DC EMS interface provides rack-level environmental visibility
          across all monitored zones. Temperature, humidity, power, and access
          data — consolidated into a single operational view.
        </p>

        {/* Dashboard preview card */}
        <div
          className='relative rounded-2xl border border-border/30 overflow-hidden mb-10 mx-auto max-w-3xl group cursor-pointer'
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
          <div className='flex items-center px-4 py-3 border-b border-border/30 bg-card/80'>
            <div className='flex gap-1.5'>
              <span className='w-2.5 h-2.5 rounded-full bg-red-400/60' />
              <span className='w-2.5 h-2.5 rounded-full bg-yellow-400/60' />
              <span className='w-2.5 h-2.5 rounded-full bg-green-400/60' />
            </div>
            <span className='mx-auto text-[10px] tracking-[0.18em] text-foreground/28 font-mono'>
              dc-ems / dashboard — main
            </span>
            <div className='flex items-center gap-2'>
              <span className='relative inline-flex w-[7px] h-[7px]'>
                <span className='absolute inset-0 rounded-full bg-emerald-500 opacity-40 animate-ping' />
                <span className='rounded-full w-full h-full bg-emerald-500' />
              </span>
              <span className='text-[8px] text-emerald-600/80 tracking-[0.16em] font-mono'>
                ALL SENSORS NOMINAL
              </span>
            </div>
          </div>

          {/* Mock dashboard content */}
          <div className='p-6'>
            <div className='grid grid-cols-4 gap-3 mb-4'>
              {[
                { label: 'Cold Aisle', value: '22.4°C', sub: 'Nominal' },
                { label: 'Hot Aisle', value: '28.1°C', sub: 'Nominal' },
                { label: 'Humidity', value: '48% RH', sub: 'In range' },
                { label: 'Diff. Pressure', value: '0.045"', sub: 'Nominal' },
              ].map((m) => (
                <div
                  key={m.label}
                  className='rounded-xl border border-border/20 p-3 bg-background/50'
                >
                  <div className='text-[8px] tracking-widest text-foreground/30 uppercase mb-1 font-mono'>
                    {m.label}
                  </div>
                  <div className='text-lg font-light text-foreground/80 font-mono mb-0.5'>
                    {m.value}
                  </div>
                  <div className='text-[8px] text-emerald-600/60 font-mono'>
                    {m.sub}
                  </div>
                </div>
              ))}
            </div>

            {/* Mock chart area */}
            <div className='rounded-xl border border-border/20 p-4 bg-background/50 h-32 flex items-end gap-1'>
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
          <div className='absolute inset-0 bg-foreground/[0.02] opacity-0 group-hover:opacity-100 transition-opacity duration-300 flex items-center justify-center'>
            <div className='px-8 py-3 rounded-xl bg-foreground/90 text-background text-sm tracking-widest font-medium'>
              INITIALIZE INTERFACE
            </div>
          </div>
        </div>

        {/* CTA button */}
        <button
          onClick={handleInitialize}
          disabled={transitioning}
          className='px-10 py-4 bg-foreground text-background text-sm rounded-xl hover:bg-foreground/80 transition-all duration-200 tracking-widest font-medium disabled:opacity-50'
        >
          {transitioning ? 'INITIALIZING...' : 'INITIALIZE INTERFACE'}
        </button>
      </div>
    </section>
  )
}
