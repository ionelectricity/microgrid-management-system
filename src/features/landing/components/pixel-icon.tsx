import { useEffect, useRef } from 'react'

// Each icon is a 12×12 pixel grid animated at 60fps with RAF
// Re-themed for Digital Current EMS: sensors, protocols, compliance, telemetry, deployment

type IconType =
  | 'sensors'
  | 'protocols'
  | 'compliance'
  | 'telemetry'
  | 'deployment'

interface PixelIconProps {
  type: IconType
  size?: number
}

// ── Sensors icon: pulsing temperature wave ───────────────────────────────────
function drawSensors(
  ctx: CanvasRenderingContext2D,
  W: number,
  t: number
) {
  const ps = Math.floor(W / 12)
  const cx = W / 2

  // Thermometer body
  for (let r = 1; r < 9; r++) {
    const alpha = 0.3 + 0.4 * Math.sin(t * 0.003 + r * 0.4)
    ctx.fillStyle = `rgba(0,0,0,${alpha})`
    ctx.fillRect(cx - ps, r * ps, ps * 2, ps - 1)
  }

  // Bulb at bottom
  const bulbPulse = 0.5 + 0.5 * Math.sin(t * 0.004)
  ctx.fillStyle = `rgba(0,0,0,${bulbPulse})`
  ctx.beginPath()
  ctx.arc(cx, 9 * ps + ps / 2, ps * 1.5, 0, Math.PI * 2)
  ctx.fill()

  // Wave lines on the right
  for (let i = 0; i < 3; i++) {
    const waveAlpha = 0.15 + 0.3 * Math.sin(t * 0.003 + i * 1.2)
    ctx.fillStyle = `rgba(0,0,0,${waveAlpha})`
    const wy = (3 + i * 2) * ps
    const wx = cx + ps * 2 + i * ps
    ctx.fillRect(wx, wy, ps * 0.6, ps * 0.6)
    ctx.fillRect(wx + ps, wy - ps * 0.5, ps * 0.6, ps * 0.6)
    ctx.fillRect(wx + ps, wy + ps * 0.5, ps * 0.6, ps * 0.6)
  }
}

// ── Protocols icon: network nodes ────────────────────────────────────────────
function drawProtocols(
  ctx: CanvasRenderingContext2D,
  W: number,
  t: number
) {
  const cx = W / 2,
    cy = W / 2
  const r = W * 0.36
  const ps = W / 12

  // Central node — pulsing
  const pulse = 0.6 + 0.4 * Math.sin(t * 0.003)
  ctx.fillStyle = `rgba(0,0,0,${pulse})`
  const cs = ps * 1.4
  ctx.fillRect(cx - cs / 2, cy - cs / 2, cs, cs)

  // 6 orbiting protocol nodes
  const nodeCount = 6
  for (let i = 0; i < nodeCount; i++) {
    const angle = (i / nodeCount) * Math.PI * 2 + t * 0.0015
    const nx = cx + Math.cos(angle) * r
    const ny = cy + Math.sin(angle) * r
    const opacity =
      0.3 + 0.5 * ((Math.sin(angle * 2 + t * 0.002) + 1) / 2)
    ctx.fillStyle = `rgba(0,0,0,${opacity})`
    ctx.fillRect(
      Math.round(nx / ps) * ps - ps / 2,
      Math.round(ny / ps) * ps - ps / 2,
      ps,
      ps
    )

    // Connector line (pixelated)
    const steps = 5
    for (let s = 1; s < steps; s++) {
      const lx = cx + (nx - cx) * (s / steps)
      const ly = cy + (ny - cy) * (s / steps)
      const lo = (0.06 + 0.1 * (s / steps)) * pulse
      ctx.fillStyle = `rgba(0,0,0,${lo})`
      ctx.fillRect(
        Math.round(lx / ps) * ps,
        Math.round(ly / ps) * ps,
        ps * 0.7,
        ps * 0.7
      )
    }
  }
}

// ── Compliance icon: shield with check ───────────────────────────────────────
function drawCompliance(
  ctx: CanvasRenderingContext2D,
  W: number,
  t: number
) {
  const ps = Math.floor(W / 12)

  // Shield shape
  const shield = [
    [0, 0, 1, 1, 1, 1, 1, 1, 0, 0],
    [0, 1, 1, 1, 1, 1, 1, 1, 1, 0],
    [1, 1, 1, 1, 1, 1, 1, 1, 1, 1],
    [1, 1, 1, 1, 1, 1, 1, 1, 1, 1],
    [1, 1, 1, 1, 1, 1, 1, 1, 1, 1],
    [1, 1, 1, 1, 1, 1, 1, 1, 1, 1],
    [0, 1, 1, 1, 1, 1, 1, 1, 1, 0],
    [0, 0, 1, 1, 1, 1, 1, 1, 0, 0],
    [0, 0, 0, 1, 1, 1, 1, 0, 0, 0],
    [0, 0, 0, 0, 1, 1, 0, 0, 0, 0],
  ]

  const rows = shield.length
  const cols = shield[0].length
  const offX = Math.floor((W - cols * ps) / 2)
  const offY = Math.floor((W - rows * ps) / 2)

  const wave = Math.sin(t * 0.002)

  shield.forEach((row, r) => {
    row.forEach((cell, c) => {
      if (!cell) return
      const dist = Math.sqrt(
        Math.pow(c - cols / 2, 2) + Math.pow(r - rows / 2, 2)
      )
      const alpha = 0.2 + 0.6 * (1 - dist / 7) + wave * 0.1
      ctx.fillStyle = `rgba(0,0,0,${Math.max(0.1, alpha)})`
      ctx.fillRect(offX + c * ps, offY + r * ps, ps - 1, ps - 1)
    })
  })
}

// ── Telemetry icon: pulse line ───────────────────────────────────────────────
function drawTelemetry(
  ctx: CanvasRenderingContext2D,
  W: number,
  t: number
) {
  const ps = Math.floor(W / 12)
  const cy = W / 2

  // EKG-style pulse line
  const points = 12
  for (let i = 0; i < points; i++) {
    const x = i * ps
    let y = cy

    // Create pulse shape
    const phase = (i + t * 0.003) % points
    if (phase > 3 && phase < 5) {
      y = cy - ps * 3 * Math.sin((phase - 3) * Math.PI)
    } else if (phase > 5 && phase < 6) {
      y = cy + ps * 1.5 * Math.sin((phase - 5) * Math.PI)
    }

    const alpha = 0.3 + 0.5 * (1 - Math.abs(i - points / 2) / (points / 2))
    ctx.fillStyle = `rgba(0,0,0,${alpha})`
    ctx.fillRect(x, Math.round(y / ps) * ps, ps - 1, ps - 1)

    // Trailing glow
    if (i > 0) {
      const prevX = (i - 1) * ps
      ctx.fillStyle = `rgba(0,0,0,${alpha * 0.3})`
      ctx.fillRect(prevX + ps / 2, Math.round(y / ps) * ps, ps / 2, ps * 0.5)
    }
  }
}

// ── Deployment icon: server rack bars ────────────────────────────────────────
function drawDeployment(
  ctx: CanvasRenderingContext2D,
  W: number,
  t: number
) {
  const ps = Math.floor(W / 12)
  const bars = 4
  const bw = ps * 8
  const offX = Math.floor((W - bw) / 2)

  for (let i = 0; i < bars; i++) {
    const y = (2 + i * 2.5) * ps
    const bh = ps * 1.5

    // Bar body
    const alpha = 0.2 + 0.5 * Math.sin(t * 0.002 + i * 0.8)
    ctx.fillStyle = `rgba(0,0,0,${alpha})`
    ctx.fillRect(offX, y, bw, bh)

    // LED dots
    const ledAlpha = 0.4 + 0.6 * Math.sin(t * 0.004 + i * 1.5)
    ctx.fillStyle = `rgba(0,0,0,${ledAlpha})`
    ctx.fillRect(offX + ps * 0.5, y + bh / 2 - ps * 0.3, ps * 0.6, ps * 0.6)
    ctx.fillRect(offX + ps * 1.5, y + bh / 2 - ps * 0.3, ps * 0.6, ps * 0.6)
  }
}

// ── Canvas wrapper ────────────────────────────────────────────────────────────
export function PixelIcon({ type, size = 40 }: PixelIconProps) {
  const canvasRef = useRef<HTMLCanvasElement>(null)
  const rafRef = useRef<number>(0)

  useEffect(() => {
    const canvas = canvasRef.current
    if (!canvas) return
    const ctx = canvas.getContext('2d')!

    const draw = (t: number) => {
      const dpr = window.devicePixelRatio || 1
      canvas.width = size * dpr
      canvas.height = size * dpr
      ctx.scale(dpr, dpr)
      ctx.clearRect(0, 0, size, size)

      // Disable anti-aliasing for crisp pixels
      ctx.imageSmoothingEnabled = false

      switch (type) {
        case 'sensors':
          drawSensors(ctx, size, t)
          break
        case 'protocols':
          drawProtocols(ctx, size, t)
          break
        case 'compliance':
          drawCompliance(ctx, size, t)
          break
        case 'telemetry':
          drawTelemetry(ctx, size, t)
          break
        case 'deployment':
          drawDeployment(ctx, size, t)
          break
      }

      rafRef.current = requestAnimationFrame(draw)
    }

    rafRef.current = requestAnimationFrame(draw)
    return () => cancelAnimationFrame(rafRef.current)
  }, [type, size])

  return (
    <canvas
      ref={canvasRef}
      style={{
        width: size,
        height: size,
        imageRendering: 'pixelated',
        display: 'block',
        flexShrink: 0,
      }}
    />
  )
}
