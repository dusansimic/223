import { useMutation } from '@connectrpc/connect-query'
import {
  CalendarClock,
  History,
  Home,
  Link2,
  LogOut,
  MessageSquare,
  Settings,
  Shield,
} from 'lucide-react'
import { Navigate, NavLink, Outlet, useLocation } from 'react-router'
import { StatusBadge } from '@/components/status-badge'
import {
  Sidebar,
  SidebarContent,
  SidebarFooter,
  SidebarGroup,
  SidebarGroupContent,
  SidebarGroupLabel,
  SidebarHeader,
  SidebarInset,
  SidebarMenu,
  SidebarMenuButton,
  SidebarMenuItem,
  SidebarProvider,
  SidebarTrigger,
} from '@/components/ui/sidebar'
import { Button } from '@/components/ui/button'
import { AuthService } from '@/gen/wasched/v1/auth_pb'
import { useAccount } from '@/hooks/use-account'
import { queryClient } from '@/lib/transport'
import { useAuth } from '@/stores/auth'

const NAV = [
  { to: '/', label: 'Dashboard', icon: Home, end: true },
  { to: '/link', label: 'Link device', icon: Link2 },
  { to: '/messages', label: 'Messages', icon: MessageSquare },
  { to: '/upcoming', label: 'Upcoming', icon: CalendarClock },
  { to: '/history', label: 'History', icon: History },
  { to: '/settings', label: 'Settings', icon: Settings },
]

export default function ProtectedLayout() {
  const user = useAuth((s) => s.user)
  const clear = useAuth((s) => s.clear)
  const location = useLocation()
  const account = useAccount(!!user)
  const logout = useMutation(AuthService.method.logout, {
    onSettled: () => {
      clear()
      queryClient.clear()
    },
  })

  if (!user) return <Navigate to="/login" replace state={{ from: location.pathname }} />

  const items = user.isAdmin ? [...NAV, { to: '/admin', label: 'Admin', icon: Shield }] : NAV

  return (
    <SidebarProvider>
      <Sidebar>
        <SidebarHeader className="px-4 py-3">
          <span className="text-lg font-semibold">wasched</span>
          <StatusBadge status={account.data?.account?.status ?? 0} className="w-fit" />
        </SidebarHeader>
        <SidebarContent>
          <SidebarGroup>
            <SidebarGroupLabel>Navigate</SidebarGroupLabel>
            <SidebarGroupContent>
              <SidebarMenu>
                {items.map((it) => (
                  <SidebarMenuItem key={it.to}>
                    <SidebarMenuButton
                      isActive={
                        'end' in it && it.end
                          ? location.pathname === it.to
                          : location.pathname.startsWith(it.to)
                      }
                      render={<NavLink to={it.to} end={'end' in it ? it.end : false} />}
                    >
                      <it.icon />
                      <span>{it.label}</span>
                    </SidebarMenuButton>
                  </SidebarMenuItem>
                ))}
              </SidebarMenu>
            </SidebarGroupContent>
          </SidebarGroup>
        </SidebarContent>
        <SidebarFooter>
          <div className="flex items-center justify-between gap-2 px-2 py-1">
            <span className="truncate text-sm" title={user.username}>
              {user.username}
            </span>
            <Button
              variant="ghost"
              size="icon"
              aria-label="Log out"
              disabled={logout.isPending}
              onClick={() => logout.mutate({})}
            >
              <LogOut />
            </Button>
          </div>
        </SidebarFooter>
      </Sidebar>
      <SidebarInset>
        <header className="flex h-12 items-center gap-2 border-b px-4">
          <SidebarTrigger />
        </header>
        <div className="p-4 md:p-6">
          <Outlet />
        </div>
      </SidebarInset>
    </SidebarProvider>
  )
}
