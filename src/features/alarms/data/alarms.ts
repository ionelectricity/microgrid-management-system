export const alarms = [
  {
    id: 'A-7839',
    title: 'High Temperature Alert - Server Room A',
    status: 'todo',
    label: 'server',
    priority: 'high',
  },
  {
    id: 'A-1280',
    title: 'Temperature Regulation Malfunction - Cooling Unit 4',
    status: 'done',
    label: 'cooling_unit',
    priority: 'high',
  },
  {
    id: 'A-2858',
    title: 'Thermostat Communication Error - Network Segment 2',
    status: 'backlog',
    label: 'thermostat',
    priority: 'medium',
  },
  {
    id: 'A-9864',
    title: 'Thermostat System Reboot Required - Critical Failure',
    status: 'done',
    label: 'thermostat',
    priority: 'high',
  },
  {
    id: 'A-8404',
    title: 'Thermostat Alarm Trigger Failure - Monitoring Service Down',
    status: 'in progress',
    label: 'monitoring_system',
    priority: 'low',
  },
  {
    id: 'A-5562',
    title: 'Fire Alarm System Offline - Building B',
    status: 'backlog',
    label: 'fire_alarm',
    priority: 'medium',
  },
  {
    id: 'A-8686',
    title: 'Fire Alarm False Positive Detected - Dust Accumulation',
    status: 'canceled',
    label: 'fire_alarm',
    priority: 'medium',
  },
  {
    id: 'A-7262',
    title: 'Fire Alarm System Failure - Power Outage',
    status: 'done',
    label: 'fire_alarm',
    priority: 'high',
  },
  {
    id: 'A-1138',
    title: 'Fire Alarm Sensor Communication Error - Sensor 12 Faulty',
    status: 'in progress',
    label: 'fire_alarm_sensor',
    priority: 'medium',
  },
  {
    id: 'A-7184',
    title: 'Fire Alarm Sensor Offline - Battery Low',
    status: 'todo',
    label: 'fire_alarm_sensor',
    priority: 'low',
  },
  {
    id: 'A-5160',
    title: 'AC Unit Inefficient Cooling Detected - Reduced Airflow',
    status: 'in progress',
    label: 'ac_unit',
    priority: 'high',
  },
  {
    id: 'A-5618',
    title: 'AC Unit System Failure - Compressor Malfunction',
    status: 'done',
    label: 'ac_unit',
    priority: 'medium',
  },
  {
    id: 'A-6699',
    title: 'AC Unit Component Failure - Filter Clogged',
    status: 'backlog',
    label: 'ac_unit',
    priority: 'medium',
  },
  {
    id: 'A-1780',
    title: 'AC Unit Communication Failure - Network Interruption',
    status: 'todo',
    label: 'ac_unit',
    priority: 'high',
  },
  {
    id: 'A-6938',
    title: 'AC Unit Data Error - Calibration Required',
    status: 'todo',
    label: 'ac_unit',
    priority: 'high',
  },
  {
    id: 'A-3216',
    title: 'AC Unit HDD Sensor failure - Storage Issue',
    status: 'backlog',
    label: 'ac_unit_sensor', // Specific sensor type for better granularity
    priority: 'medium',
  },
  {
    id: 'A-9285',
    title: 'Thermostat - Critical: Monitor Down - Emergency Response Needed',
    status: 'todo',
    label: 'thermostat',
    priority: 'high',
  },
  {
    id: 'A-7068',
    title: 'Thermostat - Configuration Error - Check Settings',
    status: 'canceled',
    label: 'thermostat',
    priority: 'low',
  },
  {
    id: 'A-6274',
    title: 'Unusual Activity Detected on AC System',
    status: 'canceled',
    label: 'security_system', // Could also be firewall, IDS, etc.
    priority: 'low',
  },
  {
    id: 'A-7253',
    title: 'Failure with Thermal Regulation',
    status: 'backlog',
    label: 'cooling_system',  //More generic category
    priority: 'high',
  },
  {
    id: 'A-1571',
    title: 'Fire Alarm Data Transmission Error - Check Logs',
    status: 'in progress',
    label: 'fire_alarm',
    priority: 'medium',
  },
  {
    id: 'A-7103',
    title: 'Fire alarm Failure in EX Bandwidth',
    status: 'canceled',
    label: 'fire_alarm',
    priority: 'low',
  },
  {
    id: 'A-4314',
    title: 'High Alert on Thermostat',
    status: 'in progress',
    label: 'thermostat',
    priority: 'high',
  },
  {
    id: 'A-8339',
    title: 'Interface Failure',
    status: 'in progress',
    label: 'network_switch',  //Assuming a switch is having the issue
    priority: 'low',
  },
  {
    id: 'A-8790',
    title: 'Thermostat: Alarm Triggered ',
    status: 'done',
    label: 'thermostat',
    priority: 'medium',
  },
  {
    id: 'A-9581',
    title: 'connection Failure on Network',
    status: 'backlog',
    label: 'network_router', //or firewall, etc.
    priority: 'low',
  },
  {
    id: 'A-1075',
    title: 'System Pixel Failure',
    status: 'done',
    label: 'server', //Assuming it relates to a server's display output
    priority: 'medium',
  },
  {
    id: 'A-1907',
    title: 'System Needs to be backed up',
    status: 'todo',
    label: 'backup_system',  //The system responsible for backups
    priority: 'high',
  },
  {
    id: 'A-6665',
    title: 'System Alarm Problem',
    status: 'canceled',
    label: 'monitoring_system',  // Assuming it's a monitoring alarm
    priority: 'low',
  },
  {
    id: 'A-6319',
    title: 'SCSI Program Problem',
    status: 'backlog',
    label: 'server',  // Assuming it's code on a server
    priority: 'high',
  },
  {
    id: 'A-4473',
    title: 'Override the System',
    status: 'todo',
    label: 'access_control', //The access control System
    priority: 'low',
  },
  {
    id: 'A-7516',
    title: 'Trasmitter system is having a Problem',
    status: 'done',
    label: 'network_device', //Assuming it relates to a server's display output
    priority: 'medium',
  },
  {
    id: 'A-5207',
    title: 'System Data issue',
    status: 'in progress',
    label: 'database_server', //or file_server, etc.
    priority: 'low',
  },
  {
    id: 'A-3970',
    title: 'Transmitter has problem',
    status: 'todo',
    label: 'transmitter',
    priority: 'medium',
  },
]