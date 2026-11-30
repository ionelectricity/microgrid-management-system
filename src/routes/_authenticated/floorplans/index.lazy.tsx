import { createLazyFileRoute } from '@tanstack/react-router'
import FloorPlans from '@/features/floorplans'

export const Route = createLazyFileRoute('/_authenticated/floorplans/')({
  component: FloorPlans,
})
