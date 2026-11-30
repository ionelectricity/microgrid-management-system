import { AxiosError } from 'axios'
import { useQueryClient } from '@tanstack/react-query'
import { api } from '@/api/client'
import type { User } from '@/api/types'
import { toast } from '@/hooks/use-toast'
import { ConfirmDialog } from '@/components/confirm-dialog'

interface Props {
  open: boolean
  onOpenChange: (open: boolean) => void
  currentRow: User
}

export function UsersDeleteDialog({ open, onOpenChange, currentRow }: Props) {
  const queryClient = useQueryClient()

  async function remove() {
    try {
      await api.delete(`/users/${currentRow.id}`)
      await queryClient.invalidateQueries({ queryKey: ['users'] })
      toast({ title: `Deleted ${currentRow.username}` })
      onOpenChange(false)
    } catch (err) {
      const detail =
        err instanceof AxiosError
          ? (err.response?.data as { detail?: string } | undefined)?.detail
          : undefined
      toast({
        variant: 'destructive',
        title: 'Not deleted',
        description: detail ?? 'The backend cannot be reached.',
      })
    }
  }

  return (
    <ConfirmDialog
      open={open}
      onOpenChange={onOpenChange}
      handleConfirm={remove}
      destructive
      title={`Delete ${currentRow.username}?`}
      desc={
        <p>
          The user loses access at once. Their past actions stay in the event
          and command logs. To keep the account for later, disable it instead.
        </p>
      }
      confirmText='Delete'
    />
  )
}
