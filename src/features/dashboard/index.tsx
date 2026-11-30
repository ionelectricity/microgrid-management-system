import { historyCsvUrl } from '@/api/client'
import { useLive } from '@/api/live'
import { useEnv } from '@/api/queries'
import { Button } from '@/components/ui/button'
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from '@/components/ui/card'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { Header } from '@/components/layout/header'
import { Main } from '@/components/layout/main'
import { TopNav } from '@/components/layout/top-nav'
import { ProfileDropdown } from '@/components/profile-dropdown'
import { Search } from '@/components/search'
import { ThemeSwitch } from '@/components/theme-switch'
import { Overview } from './components/overview'
import { RecentAlarms } from './components/recent-sales'
import { ZoneCard } from './components/zone-card'

export default function Dashboard() {
  const env = useEnv()
  const alarmCount = useLive((s) => s.alarms.length)
  const zones = env.data?.zones ?? []
  const temperatures = zones.flatMap((z) =>
    z.keys.temperature ? [{ key: z.keys.temperature, name: z.name }] : []
  )
  const exportKeys = zones.flatMap((z) =>
    Object.values(z.keys).filter((k): k is string => !!k)
  )

  return (
    <>
      {/* ===== Top Heading ===== */}
      <Header>
        <TopNav links={topNav} />
        <div className='ml-auto flex items-center space-x-4'>
          <Search />
          <ThemeSwitch />
          <ProfileDropdown />
        </div>
      </Header>

      {/* ===== Main ===== */}
      <Main>
        <div className='mb-2 flex items-center justify-between space-y-2'>
          <h1 className='text-2xl font-light tracking-tight'>Dashboard</h1>
          <div className='flex items-center space-x-2'>
            {exportKeys.length > 0 && (
              <Button asChild>
                <a href={historyCsvUrl(exportKeys, '-24h')} download>
                  Export 24 h (CSV)
                </a>
              </Button>
            )}
          </div>
        </div>
        <Tabs
          orientation='vertical'
          defaultValue='overview'
          className='space-y-4'
        >
          <div className='w-full overflow-x-auto pb-2'>
            <TabsList>
              <TabsTrigger value='overview'>Environment</TabsTrigger>
              <TabsTrigger value='analytics' disabled>
                Power
              </TabsTrigger>
              <TabsTrigger value='reports' disabled>
                Security
              </TabsTrigger>
              <TabsTrigger value='notifications' disabled>
                IO
              </TabsTrigger>
            </TabsList>
          </div>
          <TabsContent value='overview' className='space-y-4'>
            {env.isError && (
              <p className='text-sm text-destructive'>
                The zones could not be loaded from the backend.
              </p>
            )}
            {env.isSuccess && zones.length === 0 && (
              <p className='text-sm text-muted-foreground'>
                No zones are configured. Add them under envmon.zones in the
                backend&apos;s config.yaml.
              </p>
            )}
            <div className='grid gap-4 sm:grid-cols-2 lg:grid-cols-4'>
              {zones.map((z) => (
                <ZoneCard key={z.id} zone={z} limits={env.data?.limits ?? {}} />
              ))}
            </div>
            <div className='grid grid-cols-1 gap-4 lg:grid-cols-7'>
              <Card className='col-span-1 lg:col-span-4'>
                <CardHeader>
                  <CardTitle>Temperature, last 24 hours</CardTitle>
                </CardHeader>
                <CardContent className='pl-2'>
                  <Overview points={temperatures} unit='°C' />
                </CardContent>
              </Card>
              <Card className='col-span-1 lg:col-span-3'>
                <CardHeader>
                  <CardTitle>Alarms</CardTitle>
                  <CardDescription>
                    {alarmCount === 1
                      ? '1 alarm in the list.'
                      : `${alarmCount} alarms in the list.`}
                  </CardDescription>
                </CardHeader>
                <CardContent>
                  <RecentAlarms />
                </CardContent>
              </Card>
            </div>
          </TabsContent>
        </Tabs>
      </Main>
    </>
  )
}

const topNav = [
  {
    title: 'Main',
    href: 'dashboard/overview',
    isActive: true,
    disabled: false,
  },
  {
    title: 'Office',
    href: 'dashboard/customers',
    isActive: false,
    disabled: true,
  },
  {
    title: 'Network',
    href: 'dashboard/products',
    isActive: false,
    disabled: true,
  },
  {
    title: 'Notifications',
    href: 'dashboard/settings',
    isActive: false,
    disabled: true,
  },
]
