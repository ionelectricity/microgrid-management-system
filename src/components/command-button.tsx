import { useState } from 'react'
import { AxiosError } from 'axios'
import { useCommand } from '@/api/queries'
import type { CommandRequest } from '@/api/types'
import { toast } from '@/hooks/use-toast'
import { Button, type ButtonProps } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Label } from '@/components/ui/label'
import { Textarea } from '@/components/ui/textarea'

const accepted = ['sent', 'confirmed']

interface Props extends Omit<ButtonProps, 'onClick'> {
  request: CommandRequest
  title: string
  description: string
  confirmText?: string
  destructive?: boolean
}

// CommandButton asks for confirmation and an optional reason, then sends a
// command. The backend checks the user's role, the device's state and the
// controller's rules again, and logs the command whatever the outcome.
export function CommandButton({
  request,
  title,
  description,
  confirmText,
  destructive,
  children,
  ...button
}: Props) {
  const [open, setOpen] = useState(false)
  const [reason, setReason] = useState('')
  const command = useCommand()

  async function send() {
    try {
      const rec = await command.mutateAsync({
        ...request,
        reason: reason || undefined,
      })
      toast({
        variant: accepted.includes(rec.status) ? 'default' : 'destructive',
        title: `Command ${rec.status}`,
        description: rec.message,
      })
      setOpen(false)
      setReason('')
    } catch (err) {
      const detail =
        err instanceof AxiosError
          ? ((err.response?.data as { detail?: string } | undefined)?.detail ??
            err.message)
          : 'The backend cannot be reached.'
      toast({
        variant: 'destructive',
        title: 'Command not sent',
        description: detail,
      })
    }
  }

  return (
    <>
      <Button {...button} onClick={() => setOpen(true)}>
        {children}
      </Button>
      <Dialog open={open} onOpenChange={setOpen}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{title}</DialogTitle>
            <DialogDescription>{description}</DialogDescription>
          </DialogHeader>
          <div className='space-y-2'>
            <Label htmlFor='command-reason'>
              Reason (optional, kept in the command log)
            </Label>
            <Textarea
              id='command-reason'
              value={reason}
              onChange={(e) => setReason(e.target.value)}
            />
          </div>
          <DialogFooter>
            <Button
              variant='outline'
              onClick={() => setOpen(false)}
              disabled={command.isPending}
            >
              Cancel
            </Button>
            <Button
              variant={destructive ? 'destructive' : 'default'}
              onClick={() => void send()}
              disabled={command.isPending}
            >
              {confirmText ?? 'Send'}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </>
  )
}
