import { useQuery } from '@tanstack/react-query'
import { api } from '@/api/client'
import type { User } from '@/api/types'
import { useHasRole } from '@/hooks/use-role'
import { Header } from '@/components/layout/header'
import { Main } from '@/components/layout/main'
import { ProfileDropdown } from '@/components/profile-dropdown'
import { Search } from '@/components/search'
import { ThemeSwitch } from '@/components/theme-switch'
import { columns } from './components/users-columns'
import { UsersDialogs } from './components/users-dialogs'
import { UsersPrimaryButtons } from './components/users-primary-buttons'
import { UsersTable } from './components/users-table'
import UsersProvider from './context/users-context'

export default function Users() {
  const isAdmin = useHasRole('admin')
  const users = useQuery({
    queryKey: ['users'],
    queryFn: async () => (await api.get<User[]>('/users')).data,
    enabled: isAdmin,
  })

  return (
    <UsersProvider>
      <Header fixed>
        <Search />
        <div className='ml-auto flex items-center space-x-4'>
          <ThemeSwitch />
          <ProfileDropdown />
        </div>
      </Header>

      <Main>
        <div className='mb-2 flex flex-wrap items-center justify-between space-y-2'>
          <div>
            <h2 className='text-2xl font-light tracking-tight'>Users</h2>
            <p className='text-muted-foreground'>
              Local accounts of this installation and their roles.
            </p>
          </div>
          {isAdmin && <UsersPrimaryButtons />}
        </div>
        <div className='-mx-4 flex-1 overflow-auto px-4 py-1 lg:flex-row lg:space-x-12 lg:space-y-0'>
          {!isAdmin && (
            <p className='text-sm text-muted-foreground'>
              Only administrators manage users.
            </p>
          )}
          {isAdmin && users.isError && (
            <p className='text-sm text-destructive'>
              The users could not be loaded.
            </p>
          )}
          {isAdmin && users.data && (
            <UsersTable data={users.data} columns={columns} />
          )}
        </div>
      </Main>

      <UsersDialogs />
    </UsersProvider>
  )
}
