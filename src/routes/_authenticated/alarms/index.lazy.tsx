import { createLazyFileRoute } from '@tanstack/react-router'
import Alarms from '@/features/alarms'

export const Route = createLazyFileRoute('/_authenticated/alarms/')({
  component: Alarms,
})
