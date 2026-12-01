import { create } from 'zustand'
import { isDemoMode, startDemoLive } from './demo'
import type { Alarm, DCView, DeviceHealth, PointState } from './types'

// Live data from the backend's WebSocket: a snapshot on connect, then
// deltas. The connection reconnects with back-off and gets a fresh
// snapshot each time.

type Status = 'connecting' | 'open' | 'closed'

interface LiveState {
  status: Status
  points: Record<string, PointState | undefined>
  alarms: Alarm[]
  devices: DeviceHealth[]
  // The DC microgrid view, when the backend has the dcgrid module.
  dc?: DCView
}

export const useLive = create<LiveState>()(() => ({
  status: 'closed',
  points: {},
  alarms: [],
  devices: [],
}))

export type LiveMessage =
  | {
      type: 'snapshot'
      points: PointState[]
      alarms: { alarms: Alarm[] }
      devices: DeviceHealth[]
      dc?: DCView
    }
  | { type: 'delta'; points: PointState[] }
  | { type: 'alarms'; alarms: Alarm[] }
  | { type: 'devices'; devices: DeviceHealth[] }
  | { type: 'dc'; dc: DCView }
  | { type: 'hello' | 'event' | 'pong' }

function byKey(points: PointState[]) {
  const out: Record<string, PointState> = {}
  for (const p of points) out[p.key] = p
  return out
}

function handle(msg: LiveMessage) {
  switch (msg.type) {
    case 'snapshot':
      useLive.setState({
        points: byKey(msg.points),
        alarms: msg.alarms.alarms,
        devices: msg.devices,
        dc: msg.dc,
      })
      break
    case 'dc':
      useLive.setState({ dc: msg.dc })
      break
    case 'delta':
      useLive.setState((s) => ({
        points: { ...s.points, ...byKey(msg.points) },
      }))
      break
    case 'alarms':
      useLive.setState({ alarms: msg.alarms })
      break
    case 'devices':
      useLive.setState({ devices: msg.devices })
      break
  }
}

// connectLive opens the live connection and returns a function that closes
// it. onSessionEnd runs when the server ends the session.
export function connectLive(onSessionEnd: () => void): () => void {
  if (isDemoMode()) {
    useLive.setState({ status: 'open' })
    const stop = startDemoLive((msg) => handle(msg))
    return () => {
      stop()
      useLive.setState({ status: 'closed' })
    }
  }
  let ws: WebSocket | null = null
  let stopped = false
  let attempt = 0
  let timer: ReturnType<typeof setTimeout> | undefined

  const open = () => {
    const proto = window.location.protocol === 'https:' ? 'wss:' : 'ws:'
    ws = new WebSocket(`${proto}//${window.location.host}/api/v1/ws`)
    useLive.setState({ status: 'connecting' })
    ws.onopen = () => {
      attempt = 0
      useLive.setState({ status: 'open' })
    }
    ws.onmessage = (ev: MessageEvent<string>) => {
      try {
        handle(JSON.parse(ev.data) as LiveMessage)
      } catch {
        // A malformed message is skipped; the next delta repairs the view.
      }
    }
    ws.onclose = (ev) => {
      useLive.setState({ status: 'closed' })
      if (stopped) return
      if (ev.code === 4401) {
        onSessionEnd()
        return
      }
      attempt++
      timer = setTimeout(open, Math.min(30000, 500 * 2 ** attempt))
    }
  }

  open()
  return () => {
    stopped = true
    clearTimeout(timer)
    ws?.close()
  }
}

export function usePoint(key: string | undefined) {
  return useLive((s) => (key ? s.points[key] : undefined))
}
