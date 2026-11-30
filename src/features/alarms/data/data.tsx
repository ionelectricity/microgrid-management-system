import {
  IconAlertTriangle,
  IconCircleCheck,
  IconEyeOff,
  IconFlame,
  IconPointFilled,
  IconProgressCheck,
} from '@tabler/icons-react'

// The alarm states of the backend (ISA-18.2), as the table shows them.
export const states = [
  { value: 'active_unacked', label: 'New', icon: IconPointFilled },
  { value: 'active_acked', label: 'Acknowledged', icon: IconProgressCheck },
  {
    value: 'cleared_unacked',
    label: 'Cleared, not acknowledged',
    icon: IconCircleCheck,
  },
  { value: 'shelved', label: 'Shelved', icon: IconEyeOff },
  { value: 'closed', label: 'Closed', icon: IconCircleCheck },
]

export const severities = [
  { value: 'critical', label: 'Critical', icon: IconFlame },
  { value: 'warning', label: 'Warning', icon: IconAlertTriangle },
]
