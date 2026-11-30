import React, { useState } from 'react'
import type { Alarm } from '@/api/types'
import useDialogState from '@/hooks/use-dialog-state'

type AlarmsDialogType = 'ack' | 'shelve'

interface AlarmsContextType {
  open: AlarmsDialogType | null
  setOpen: (str: AlarmsDialogType | null) => void
  currentRow: Alarm | null
  setCurrentRow: React.Dispatch<React.SetStateAction<Alarm | null>>
}

const AlarmsContext = React.createContext<AlarmsContextType | null>(null)

interface Props {
  children: React.ReactNode
}

export default function AlarmsProvider({ children }: Props) {
  const [open, setOpen] = useDialogState<AlarmsDialogType>(null)
  const [currentRow, setCurrentRow] = useState<Alarm | null>(null)
  return (
    <AlarmsContext value={{ open, setOpen, currentRow, setCurrentRow }}>
      {children}
    </AlarmsContext>
  )
}

// eslint-disable-next-line react-refresh/only-export-components
export const useAlarms = () => {
  const alarmsContext = React.useContext(AlarmsContext)

  if (!alarmsContext) {
    throw new Error('useAlarms has to be used within <AlarmsContext>')
  }

  return alarmsContext
}
