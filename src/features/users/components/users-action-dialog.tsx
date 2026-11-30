import { useState } from 'react'
import { AxiosError } from 'axios'
import { useQueryClient } from '@tanstack/react-query'
import { api } from '@/api/client'
import type { Role, User } from '@/api/types'
import { toast } from '@/hooks/use-toast'
import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Switch } from '@/components/ui/switch'
import { PasswordInput } from '@/components/password-input'
import { userTypes } from '../data/data'

interface Props {
  currentRow?: User
  open: boolean
  onOpenChange: (open: boolean) => void
}

function detail(err: unknown) {
  return err instanceof AxiosError
    ? ((err.response?.data as { detail?: string } | undefined)?.detail ??
        err.message)
    : 'The backend cannot be reached.'
}

// UsersActionDialog adds a user or edits one. A password given here is
// temporary: the user must choose their own at the next login.
export function UsersActionDialog({ currentRow, open, onOpenChange }: Props) {
  const isEdit = !!currentRow
  const queryClient = useQueryClient()
  const [username, setUsername] = useState(currentRow?.username ?? '')
  const [displayName, setDisplayName] = useState(currentRow?.displayName ?? '')
  const [email, setEmail] = useState(currentRow?.email ?? '')
  const [role, setRole] = useState<Role>(currentRow?.role ?? 'viewer')
  const [disabled, setDisabled] = useState(currentRow?.disabled ?? false)
  const [password, setPassword] = useState('')
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)

  async function submit(e: React.FormEvent) {
    e.preventDefault()
    setBusy(true)
    setError('')
    try {
      if (isEdit) {
        await api.patch(`/users/${currentRow.id}`, {
          displayName,
          email,
          role,
          disabled,
          ...(password ? { password } : {}),
        })
      } else {
        await api.post('/users', {
          username,
          displayName,
          email,
          role,
          password,
        })
      }
      await queryClient.invalidateQueries({ queryKey: ['users'] })
      toast({ title: isEdit ? 'User changed' : 'User created' })
      onOpenChange(false)
    } catch (err) {
      setError(detail(err))
    } finally {
      setBusy(false)
    }
  }

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className='sm:max-w-lg'>
        <form onSubmit={submit} className='grid gap-4'>
          <DialogHeader className='text-left'>
            <DialogTitle>{isEdit ? 'Edit user' : 'Add user'}</DialogTitle>
            <DialogDescription>
              {isEdit
                ? 'A new password here is temporary: the user chooses their own at the next login.'
                : 'Give a temporary password of at least 12 characters. The user chooses their own at the first login.'}
            </DialogDescription>
          </DialogHeader>
          <div className='grid gap-2'>
            <Label htmlFor='u-name'>User name</Label>
            <Input
              id='u-name'
              value={username}
              disabled={isEdit}
              onChange={(e) => setUsername(e.target.value)}
              autoComplete='off'
            />
            <Label htmlFor='u-display'>Name</Label>
            <Input
              id='u-display'
              value={displayName}
              onChange={(e) => setDisplayName(e.target.value)}
            />
            <Label htmlFor='u-email'>Email</Label>
            <Input
              id='u-email'
              type='email'
              value={email}
              onChange={(e) => setEmail(e.target.value)}
            />
            <Label htmlFor='u-role'>Role</Label>
            <Select value={role} onValueChange={(v) => setRole(v as Role)}>
              <SelectTrigger id='u-role'>
                <SelectValue placeholder='Select a role' />
              </SelectTrigger>
              <SelectContent>
                {userTypes.map((t) => (
                  <SelectItem key={t.value} value={t.value}>
                    {t.label}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
            <p className='text-xs text-muted-foreground'>
              {userTypes.find((t) => t.value === role)?.desc}
            </p>
            <Label htmlFor='u-password'>
              {isEdit ? 'New temporary password (optional)' : 'Password'}
            </Label>
            <PasswordInput
              id='u-password'
              autoComplete='new-password'
              value={password}
              onChange={(e) => setPassword(e.target.value)}
            />
            {isEdit && (
              <div className='flex items-center justify-between pt-2'>
                <Label htmlFor='u-disabled'>Disabled</Label>
                <Switch
                  id='u-disabled'
                  checked={disabled}
                  onCheckedChange={setDisabled}
                />
              </div>
            )}
            {error && (
              <p role='alert' className='text-sm font-medium text-destructive'>
                {error}
              </p>
            )}
          </div>
          <DialogFooter>
            <Button
              type='submit'
              disabled={busy || (!isEdit && (!username || !password))}
            >
              {isEdit ? 'Save' : 'Add user'}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}
