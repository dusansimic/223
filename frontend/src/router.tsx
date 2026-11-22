import { createBrowserRouter } from 'react-router'
import AdminGuard from '@/layouts/admin-guard'
import ProtectedLayout from '@/layouts/protected'
import AdminPage from '@/pages/admin'
import DashboardPage from '@/pages/dashboard'
import HistoryPage from '@/pages/history'
import LinkPage from '@/pages/link'
import UpcomingPage from '@/pages/upcoming'
import LoginPage from '@/pages/login'
import MessageEditorPage from '@/pages/message-editor'
import MessagesPage from '@/pages/messages'
import SettingsPage from '@/pages/settings'

export const router = createBrowserRouter([
  { path: '/login', element: <LoginPage /> },
  {
    element: <ProtectedLayout />,
    children: [
      { index: true, element: <DashboardPage /> },
      { path: 'link', element: <LinkPage /> },
      { path: 'messages', element: <MessagesPage /> },
      { path: 'messages/:id', element: <MessageEditorPage /> },
      { path: 'upcoming', element: <UpcomingPage /> },
      { path: 'history', element: <HistoryPage /> },
      { path: 'settings', element: <SettingsPage /> },
      { element: <AdminGuard />, children: [{ path: 'admin', element: <AdminPage /> }] },
    ],
  },
])
