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
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Textarea } from '@/components/ui/textarea'

const accepted = ['sent', 'confirmed']

// ValueInput asks for the command's value, a number within bounds.
interface ValueInput {
  label: string
  initial?: number
  min: number
  max: number
  step?: number
  unit?: string
  // allow accepts a value outside min-max, such as 0 to pause.
  allow?: number[]
}

interface Props extends Omit<ButtonProps, 'onClick'> {
  request: CommandRequest
  title: string
  description: string
  confirmText?: string
  destructive?: boolean
  input?: ValueInput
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
  input,
  children,
  ...button
}: Props) {
  const [open, setOpen] = useState(false)
  const [reason, setReason] = useState('')
  const [text, setText] = useState('')
  const command = useCommand()
  const value = text.trim() === '' ? NaN : Number(text)
  const valueOK =
    !input ||
    (Number.isFinite(value) &&
      ((value >= input.min && value <= input.max) ||
        (input.allow ?? []).includes(value)))

  function show() {
    setText(input?.initial !== undefined ? String(input.initial) : '')
    setOpen(true)
  }

  async function send() {
    try {
      const rec = await command.mutateAsync({
        ...request,
        ...(input ? { value } : {}),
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
      <Button {...button} onClick={show}>
        {children}
      </Button>
      <Dialog open={open} onOpenChange={setOpen}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{title}</DialogTitle>
            <DialogDescription>{description}</DialogDescription>
          </DialogHeader>
          {input && (
            <div className='space-y-2'>
              <Label htmlFor='command-value'>
                {input.label}
                {input.unit ? ` (${input.unit})` : ''}
              </Label>
              <Input
                id='command-value'
                type='number'
                inputMode='decimal'
                min={input.min}
                max={input.max}
                step={input.step ?? 'any'}
                value={text}
                onChange={(e) => setText(e.target.value)}
                aria-invalid={!valueOK}
              />
              <p className='text-xs text-muted-foreground'>
                {input.min} to {input.max}
                {input.unit ? ` ${input.unit}` : ''}
                {(input.allow ?? []).length > 0
                  ? `, or ${(input.allow ?? []).join(', ')}`
                  : ''}
              </p>
            </div>
          )}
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
              disabled={command.isPending || !valueOK}
            >
              {confirmText ?? 'Send'}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </>
  )
}
