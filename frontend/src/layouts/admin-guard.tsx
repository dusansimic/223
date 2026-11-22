import { Navigate, Outlet } from 'react-router'
import { useAuth } from '@/stores/auth'

export default function AdminGuard() {
  const user = useAuth((s) => s.user)
  if (!user?.isAdmin) return <Navigate to="/" replace />
  return <Outlet />
}
