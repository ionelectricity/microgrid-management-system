import { Avatar, AvatarFallback, AvatarImage } from '@/components/ui/avatar'

export function RecentAlarms() {
  return (
    <div className='space-y-8'>
      <div className='flex items-center gap-4'>
        <Avatar className='h-9 w-9'>
          <AvatarImage src='/avatars/01.png' alt='Avatar' />
          <AvatarFallback>OM</AvatarFallback>
        </Avatar>
        <div className='flex flex-1 flex-wrap items-center justify-between'>
          <div className='space-y-1'>
            <p className='text-sm font-medium leading-none'>High Temperature</p>
            <p className='text-sm text-muted-foreground'>
              Triggered in Zone 1, Temp: 85°C
            </p>
          </div>
          <div className='font-medium'>10 min ago</div>
        </div>
      </div>
      <div className='flex items-center gap-4'>
        <Avatar className='flex h-9 w-9 items-center justify-center space-y-0 border'>
          <AvatarImage src='/avatars/02.png' alt='Avatar' />
          <AvatarFallback>JL</AvatarFallback>
        </Avatar>
        <div className='flex flex-1 flex-wrap items-center justify-between'>
          <div className='space-y-1'>
            <p className='text-sm font-medium leading-none'>Humidity Spike</p>
            <p className='text-sm text-muted-foreground'>
              Triggered in Zone 3, Humidity: 95%
            </p>
          </div>
          <div className='font-medium'>Cleared</div>
        </div>
      </div>
      <div className='flex items-center gap-4'>
        <Avatar className='h-9 w-9'>
          <AvatarImage src='/avatars/03.png' alt='Avatar' />
          <AvatarFallback>IN</AvatarFallback>
        </Avatar>
        <div className='flex flex-1 flex-wrap items-center justify-between'>
          <div className='space-y-1'>
            <p className='text-sm font-medium leading-none'>
              Air Quality Alert
            </p>
            <p className='text-sm text-muted-foreground'>
              Triggered in Zone 4, AQI: 220 (Unhealthy)
            </p>
          </div>
          <div className='font-medium'>45 min ago</div>
        </div>
      </div>

      <div className='flex items-center gap-4'>
        <Avatar className='h-9 w-9'>
          <AvatarImage src='/avatars/04.png' alt='Avatar' />
          <AvatarFallback>WK</AvatarFallback>
        </Avatar>
        <div className='flex flex-1 flex-wrap items-center justify-between'>
          <div className='space-y-1'>
            <p className='text-sm font-medium leading-none'>Power Outage</p>
            <p className='text-sm text-muted-foreground'>
              Zone 2, Duration: 30 mins
            </p>
          </div>
          <div className='font-medium'>Resolved</div>
        </div>
      </div>

      <div className='flex items-center gap-4'>
        <Avatar className='h-9 w-9'>
          <AvatarImage src='/avatars/05.png' alt='Avatar' />
          <AvatarFallback>SD</AvatarFallback>
        </Avatar>
        <div className='flex flex-1 flex-wrap items-center justify-between'>
          <div className='space-y-1'>
            <p className='text-sm font-medium leading-none'>Water Leak</p>
            <p className='text-sm text-muted-foreground'>
              Zone 5, Leak Rate: 0.5 L/min
            </p>
          </div>
          <div className='font-medium'>Cleared</div>
        </div>
      </div>
    </div>
  )
}
