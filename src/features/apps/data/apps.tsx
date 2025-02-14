import {
  IconDeviceDesktop,
  IconCircuitChangeover,
  IconRouter,
  IconAccessPoint,
  IconLine,
  IconTerminal,
} from '@tabler/icons-react';

export const apps = [
  {
    name: 'Modbus TCP',
    logo: <IconRouter />, // Replace with a suitable icon for Modbus TCP
    connected: true,
    desc: 'Connect and monitor Modbus TCP devices.',
  },
  {
    name: 'Modbus RTU',
    logo: <IconCircuitChangeover />, // Replace with a suitable icon for Modbus RTU
    connected: false,
    desc: 'Connect and monitor Modbus RTU devices.',
  },
  {
    name: 'BACnet',
    logo: <IconDeviceDesktop />, // Replace with a suitable icon for BACnet
    connected: false,
    desc: 'Connect and monitor BACnet devices.',
  },
  {
    name: 'SNMP',
    logo: <IconAccessPoint />, // Replace with a suitable icon for SNMP
    connected: false,
    desc: 'Connect and monitor SNMP devices.',
  },
  {
    name: 'Analog Input',
    logo: <IconLine />, // Replace with a suitable icon for Analog Input
    connected: true,
    desc: 'Monitor Analog Input channels.',
  },
  {
    name: 'Digital Input',
    logo: <IconTerminal />, // Replace with a suitable icon for Analog Input
    connected: false,
    desc: 'Monitor Digital Input channels.',
  },
];