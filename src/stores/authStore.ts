import { create } from 'zustand'
import type { Session, User } from '@/api/types'

// The session lives in an httpOnly cookie that scripts cannot read. The
// store keeps the user and the CSRF token the backend returned with it.

interface AuthState {
  auth: {
    user: User | null
    csrfToken: string
    setSession: (session: Session) => void
    reset: () => void
  }
}

export const useAuthStore = create<AuthState>()((set) => ({
  auth: {
    user: null,
    csrfToken: '',
    setSession: (session) =>
      set((state) => ({
        ...state,
        auth: {
          ...state.auth,
          user: session.user,
          csrfToken: session.csrfToken,
        },
      })),
    reset: () =>
      set((state) => ({
        ...state,
        auth: { ...state.auth, user: null, csrfToken: '' },
      })),
  },
}))
