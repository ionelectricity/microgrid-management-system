import axios from 'axios'
import { useAuthStore } from '@/stores/authStore'
import type { Session } from './types'

// The backend serves the API on the same origin as the app; in development
// Vite proxies /api to it (vite.config.ts).
export const api = axios.create({
  baseURL: '/api/v1',
  withCredentials: true,
  timeout: 15000,
})

// Requests that change anything carry the session's CSRF token.
api.interceptors.request.use((config) => {
  const method = (config.method ?? 'get').toUpperCase()
  if (!['GET', 'HEAD', 'OPTIONS'].includes(method)) {
    const token = useAuthStore.getState().auth.csrfToken
    if (token) config.headers.set('X-CSRF-Token', token)
  }
  return config
})

export async function login(username: string, password: string) {
  const { data } = await api.post<Session>('/auth/login', {
    username,
    password,
  })
  return data
}

export async function logout() {
  await api.post('/auth/logout')
}

export async function fetchSession() {
  const { data } = await api.get<Session>('/auth/me')
  return data
}

// The URL of a CSV export of points over a range such as -24h.
export function historyCsvUrl(points: string[], from: string) {
  const q = new URLSearchParams({ points: points.join(','), from })
  return `/api/v1/history.csv?${q.toString()}`
}

// The URL of the energy CSV for a range.
export function energyCsvUrl(p: { from: string; to: string; step: string }) {
  return `/api/v1/energy.csv?${new URLSearchParams(p).toString()}`
}

// The URL of the site report for a period.
export function reportUrl(from: Date, to: Date) {
  const q = new URLSearchParams({
    from: from.toISOString(),
    to: to.toISOString(),
  })
  return `/api/v1/reports/site.pdf?${q.toString()}`
}
