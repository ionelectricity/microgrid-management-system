import { useNavigate } from '@tanstack/react-router'
import { logout } from '@/api/client'
import { useAuthStore } from '@/stores/authStore'

// useLogout ends the session on the server and returns to the login page.
export function useLogout() {
  const navigate = useNavigate()
  return async () => {
    try {
      await logout()
    } finally {
      useAuthStore.getState().auth.reset()
      navigate({ to: '/sign-in' })
    }
  }
}
