import { useState, useCallback } from 'react'

const NAV_LINKS = [
  { label: 'Sensors', target: 'sensors' },
  { label: 'Protocols', target: 'protocols' },
  { label: 'Compliance', target: 'compliance' },
  { label: 'Telemetry', target: 'telemetry' },
]

const NAV_STYLE = {
  backdropFilter: 'blur(16px)',
  WebkitBackdropFilter: 'blur(16px)',
  background: 'hsla(var(--background), 0.30)',
  boxShadow:
    '0 8px 32px rgba(0,0,0,0.08), 0 2px 8px rgba(0,0,0,0.06)',
} as const

function scrollTo(id: string) {
  const el = document.getElementById(id)
  if (el) el.scrollIntoView({ behavior: 'smooth', block: 'start' })
}

export function LandingNav() {
  const [open, setOpen] = useState(false)

  const close = () => setOpen(false)

  const handleNav = useCallback((target: string) => {
    scrollTo(target)
    close()
  }, [])

  return (
    <div className='fixed top-4 inset-x-0 z-50 flex justify-center px-4 pointer-events-none'>
      <div className='pointer-events-auto w-full max-w-3xl'>
        {/* Main bar */}
        <nav
          className='flex items-center justify-between px-5 py-3 rounded-2xl border border-border/40'
          style={NAV_STYLE}
        >
          <span className='font-pixel text-xs tracking-[0.25em] text-foreground/70'>
            Digital Current
          </span>

          {/* Desktop links */}
          <div className='hidden md:flex items-center gap-7'>
            {NAV_LINKS.map((l) => (
              <button
                key={l.label}
                onClick={() => scrollTo(l.target)}
                className='text-[11px] text-foreground/60 hover:text-foreground transition-colors duration-200 tracking-wide bg-transparent border-none cursor-pointer'
              >
                {l.label}
              </button>
            ))}
          </div>

          <div className='flex items-center gap-2'>
            <button
              onClick={() => scrollTo('interface')}
              className='text-[11px] px-4 py-2 rounded-xl border border-border/40 text-foreground/60 hover:text-foreground hover:border-foreground/20 hover:bg-foreground/[0.03] transition-all duration-200 tracking-wide hidden md:block bg-transparent cursor-pointer'
            >
              INITIALIZE INTERFACE
            </button>

            {/* Burger — mobile only */}
            <button
              onClick={() => setOpen((v) => !v)}
              className='md:hidden flex flex-col justify-center items-center w-8 h-8 gap-[5px] rounded-lg hover:bg-foreground/[0.04] transition-colors'
              aria-label={open ? 'Close menu' : 'Open menu'}
            >
              <span
                className='block h-px bg-foreground/60 transition-all duration-300 origin-center'
                style={{
                  width: '18px',
                  transform: open
                    ? 'translateY(6px) rotate(45deg)'
                    : 'none',
                }}
              />
              <span
                className='block h-px bg-foreground/60 transition-all duration-300'
                style={{
                  width: '18px',
                  opacity: open ? 0 : 1,
                  transform: open ? 'scaleX(0)' : 'none',
                }}
              />
              <span
                className='block h-px bg-foreground/60 transition-all duration-300 origin-center'
                style={{
                  width: '18px',
                  transform: open
                    ? 'translateY(-6px) rotate(-45deg)'
                    : 'none',
                }}
              />
            </button>
          </div>
        </nav>

        {/* Mobile dropdown */}
        <div
          className='md:hidden mt-2 overflow-hidden transition-all duration-300 ease-in-out'
          style={{
            maxHeight: open ? '320px' : '0px',
            opacity: open ? 1 : 0,
          }}
        >
          <div
            className='rounded-2xl border border-border/40 px-2 py-2 flex flex-col'
            style={NAV_STYLE}
          >
            {NAV_LINKS.map((l) => (
              <button
                key={l.label}
                onClick={() => handleNav(l.target)}
                className='px-4 py-3 text-sm text-foreground/60 hover:text-foreground hover:bg-foreground/[0.03] rounded-xl transition-colors tracking-wide text-left bg-transparent border-none cursor-pointer'
              >
                {l.label}
              </button>
            ))}
            <div className='mt-1 px-2 pb-1'>
              <button
                onClick={() => handleNav('interface')}
                className='block w-full text-center text-[11px] px-4 py-2.5 rounded-xl border border-border/40 text-foreground/60 hover:text-foreground hover:border-foreground/20 hover:bg-foreground/[0.03] transition-all duration-200 tracking-wide bg-transparent cursor-pointer'
              >
                INITIALIZE INTERFACE
              </button>
            </div>
          </div>
        </div>
      </div>
    </div>
  )
}

