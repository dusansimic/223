import { PageHeader } from '@/components/page-header'
import { SessionsTable } from '@/components/admin/sessions-table'
import { UsersTable } from '@/components/admin/users-table'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'

export default function AdminPage() {
  return (
    <div className="max-w-6xl">
      <PageHeader title="Admin" description="Manage users and sessions" />
      <Tabs defaultValue="users">
        <TabsList>
          <TabsTrigger value="users">Users</TabsTrigger>
          <TabsTrigger value="sessions">Sessions</TabsTrigger>
        </TabsList>
        <TabsContent value="users" className="pt-4">
          <UsersTable />
        </TabsContent>
        <TabsContent value="sessions" className="pt-4">
          <SessionsTable />
        </TabsContent>
      </Tabs>
    </div>
  )
}
