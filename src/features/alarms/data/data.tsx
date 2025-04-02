import {
  IconArrowDown,
  IconArrowRight,
  IconArrowUp,
  IconCircle,
  IconCircleCheck,
  IconCircleX, // IconExclamationCircle,
  IconStopwatch,
} from '@tabler/icons-react'

export const labels = [
  { value: 'server', label: 'Server' },
  { value: 'cooling_unit', label: 'Cooling Unit' },
  { value: 'thermostat', label: 'Thermostat' },
  { value: 'monitoring_system', label: 'Monitoring System' },
  { value: 'fire_alarm', label: 'Fire Alarm' },
  { value: 'fire_alarm_sensor', label: 'Fire Alarm Sensor' },
  { value: 'ac_unit', label: 'AC Unit' },
  { value: 'ac_unit_sensor', label: 'AC Unit Sensor' },
  { value: 'security_system', label: 'Security System' },
  { value: 'cooling_system', label: 'Cooling System (Generic)' },
  { value: 'network_switch', label: 'Network Switch' },
  { value: 'network_router', label: 'Network Router' },
  { value: 'backup_system', label: 'Backup System' },
  { value: 'access_control', label: 'Access Control System' },
  { value: 'database_server', label: 'Database Server' },
  { value: 'file_server', label: 'file Server' },
  { value: 'transmitter', label: 'Transmitter System' },
  { value: 'Harddrive', label: 'HDD Storage System' },
]

export const statuses = [
  // {
  //   value: 'deal',
  //   label: 'Backlog',
  //   icon: IconExclamationCircle,
  // },
  {
    value: 'todo',
    label: 'New',
    icon: IconCircle,
  },
  {
    value: 'in progress',
    label: 'Acknowledged',
    icon: IconStopwatch,
  },
  {
    value: 'done',
    label: 'Cleared',
    icon: IconCircleCheck,
  },
  {
    value: 'canceled',
    label: 'Deleted',
    icon: IconCircleX,
  },
]

export const priorities = [
  {
    label: 'Low',
    value: 'low',
    icon: IconArrowDown,
  },
  {
    label: 'Medium',
    value: 'medium',
    icon: IconArrowRight,
  },
  {
    label: 'High',
    value: 'high',
    icon: IconArrowUp,
  },
]
