import { useLive } from '@/api/live'
import { useAlarmHistory } from '@/api/queries'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { Header } from '@/components/layout/header'
import { Main } from '@/components/layout/main'
import { ProfileDropdown } from '@/components/profile-dropdown'
import { Search } from '@/components/search'
import { ThemeSwitch } from '@/components/theme-switch'
import { AlarmsDialogs } from './components/alarms-dialogs'
import { columns, historyColumns } from './components/columns'
import { DataTable } from './components/data-table'
import AlarmsProvider from './context/alarms-context'

function AlarmHistory() {
  const { data, isLoading, isError } = useAlarmHistory()
  if (isLoading)
    return <p className='text-sm text-muted-foreground'>Loading…</p>
  if (isError || !data)
    return (
      <p className='text-sm text-destructive'>
        The alarm history could not be loaded.
      </p>
    )
  return <DataTable data={data} columns={historyColumns} />
}

export default function Alarms() {
  const alarms = useLive((s) => s.alarms)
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
              An alarm stays on the list until it is cleared and acknowledged.
            </p>
          </div>
        </div>
        <Tabs defaultValue='list' className='space-y-4'>
          <TabsList>
            <TabsTrigger value='list'>List ({alarms.length})</TabsTrigger>
            <TabsTrigger value='history'>Last 7 days</TabsTrigger>
          </TabsList>
          <TabsContent value='list'>
            <div className='-mx-4 flex-1 overflow-auto px-4 py-1'>
              <DataTable data={alarms} columns={columns} />
            </div>
          </TabsContent>
          <TabsContent value='history'>
            <div className='-mx-4 flex-1 overflow-auto px-4 py-1'>
              <AlarmHistory />
            </div>
          </TabsContent>
        </Tabs>
      </Main>

      <AlarmsDialogs />
    </AlarmsProvider>
  )
}
