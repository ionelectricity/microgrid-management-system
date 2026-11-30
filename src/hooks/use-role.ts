import type { Role } from '@/api/types'
import { useAuthStore } from '@/stores/authStore'

const level: Record<Role, number> = {
  viewer: 1,
  operator: 2,
  maintenance: 3,
  admin: 4,
}

// useHasRole reports whether the user has min or a higher role. The backend
// checks again; this only hides what the user cannot do.
export function useHasRole(min: Role) {
  const role = useAuthStore((s) => s.auth.user?.role)
  return !!role && level[role] >= level[min]
}

// useRoleCheck is useHasRole for a list of commands whose minimum roles
// differ: it returns the check itself.
export function useRoleCheck() {
  const role = useAuthStore((s) => s.auth.user?.role)
  return (min: Role) => !!role && level[role] >= level[min]
}
