import { useUsers } from '../context/users-context'
import { UsersActionDialog } from './users-action-dialog'
import { UsersDeleteDialog } from './users-delete-dialog'

export function UsersDialogs() {
  const { open, setOpen, currentRow, setCurrentRow } = useUsers()
  const close = () => {
    setOpen(null)
    setTimeout(() => setCurrentRow(null), 300)
  }
  return (
    <>
      {open === 'add' && (
        <UsersActionDialog
          key='user-add'
          open
          onOpenChange={(o) => !o && close()}
        />
      )}

      {currentRow && (
        <>
          <UsersActionDialog
            key={`user-edit-${currentRow.id}`}
            open={open === 'edit'}
            onOpenChange={(o) => !o && close()}
            currentRow={currentRow}
          />

          <UsersDeleteDialog
            key={`user-delete-${currentRow.id}`}
            open={open === 'delete'}
            onOpenChange={(o) => !o && close()}
            currentRow={currentRow}
          />
        </>
      )}
    </>
  )
}
