import { useEffect, useState, useCallback } from 'react'

const LETTERS = ['D', 'i', 'g', 'i', 't', 'a', 'l', ' ', 'C', 'u', 'r', 'r', 'e', 'n', 't']

const LETTER_IN_STAGGER = 50
const LETTER_IN_DUR = 600
const HOLD_DURATION = 400
const LETTERS_IN_TOTAL =
  LETTER_IN_STAGGER * (LETTERS.length - 1) + LETTER_IN_DUR + HOLD_DURATION

const LETTER_OUT_STAGGER = 30
const LETTER_OUT_DUR = 400

const CURTAIN_DELAY = LETTERS_IN_TOTAL + 100
const CURTAIN_DURATION = 1300
const ANIM_TOTAL = CURTAIN_DELAY + LETTER_OUT_STAGGER * (LETTERS.length - 1) + LETTER_OUT_DUR + 1400

// Exported: moment the curtain finishes retracting
export const INTRO_DURATION_MS = CURTAIN_DELAY + CURTAIN_DURATION
// Exported: ms before curtain fully done to start hero animations
export const HERO_REVEAL_MS = CURTAIN_DELAY + CURTAIN_DURATION - 150

type Phase = 'idle' | 'in' | 'out' | 'done'

export function IntroAnimation({ onDone }: { onDone: () => void }) {
  const [phase, setPhase] = useState<Phase>('idle')
  const [curtainUp, setCurtainUp] = useState(false)

  const stableOnDone = useCallback(onDone, [onDone])

  useEffect(() => {
    const t0 = setTimeout(() => setPhase('in'), 80)
    const t1 = setTimeout(() => setPhase('out'), LETTERS_IN_TOTAL)
    const t2 = setTimeout(() => setCurtainUp(true), CURTAIN_DELAY)
    const t3 = setTimeout(() => stableOnDone(), HERO_REVEAL_MS)
    const t4 = setTimeout(() => setPhase('done'), ANIM_TOTAL)

    return () => {
      clearTimeout(t0)
      clearTimeout(t1)
      clearTimeout(t2)
      clearTimeout(t3)
      clearTimeout(t4)
    }
  }, [stableOnDone])

  if (phase === 'done') return null

  return (
    <div
      className='fixed inset-0 z-[100] pointer-events-none'
      aria-hidden='true'
    >
      {/* Gradient curtain — retracts upward */}
      <div
        className='absolute inset-x-0 top-0'
        style={{
          bottom: curtainUp ? '100%' : '0%',
          transition: curtainUp
            ? 'bottom 1.3s cubic-bezier(0.76, 0, 0.24, 1)'
            : 'none',
          background: 'hsl(var(--background))',
        }}
      />

      {/* Digital Current letters */}
      <div className='absolute inset-0 flex items-center justify-center'>
        <div className='flex' style={{ gap: '0.06em' }}>
          {LETTERS.map((letter, i) => {
            const inDelay = i * LETTER_IN_STAGGER
            const outDelay = i * LETTER_OUT_STAGGER

            const isIdle = phase === 'idle'
            const isIn = phase === 'in'
            const isOut = phase === 'out'

            const opacity = isIdle ? 0 : isIn ? 1 : 0
            const blur = isIdle ? 36 : isIn ? 0 : 24
            const translateY = isIdle ? 48 : isIn ? 0 : -20

            const transition = isOut
              ? `opacity ${LETTER_OUT_DUR}ms cubic-bezier(0.4,0,1,1) ${outDelay}ms,
                 filter  ${LETTER_OUT_DUR}ms cubic-bezier(0.4,0,1,1) ${outDelay}ms,
                 transform ${LETTER_OUT_DUR}ms cubic-bezier(0.4,0,1,1) ${outDelay}ms`
              : isIn
                ? `opacity ${LETTER_IN_DUR}ms cubic-bezier(0.16,1,0.3,1) ${inDelay}ms,
                 filter  ${LETTER_IN_DUR}ms cubic-bezier(0.16,1,0.3,1) ${inDelay}ms,
                 transform ${LETTER_IN_DUR}ms cubic-bezier(0.16,1,0.3,1) ${inDelay}ms`
                : 'none'

            if (letter === ' ') {
              return <span key={i} style={{ width: '0.3em' }} />
            }

            return (
              <span
                key={i}
                className='font-ibm-plex font-bold leading-none select-none'
                style={{
                  fontSize: `calc((100vw - 64px) / ${LETTERS.length * 0.75})`,
                  letterSpacing: '0.05em',
                  color: 'hsl(var(--foreground))',
                  opacity,
                  filter: `blur(${blur}px)`,
                  transform: `translateY(${translateY}px)`,
                  transition,
                  willChange: 'opacity, filter, transform',
                }}
              >
                {letter}
              </span>
            )
          })}
        </div>
      </div>
    </div>
  )
}
