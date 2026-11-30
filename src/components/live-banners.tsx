import { IconAlertTriangle, IconFlask } from '@tabler/icons-react'
import { useLive } from '@/api/live'

// LiveBanners says when the screen may not show the plant as it is: the
// live connection is down, or some values come from the simulator.
export function LiveBanners() {
  const status = useLive((s) => s.status)
  const simulated = useLive((s) =>
    s.devices.some((d) => d.simulated && d.status !== 'disabled')
  )
  return (
    <>
      {status !== 'open' && (
        <div
          role='status'
          className='flex items-center gap-2 bg-amber-100 px-4 py-1.5 text-sm text-amber-900 dark:bg-amber-950 dark:text-amber-100'
        >
          <IconAlertTriangle size={16} aria-hidden />
          {status === 'connecting'
            ? 'Connecting to the backend. Values may be out of date.'
            : 'The live connection is lost. Reconnecting; values may be out of date.'}
        </div>
      )}
      {simulated && (
        <div
          role='note'
          className='flex items-center gap-2 bg-sky-100 px-4 py-1.5 text-sm text-sky-900 dark:bg-sky-950 dark:text-sky-100'
        >
          <IconFlask size={16} aria-hidden />
          Simulated data: some devices are simulators, not hardware.
        </div>
      )}
    </>
  )
}
