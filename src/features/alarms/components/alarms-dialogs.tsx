import { useState } from 'react'
import { AxiosError } from 'axios'
import { api } from '@/api/client'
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
import { Label } from '@/components/ui/label'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Textarea } from '@/components/ui/textarea'
import { useAlarms } from '../context/alarms-context'

const durations = [
  { minutes: 15, label: '15 minutes' },
  { minutes: 60, label: '1 hour' },
  { minutes: 240, label: '4 hours' },
  { minutes: 480, label: '8 hours' },
  { minutes: 1440, label: '24 hours' },
]

function detail(err: unknown) {
  return err instanceof AxiosError
    ? ((err.response?.data as { detail?: string } | undefined)?.detail ??
        err.message)
    : 'The backend cannot be reached.'
}

export function AlarmsDialogs() {
  const { open, setOpen, currentRow, setCurrentRow } = useAlarms()
  const [text, setText] = useState('')
  const [minutes, setMinutes] = useState('60')
  const [busy, setBusy] = useState(false)

  const close = () => {
    setOpen(null)
    setText('')
    setTimeout(() => setCurrentRow(null), 300)
  }

  if (!currentRow) return null
  const key = encodeURIComponent(currentRow.key)

  async function ack() {
    setBusy(true)
    try {
      await api.post(`/alarms/${key}/ack`, { comment: text })
      toast({ title: 'Acknowledged', description: currentRow?.name })
      close()
    } catch (err) {
      toast({
        variant: 'destructive',
        title: 'Not acknowledged',
        description: detail(err),
      })
    } finally {
      setBusy(false)
    }
  }

  async function shelve() {
    setBusy(true)
    try {
      await api.post(`/alarms/${key}/shelve`, {
        minutes: Number(minutes),
        reason: text,
      })
      toast({ title: 'Shelved', description: currentRow?.name })
      close()
    } catch (err) {
      toast({
        variant: 'destructive',
        title: 'Not shelved',
        description: detail(err),
      })
    } finally {
      setBusy(false)
    }
  }

  return (
    <>
      <Dialog open={open === 'ack'} onOpenChange={(o) => !o && close()}>
        <DialogContent className='sm:max-w-md'>
          <DialogHeader>
            <DialogTitle>Acknowledge alarm</DialogTitle>
            <DialogDescription>{currentRow.message}</DialogDescription>
          </DialogHeader>
          <div className='grid gap-2'>
            <Label htmlFor='ack-comment'>Comment (optional)</Label>
            <Textarea
              id='ack-comment'
              value={text}
              onChange={(e) => setText(e.target.value)}
              placeholder='What you checked or did'
            />
          </div>
          <DialogFooter>
            <Button variant='outline' onClick={close}>
              Cancel
            </Button>
            <Button onClick={ack} disabled={busy}>
              Acknowledge
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <Dialog open={open === 'shelve'} onOpenChange={(o) => !o && close()}>
        <DialogContent className='sm:max-w-md'>
          <DialogHeader>
            <DialogTitle>Shelve alarm</DialogTitle>
            <DialogDescription>
              A shelved alarm leaves the list for a while without being
              acknowledged. When shelving ends it comes back if its condition is
              still present. Shelve only known nuisances.
            </DialogDescription>
          </DialogHeader>
          <div className='grid gap-2'>
            <p className='text-sm font-medium'>{currentRow.message}</p>
            <Label htmlFor='shelve-for'>For</Label>
            <Select value={minutes} onValueChange={setMinutes}>
              <SelectTrigger id='shelve-for'>
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                {durations.map((d) => (
                  <SelectItem key={d.minutes} value={String(d.minutes)}>
                    {d.label}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
            <Label htmlFor='shelve-reason'>Reason</Label>
            <Textarea
              id='shelve-reason'
              value={text}
              onChange={(e) => setText(e.target.value)}
              placeholder='For example: sensor being replaced'
            />
          </div>
          <DialogFooter>
            <Button variant='outline' onClick={close}>
              Cancel
            </Button>
            <Button onClick={shelve} disabled={busy || !text.trim()}>
              Shelve
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </>
  )
}
