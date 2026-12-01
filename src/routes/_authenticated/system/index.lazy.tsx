import { createLazyFileRoute } from '@tanstack/react-router'
import System from '@/features/system'

export const Route = createLazyFileRoute('/_authenticated/system/')({
  component: System,
})
