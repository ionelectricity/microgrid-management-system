import { formatDistanceToNow } from 'date-fns'
import { ColumnDef } from '@tanstack/react-table'
import type { User } from '@/api/types'
import { cn } from '@/lib/utils'
import { Badge } from '@/components/ui/badge'
import { userTypes } from '../data/data'
import { DataTableColumnHeader } from './data-table-column-header'
import { DataTableRowActions } from './data-table-row-actions'

export const columns: ColumnDef<User>[] = [
  {
    accessorKey: 'username',
    header: ({ column }) => (
      <DataTableColumnHeader column={column} title='User name' />
    ),
    cell: ({ row }) => (
      <span className='font-medium'>{row.getValue('username')}</span>
    ),
    meta: {
      className: cn(
        'sticky left-0 bg-background group-hover/row:bg-muted group-data-[state=selected]/row:bg-muted md:table-cell'
      ),
    },
    enableHiding: false,
  },
  {
    accessorKey: 'displayName',
    header: ({ column }) => (
      <DataTableColumnHeader column={column} title='Name' />
    ),
    cell: ({ row }) => row.getValue('displayName') || '—',
    meta: { className: '' },
  },
  {
    accessorKey: 'email',
    header: ({ column }) => (
      <DataTableColumnHeader column={column} title='Email' />
    ),
    cell: ({ row }) => row.getValue('email') || '—',
    meta: { className: '' },
  },
  {
    accessorKey: 'role',
    header: ({ column }) => (
      <DataTableColumnHeader column={column} title='Role' />
    ),
    cell: ({ row }) => {
      const t = userTypes.find((x) => x.value === row.original.role)
      return (
        <div className='flex items-center gap-x-2'>
          {t && <t.icon size={16} className='text-muted-foreground' />}
          <span className='text-sm'>{t?.label ?? row.original.role}</span>
        </div>
      )
    },
    filterFn: (row, id, value: string[]) => value.includes(row.getValue(id)),
    meta: { className: '' },
    enableSorting: false,
  },
  {
    id: 'state',
    header: 'State',
    cell: ({ row }) => {
      const u = row.original
      if (u.disabled) return <Badge variant='destructive'>Disabled</Badge>
      if (u.mustChangePassword)
        return <Badge variant='outline'>Temporary password</Badge>
      return <Badge variant='outline'>Active</Badge>
    },
    meta: { className: '' },
  },
  {
    accessorKey: 'lastLoginAt',
    header: ({ column }) => (
      <DataTableColumnHeader column={column} title='Last login' />
    ),
    cell: ({ row }) => {
      const at = row.original.lastLoginAt
      return at
        ? formatDistanceToNow(new Date(at), { addSuffix: true })
        : 'never'
    },
    meta: { className: '' },
  },
  {
    id: 'actions',
    cell: DataTableRowActions,
    meta: { className: '' },
  },
]
