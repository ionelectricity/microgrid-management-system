import { useEffect } from 'react'
import Cookies from 'js-cookie'
import {
  createFileRoute,
  Outlet,
  redirect,
  useNavigate,
} from '@tanstack/react-router'
import { fetchSession } from '@/api/client'
import { isDemoLoggedOut, isDemoMode } from '@/api/demo'
import { connectLive } from '@/api/live'
import { useAuthStore } from '@/stores/authStore'
import { cn } from '@/lib/utils'
import { SearchProvider } from '@/context/search-context'
import { SidebarProvider } from '@/components/ui/sidebar'
import { ChangePasswordDialog } from '@/components/change-password-dialog'
import { AppSidebar } from '@/components/layout/app-sidebar'
import { LiveBanners } from '@/components/live-banners'
import SkipToMain from '@/components/skip-to-main'

export const Route = createFileRoute('/_authenticated')({
  // Every page below needs a session; the backend says whether there is one.
  beforeLoad: async () => {
    if (useAuthStore.getState().auth.user) return
    if (isDemoMode() && isDemoLoggedOut()) {
      throw redirect({ to: '/sign-in' })
    }
    try {
      useAuthStore.getState().auth.setSession(await fetchSession())
    } catch {
      throw redirect({ to: '/sign-in' })
    }
  },
  component: RouteComponent,
})

function RouteComponent() {
  const defaultOpen = Cookies.get('sidebar:state') !== 'false'
  const navigate = useNavigate()

  useEffect(
    () =>
      connectLive(() => {
        useAuthStore.getState().auth.reset()
        navigate({ to: '/sign-in' })
      }),
    [navigate]
  )

  return (
    <SearchProvider>
      <SidebarProvider defaultOpen={defaultOpen}>
        <SkipToMain />
        <AppSidebar />
        <div
          id='content'
          className={cn(
            'ml-auto w-full max-w-full',
            'peer-data-[state=collapsed]:w-[calc(100%-var(--sidebar-width-icon)-1rem)]',
            'peer-data-[state=expanded]:w-[calc(100%-var(--sidebar-width))]',
            'transition-[width] duration-200 ease-linear',
            'flex h-svh flex-col',
            'group-data-[scroll-locked=1]/body:h-full',
            'group-data-[scroll-locked=1]/body:has-[main.fixed-main]:h-svh'
          )}
        >
          <LiveBanners />
          <Outlet />
        </div>
        <ChangePasswordDialog />
      </SidebarProvider>
    </SearchProvider>
  )
}
