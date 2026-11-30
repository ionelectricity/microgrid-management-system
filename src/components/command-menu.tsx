import React from 'react'
import { useNavigate } from '@tanstack/react-router'
import {
  IconAlertTriangle,
  IconArrowRightDashed,
  IconCpu,
  IconDeviceLaptop,
  IconMap2,
  IconMoon,
  IconSun,
} from '@tabler/icons-react'
import { useLive } from '@/api/live'
import { useFloorPlans } from '@/api/queries'
import { useSearch } from '@/context/search-context'
import { useTheme } from '@/context/theme-context'
import {
  CommandDialog,
  CommandEmpty,
  CommandGroup,
  CommandInput,
  CommandItem,
  CommandList,
  CommandSeparator,
} from '@/components/ui/command'
import { sidebarData } from './layout/data/sidebar-data'
import { ScrollArea } from './ui/scroll-area'

export function CommandMenu() {
  const navigate = useNavigate()
  const { setTheme } = useTheme()
  const { open, setOpen } = useSearch()
  // The search bar finds pages, devices by name, id, location or driver,
  // the open alarms and the floor plans.
  const devices = useLive((s) => s.devices)
  const alarms = useLive((s) => s.alarms).filter((a) => a.state !== 'closed')
  const plans = useFloorPlans().data ?? []

  const runCommand = React.useCallback(
    (command: () => unknown) => {
      setOpen(false)
      command()
    },
    [setOpen]
  )

  return (
    <CommandDialog modal open={open} onOpenChange={setOpen}>
      <CommandInput placeholder='Type a command or search...' />
      <CommandList>
        <ScrollArea type='hover' className='h-72 pr-1'>
          <CommandEmpty>No results found.</CommandEmpty>
          {sidebarData.navGroups.map((group) => (
            <CommandGroup key={group.title} heading={group.title}>
              {group.items.map((navItem, i) => {
                if (navItem.url)
                  return (
                    <CommandItem
                      key={`${navItem.url}-${i}`}
                      value={navItem.title}
                      onSelect={() => {
                        runCommand(() => navigate({ to: navItem.url }))
                      }}
                    >
                      <div className='mr-2 flex h-4 w-4 items-center justify-center'>
                        <IconArrowRightDashed className='size-2 text-muted-foreground/80' />
                      </div>
                      {navItem.title}
                    </CommandItem>
                  )

                return navItem.items?.map((subItem, i) => (
                  <CommandItem
                    key={`${subItem.url}-${i}`}
                    value={subItem.title}
                    onSelect={() => {
                      runCommand(() => navigate({ to: subItem.url }))
                    }}
                  >
                    <div className='mr-2 flex h-4 w-4 items-center justify-center'>
                      <IconArrowRightDashed className='size-2 text-muted-foreground/80' />
                    </div>
                    {subItem.title}
                  </CommandItem>
                ))
              })}
            </CommandGroup>
          ))}
          {devices.length > 0 && (
            <CommandGroup heading='Devices'>
              {devices.map((d) => (
                <CommandItem
                  key={d.id}
                  value={`device ${d.name} ${d.id} ${d.location ?? ''} ${d.driver} ${d.category ?? ''}`}
                  onSelect={() => runCommand(() => navigate({ to: '/apps' }))}
                >
                  <IconCpu className='text-muted-foreground' />
                  <span>{d.name}</span>
                  <span className='ml-auto text-xs text-muted-foreground'>
                    {[d.location, d.status].filter(Boolean).join(' · ')}
                  </span>
                </CommandItem>
              ))}
            </CommandGroup>
          )}
          {alarms.length > 0 && (
            <CommandGroup heading='Open alarms'>
              {alarms.map((a) => (
                <CommandItem
                  key={a.key}
                  value={`alarm ${a.name} ${a.point} ${a.severity}`}
                  onSelect={() => runCommand(() => navigate({ to: '/alarms' }))}
                >
                  <IconAlertTriangle
                    className={
                      a.severity === 'critical'
                        ? 'text-red-600'
                        : 'text-amber-600'
                    }
                  />
                  <span>{a.name}</span>
                </CommandItem>
              ))}
            </CommandGroup>
          )}
          {plans.length > 0 && (
            <CommandGroup heading='Floor plans'>
              {plans.map((p) => (
                <CommandItem
                  key={p.id}
                  value={`floor plan ${p.name} ${p.markers.map((m) => m.label ?? '').join(' ')}`}
                  onSelect={() =>
                    runCommand(() => navigate({ to: '/floorplans' }))
                  }
                >
                  <IconMap2 className='text-muted-foreground' />
                  <span>{p.name}</span>
                </CommandItem>
              ))}
            </CommandGroup>
          )}
          <CommandSeparator />
          <CommandGroup heading='Theme'>
            <CommandItem onSelect={() => runCommand(() => setTheme('light'))}>
              <IconSun /> <span>Light</span>
            </CommandItem>
            <CommandItem onSelect={() => runCommand(() => setTheme('dark'))}>
              <IconMoon className='scale-90' />
              <span>Dark</span>
            </CommandItem>
            <CommandItem onSelect={() => runCommand(() => setTheme('system'))}>
              <IconDeviceLaptop />
              <span>System</span>
            </CommandItem>
          </CommandGroup>
        </ScrollArea>
      </CommandList>
    </CommandDialog>
  )
}
