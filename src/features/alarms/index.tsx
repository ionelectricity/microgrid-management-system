import { Header } from '@/components/layout/header'
import { Main } from '@/components/layout/main'
import { ProfileDropdown } from '@/components/profile-dropdown'
import { Search } from '@/components/search'
import { ThemeSwitch } from '@/components/theme-switch'
import { AlarmsDialogs } from './components/alarms-dialogs'
import { AlarmsPrimaryButtons } from './components/alarms-primary-buttons'
import { columns } from './components/columns'
import { DataTable } from './components/data-table'
import AlarmsProvider from './context/alarms-context'
import { alarms } from './data/alarms'

export default function Alarms() {
  return (
    <AlarmsProvider>
      <Header fixed>
        <Search />
        <div className='ml-auto flex items-center space-x-4'>
          <ThemeSwitch />
          <ProfileDropdown />
        </div>
      </Header>

      <Main>
        <div className='mb-2 flex flex-wrap items-center justify-between gap-x-4 space-y-2'>
          <div>
            <h2 className='text-2xl font-light tracking-tight'>Alarms</h2>
            <p className='text-muted-foreground'>
              Recent alarms triggered by the Digital Current EMS.
            </p>
          </div>
          <AlarmsPrimaryButtons />
        </div>
        <div className='-mx-4 flex-1 overflow-auto px-4 py-1 lg:flex-row lg:space-x-12 lg:space-y-0'>
          <DataTable data={alarms} columns={columns} />
        </div>
      </Main>

      <AlarmsDialogs />
    </AlarmsProvider>
  )
}
