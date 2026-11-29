import { DotsHorizontalIcon } from '@radix-ui/react-icons'
import { Row } from '@tanstack/react-table'
import { api } from '@/api/client'
import type { Alarm } from '@/api/types'
import { useHasRole } from '@/hooks/use-role'
import { toast } from '@/hooks/use-toast'
import { Button } from '@/components/ui/button'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import { useAlarms } from '../context/alarms-context'

interface DataTableRowActionsProps {
  row: Row<Alarm>
}

export function DataTableRowActions({ row }: DataTableRowActionsProps) {
  const alarm = row.original
  const { setOpen, setCurrentRow } = useAlarms()
  const canAct = useHasRole('operator')
  if (!canAct) return null
  const acked = !!alarm.ackedAt
  const shelved = alarm.state === 'shelved'

  async function unshelve() {
    try {
      await api.post(`/alarms/${encodeURIComponent(alarm.key)}/unshelve`)
      toast({ title: 'Back on the list', description: alarm.name })
    } catch {
      toast({ variant: 'destructive', title: 'Could not unshelve the alarm' })
    }
  }

  return (
    <DropdownMenu modal={false}>
      <DropdownMenuTrigger asChild>
        <Button
          variant='ghost'
          className='flex h-8 w-8 p-0 data-[state=open]:bg-muted'
        >
          <DotsHorizontalIcon className='h-4 w-4' />
          <span className='sr-only'>Alarm actions</span>
        </Button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align='end' className='w-[160px]'>
        <DropdownMenuItem
          disabled={acked}
          onClick={() => {
            setCurrentRow(alarm)
            setOpen('ack')
          }}
        >
          Acknowledge
        </DropdownMenuItem>
        {shelved ? (
          <DropdownMenuItem onClick={unshelve}>Unshelve</DropdownMenuItem>
        ) : (
          <DropdownMenuItem
            onClick={() => {
              setCurrentRow(alarm)
              setOpen('shelve')
            }}
          >
            Shelve…
          </DropdownMenuItem>
        )}
      </DropdownMenuContent>
    </DropdownMenu>
  )
}
