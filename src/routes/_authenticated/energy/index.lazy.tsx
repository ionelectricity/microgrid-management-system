import { createLazyFileRoute } from '@tanstack/react-router'
import Energy from '@/features/energy'

export const Route = createLazyFileRoute('/_authenticated/energy/')({
  component: Energy,
})
