import {
  // IconBarrierBlock,
  // IconBrowserCheck,
  IconBell,
  IconBolt,
  IconBug,
  IconChecklist,
  IconError404,
  IconFileText,
  IconHelp,
  IconLayoutDashboard,
  IconLock,
  IconLockAccess, // IconMessages,
  IconMap2,
  IconNotification,
  IconPackages,
  IconPalette,
  IconServer2,
  IconServerOff,
  IconSettings, // IconTool,
  IconUserCog,
  IconUserOff,
  IconUsers,
} from '@tabler/icons-react'
import { AudioWaveform, Command, GalleryVerticalEnd } from 'lucide-react'
import { type SidebarData } from '../types'

export const sidebarData: SidebarData = {
  teams: [
    {
      name: 'EMS Critical Server',
      logo: Command,
      plan: '192.132.0.1',
    },
    {
      name: 'EMS Temp Server',
      logo: GalleryVerticalEnd,
      plan: '192.132.0.2',
    },
    {
      name: 'EMS AI Server',
      logo: AudioWaveform,
      plan: '192.132.0.99',
    },
  ],
  navGroups: [
    {
      title: 'General',
      items: [
        {
          title: 'Dashboard',
          url: '/dashboard',
          icon: IconLayoutDashboard,
        },
        {
          title: 'Alarms',
          url: '/alarms',
          icon: IconChecklist,
        },
        {
          title: 'Energy',
          url: '/energy',
          icon: IconBolt,
        },
        {
          title: 'Floor plan',
          url: '/floorplans',
          icon: IconMap2,
        },
        {
          title: 'Reports',
          url: '/reports',
          icon: IconFileText,
        },
        {
          title: 'Devices',
          url: '/apps',
          icon: IconPackages,
        },
        {
          title: 'Notifications',
          url: '/notifications',
          icon: IconBell,
        },
        {
          title: 'System',
          url: '/system',
          icon: IconServer2,
        },
        // {
        //   title: 'Chats',
        //   url: '/chats',
        //   badge: '3',
        //   icon: IconMessages,
        // },
        {
          title: 'Users',
          url: '/users',
          icon: IconUsers,
        },
      ],
    },
    {
      title: 'Pages',
      items: [
        {
          title: 'Auth',
          icon: IconLockAccess,
          items: [
            {
              title: 'Sign In',
              url: '/sign-in',
            },
            // {
            //   title: 'Sign In (2 Col)',
            //   url: '/sign-in-2',
            // },
            // {
            //   title: 'Sign Up',
            //   url: '/sign-up',
            // },
            // {
            //   title: 'Forgot Password',
            //   url: '/forgot-password',
            // },
            // {
            //   title: 'OTP',
            //   url: '/otp',
            // },
          ],
        },
        {
          title: 'Errors',
          icon: IconBug,
          items: [
            {
              title: 'Unauthorized',
              url: '/401',
              icon: IconLock,
            },
            {
              title: 'Forbidden',
              url: '/403',
              icon: IconUserOff,
            },
            {
              title: 'Not Found',
              url: '/404',
              icon: IconError404,
            },
            {
              title: 'Internal Server Error',
              url: '/500',
              icon: IconServerOff,
            },
            // {
            //   title: 'Maintenance Error',
            //   url: '/503',
            //   icon: IconBarrierBlock,
            // },
          ],
        },
      ],
    },
    {
      title: 'Other',
      items: [
        {
          title: 'Settings',
          icon: IconSettings,
          items: [
            {
              title: 'Account',
              url: '/settings',
              icon: IconUserCog,
            },
            // {
            //   title: 'Account',
            //   url: '/settings/account',
            //   icon: IconTool,
            // },
            {
              title: 'Appearance',
              url: '/settings/appearance',
              icon: IconPalette,
            },
            {
              title: 'Notifications',
              url: '/settings/notifications',
              icon: IconNotification,
            },
            // {
            //   title: 'Display',
            //   url: '/settings/display',
            //   icon: IconBrowserCheck,
            // },
          ],
        },
        {
          title: 'Help Center',
          url: '/help-center',
          icon: IconHelp,
        },
      ],
    },
  ],
}
