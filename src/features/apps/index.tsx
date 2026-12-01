import { useState } from 'react'
import { formatDistanceToNow } from 'date-fns'
import {
  IconAdjustmentsHorizontal,
  IconSortAscendingLetters,
  IconSortDescendingLetters,
} from '@tabler/icons-react'
import { useLive } from '@/api/live'
import type { DeviceHealth } from '@/api/types'
import { Badge } from '@/components/ui/badge'
import { Input } from '@/components/ui/input'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Separator } from '@/components/ui/separator'
import { Header } from '@/components/layout/header'
import { Main } from '@/components/layout/main'
import { ProfileDropdown } from '@/components/profile-dropdown'
import { Search } from '@/components/search'
import { ThemeSwitch } from '@/components/theme-switch'

const filterText = new Map<string, string>([
  ['all', 'All devices'],
  ['ok', 'Communicating'],
  ['problem', 'With problems'],
])

const driverText: Record<string, string> = {
  ionlan: 'iON Smart Relay (REST)',
  modbus: 'Modbus',
  simulator: 'Simulator',
  snmp: 'SNMP',
  sunspec: 'SunSpec (Modbus)',
  evcc: 'evcc (REST)',
}

const statusText: Record<DeviceHealth['status'], string> = {
  ok: 'Communicating',
  degraded: 'Poll failed',
  down: 'Not communicating',
  connecting: 'Connecting',
  disabled: 'Disabled',
}

function StatusBadge({ status }: { status: DeviceHealth['status'] }) {
  const variant =
    status === 'ok'
      ? 'default'
      : status === 'down' || status === 'degraded'
        ? 'destructive'
        : 'outline'
  return <Badge variant={variant}>{statusText[status]}</Badge>
}

export default function Apps() {
  const devices = useLive((s) => s.devices)
  const [sort, setSort] = useState('ascending')
  const [filter, setFilter] = useState('all')
  const [searchTerm, setSearchTerm] = useState('')

  const shown = [...devices]
    .sort((a, b) =>
      sort === 'ascending'
        ? a.name.localeCompare(b.name)
        : b.name.localeCompare(a.name)
    )
    .filter((d) =>
      filter === 'ok'
        ? d.status === 'ok'
        : filter === 'problem'
          ? d.status !== 'ok' && d.status !== 'disabled'
          : true
    )
    .filter((d) =>
      `${d.name} ${d.id}`.toLowerCase().includes(searchTerm.toLowerCase())
    )

  return (
    <>
      {/* ===== Top Heading ===== */}
      <Header>
        <Search />
        <div className='ml-auto flex items-center gap-4'>
          <ThemeSwitch />
          <ProfileDropdown />
        </div>
      </Header>

      {/* ===== Content ===== */}
      <Main fixed>
        <div>
          <h1 className='text-2xl font-light tracking-tight'>Devices</h1>
          <p className='text-muted-foreground'>
            The devices in the backend&apos;s configuration and how each one
            communicates.
          </p>
        </div>
        <div className='my-4 flex items-end justify-between sm:my-0 sm:items-center'>
          <div className='flex flex-col gap-4 sm:my-4 sm:flex-row'>
            <Input
              placeholder='Filter devices...'
              className='h-9 w-40 lg:w-[250px]'
              value={searchTerm}
              onChange={(e) => setSearchTerm(e.target.value)}
            />
            <Select value={filter} onValueChange={setFilter}>
              <SelectTrigger className='w-44'>
                <SelectValue>{filterText.get(filter)}</SelectValue>
              </SelectTrigger>
              <SelectContent>
                <SelectItem value='all'>All devices</SelectItem>
                <SelectItem value='ok'>Communicating</SelectItem>
                <SelectItem value='problem'>With problems</SelectItem>
              </SelectContent>
            </Select>
          </div>

          <Select value={sort} onValueChange={setSort}>
            <SelectTrigger className='w-16' aria-label='Sort order'>
              <SelectValue>
                <IconAdjustmentsHorizontal size={18} />
              </SelectValue>
            </SelectTrigger>
            <SelectContent align='end'>
              <SelectItem value='ascending'>
                <div className='flex items-center gap-4'>
                  <IconSortAscendingLetters size={16} />
                  <span>Ascending</span>
                </div>
              </SelectItem>
              <SelectItem value='descending'>
                <div className='flex items-center gap-4'>
                  <IconSortDescendingLetters size={16} />
                  <span>Descending</span>
                </div>
              </SelectItem>
            </SelectContent>
          </Select>
        </div>
        <Separator className='shadow' />
        {devices.length === 0 && (
          <p className='pt-4 text-sm text-muted-foreground'>
            Waiting for the backend…
          </p>
        )}
        <ul className='faded-bottom no-scrollbar grid gap-4 overflow-auto pb-16 pt-4 md:grid-cols-2 lg:grid-cols-3'>
          {shown.map((d) => (
            <li key={d.id} className='rounded-lg border p-4'>
              <div className='mb-4 flex items-start justify-between gap-2'>
                <div>
                  <h2 className='font-medium'>{d.name}</h2>
                  <p className='text-xs text-muted-foreground'>
                    {d.id} · {driverText[d.driver] ?? d.driver}
                  </p>
                </div>
                <StatusBadge status={d.status} />
              </div>
              <dl className='grid grid-cols-2 gap-x-4 gap-y-1 text-sm'>
                <dt className='text-muted-foreground'>Points</dt>
                <dd className='tabular-nums'>{d.points}</dd>
                <dt className='text-muted-foreground'>Poll</dt>
                <dd className='tabular-nums'>
                  every {d.pollIntervalMs / 1000} s, {d.latencyMs.toFixed(0)} ms
                </dd>
                <dt className='text-muted-foreground'>Last answer</dt>
                <dd>
                  {d.lastSuccess
                    ? formatDistanceToNow(new Date(d.lastSuccess), {
                        addSuffix: true,
                      })
                    : 'never'}
                </dd>
              </dl>
              {d.simulated && (
                <p className='mt-3 text-xs text-sky-700 dark:text-sky-300'>
                  Simulator: its values are not measurements.
                </p>
              )}
              {d.lastError && (
                <p className='mt-3 break-words text-xs text-destructive'>
                  {d.lastError}
                </p>
              )}
            </li>
          ))}
        </ul>
      </Main>
    </>
  )
}
