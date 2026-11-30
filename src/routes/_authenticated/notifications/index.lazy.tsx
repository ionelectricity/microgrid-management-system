import { createLazyFileRoute } from '@tanstack/react-router'
import Notifications from '@/features/notifications'

export const Route = createLazyFileRoute('/_authenticated/notifications/')({
  component: Notifications,
})
