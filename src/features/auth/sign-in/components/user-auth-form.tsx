import { HTMLAttributes, useEffect, useState } from 'react'
import { AxiosError } from 'axios'
import { useForm } from 'react-hook-form'
import { useNavigate } from '@tanstack/react-router'
import { login } from '@/api/client'
import { isDemoMode, probeBackendForDemo } from '@/api/demo'
import { useAuthStore } from '@/stores/authStore'
import { cn } from '@/lib/utils'
import { Button } from '@/components/ui/button'
import {
  Form,
  FormControl,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Input } from '@/components/ui/input'
import { PasswordInput } from '@/components/password-input'

type UserAuthFormProps = HTMLAttributes<HTMLDivElement>

interface FormValues {
  username: string
  password: string
}

export function UserAuthForm({ className, ...props }: UserAuthFormProps) {
  const [isLoading, setIsLoading] = useState(false)
  const [error, setError] = useState('')
  const [demo, setDemo] = useState(() => isDemoMode())
  const navigate = useNavigate()

  useEffect(() => {
    void probeBackendForDemo().then((isDemo) => {
      if (isDemo) setDemo(true)
    })
  }, [])

  const form = useForm<FormValues>({
    defaultValues: { username: '', password: '' },
  })

  async function onSubmit(data: FormValues) {
    setIsLoading(true)
    setError('')
    try {
      const demoActive = demo || (await probeBackendForDemo())
      if (demoActive) {
        setDemo(true)
      } else {
        let missing = false
        if (!data.username.trim()) {
          form.setError('username', { message: 'Please enter your user name' })
          missing = true
        }
        if (!data.password) {
          form.setError('password', { message: 'Please enter your password' })
          missing = true
        }
        if (missing) return
      }
      const session = await login(data.username, data.password)
      useAuthStore.getState().auth.setSession(session)
      navigate({ to: '/dashboard' })
    } catch (err) {
      const detail =
        err instanceof AxiosError
          ? (err.response?.data as { detail?: string } | undefined)?.detail
          : undefined
      setError(detail ?? 'The server cannot be reached.')
    } finally {
      setIsLoading(false)
    }
  }

  return (
    <div className={cn('grid gap-6', className)} {...props}>
      <Form {...form}>
        <form onSubmit={form.handleSubmit(onSubmit)}>
          <div className='grid gap-2'>
            {demo && (
              <p className='rounded-md border border-sky-200 bg-sky-50 px-3 py-2 text-xs text-sky-900 dark:border-sky-900 dark:bg-sky-950 dark:text-sky-100'>
                Demo mode: no backend detected. Click Login to enter without
                credentials.
              </p>
            )}
            <FormField
              control={form.control}
              name='username'
              render={({ field }) => (
                <FormItem className='space-y-1'>
                  <FormLabel>User name</FormLabel>
                  <FormControl>
                    <Input autoComplete='username' autoFocus {...field} />
                  </FormControl>
                  <FormMessage />
                </FormItem>
              )}
            />
            <FormField
              control={form.control}
              name='password'
              render={({ field }) => (
                <FormItem className='space-y-1'>
                  <FormLabel>Password</FormLabel>
                  <FormControl>
                    <PasswordInput
                      autoComplete='current-password'
                      placeholder='********'
                      {...field}
                    />
                  </FormControl>
                  <FormMessage />
                </FormItem>
              )}
            />
            {error && (
              <p role='alert' className='text-sm font-medium text-destructive'>
                {error}
              </p>
            )}
            <Button className='mt-2' disabled={isLoading}>
              Login
            </Button>
          </div>
        </form>
      </Form>
    </div>
  )
}
