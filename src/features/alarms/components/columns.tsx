import { formatDistanceToNow } from 'date-fns'
import { ColumnDef } from '@tanstack/react-table'
import type { Alarm } from '@/api/types'
import { Badge } from '@/components/ui/badge'
import { severities, states } from '../data/data'
import { DataTableColumnHeader } from './data-table-column-header'
import { DataTableRowActions } from './data-table-row-actions'

function makeColumns(withActions: boolean): ColumnDef<Alarm>[] {
  const cols: ColumnDef<Alarm>[] = [
    {
      accessorKey: 'severity',
      header: ({ column }) => (
        <DataTableColumnHeader column={column} title='Severity' />
      ),
      cell: ({ row }) => {
        const s = severities.find((x) => x.value === row.original.severity)
        return (
          <Badge
            variant={
              row.original.severity === 'critical' ? 'destructive' : 'outline'
            }
          >
            {s?.label ?? row.original.severity}
          </Badge>
        )
      },
      filterFn: (row, id, value: string[]) => value.includes(row.getValue(id)),
    },
    {
      accessorKey: 'message',
      header: ({ column }) => (
        <DataTableColumnHeader column={column} title='Alarm' />
      ),
      cell: ({ row }) => (
        <div className='max-w-[36rem] space-y-0.5'>
          <p className='font-medium'>{row.original.message}</p>
          <p className='text-xs text-muted-foreground'>{row.original.point}</p>
        </div>
      ),
    },
    {
      accessorKey: 'state',
      header: ({ column }) => (
        <DataTableColumnHeader column={column} title='State' />
      ),
      cell: ({ row }) => {
        const s = states.find((x) => x.value === row.original.state)
        if (!s) return row.original.state
        return (
          <div className='flex items-center'>
            <s.icon className='mr-2 h-4 w-4 text-muted-foreground' />
            <span>{s.label}</span>
          </div>
        )
      },
      filterFn: (row, id, value: string[]) => value.includes(row.getValue(id)),
    },
    {
      accessorKey: 'raisedAt',
      header: ({ column }) => (
        <DataTableColumnHeader column={column} title='Raised' />
      ),
      cell: ({ row }) => {
        const a = row.original
        const extra = a.ackedBy
          ? `acknowledged by ${a.ackedBy}`
          : a.shelvedBy
            ? `shelved by ${a.shelvedBy}`
            : ''
        return (
          <div className='whitespace-nowrap'>
            <time dateTime={a.raisedAt} title={a.raisedAt}>
              {formatDistanceToNow(new Date(a.raisedAt), { addSuffix: true })}
            </time>
            {extra && <p className='text-xs text-muted-foreground'>{extra}</p>}
          </div>
        )
      },
    },
  ]
  if (withActions) {
    cols.push({
      id: 'actions',
      cell: ({ row }) => <DataTableRowActions row={row} />,
    })
  }
  return cols
}

export const columns = makeColumns(true)
export const historyColumns = makeColumns(false)
