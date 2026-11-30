import {
  IconEye,
  IconTool,
  IconUserCog,
  IconUserShield,
} from '@tabler/icons-react'

// The backend's roles, lowest first. Each includes the ones before it.
export const userTypes = [
  {
    label: 'Viewer',
    value: 'viewer',
    icon: IconEye,
    desc: 'Sees values, trends, alarms and logs.',
  },
  {
    label: 'Operator',
    value: 'operator',
    icon: IconUserCog,
    desc: 'Also acknowledges alarms and operates relays and sectors.',
  },
  {
    label: 'Maintenance',
    value: 'maintenance',
    icon: IconTool,
    desc: 'Also changes setpoints and relay modes.',
  },
  {
    label: 'Admin',
    value: 'admin',
    icon: IconUserShield,
    desc: 'Also manages users.',
  },
] as const
