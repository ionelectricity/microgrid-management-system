import { useState } from 'react'
import { AxiosError } from 'axios'
import { api, fetchSession } from '@/api/client'
import { useAuthStore } from '@/stores/authStore'
import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Label } from '@/components/ui/label'
import { PasswordInput } from '@/components/password-input'

// ChangePasswordDialog makes new accounts choose their own password before
// they use the app.
export function ChangePasswordDialog() {
  const user = useAuthStore((s) => s.auth.user)
  const [current, setCurrent] = useState('')
  const [next, setNext] = useState('')
  const [again, setAgain] = useState('')
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)

  async function submit(e: React.FormEvent) {
    e.preventDefault()
    if (next !== again) {
      setError('The new passwords differ.')
      return
    }
    setBusy(true)
    setError('')
    try {
      await api.post('/auth/password', {
        currentPassword: current,
        newPassword: next,
      })
      useAuthStore.getState().auth.setSession(await fetchSession())
    } catch (err) {
      const detail =
        err instanceof AxiosError
          ? (err.response?.data as { detail?: string } | undefined)?.detail
          : undefined
      setError(detail ?? 'The password could not be changed.')
    } finally {
      setBusy(false)
    }
  }

  return (
    <Dialog open={!!user?.mustChangePassword}>
      <DialogContent
        className='sm:max-w-md [&>button]:hidden'
        onEscapeKeyDown={(e) => e.preventDefault()}
        onPointerDownOutside={(e) => e.preventDefault()}
      >
        <form onSubmit={submit} className='grid gap-4'>
          <DialogHeader>
            <DialogTitle>Choose your password</DialogTitle>
            <DialogDescription>
              Your account was created with a temporary password. Choose one of
              at least 12 characters; a few unrelated words work well.
            </DialogDescription>
          </DialogHeader>
          <div className='grid gap-2'>
            <Label htmlFor='pw-current'>Current password</Label>
            <PasswordInput
              id='pw-current'
              autoComplete='current-password'
              value={current}
              onChange={(e) => setCurrent(e.target.value)}
            />
            <Label htmlFor='pw-new'>New password</Label>
            <PasswordInput
              id='pw-new'
              autoComplete='new-password'
              value={next}
              onChange={(e) => setNext(e.target.value)}
            />
            <Label htmlFor='pw-again'>New password again</Label>
            <PasswordInput
              id='pw-again'
              autoComplete='new-password'
              value={again}
              onChange={(e) => setAgain(e.target.value)}
            />
            {error && (
              <p role='alert' className='text-sm font-medium text-destructive'>
                {error}
              </p>
            )}
          </div>
          <DialogFooter>
            <Button type='submit' disabled={busy || !current || !next}>
              Change password
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}
