import { AccountStatus } from '@/gen/wasched/v1/whatsapp_pb'

export type Tone = 'green' | 'amber' | 'red' | 'gray'

export const STATUS_META: Record<AccountStatus, { label: string; tone: Tone }> = {
  [AccountStatus.UNSPECIFIED]: { label: 'Unknown', tone: 'gray' },
  [AccountStatus.UNLINKED]: { label: 'Unlinked', tone: 'gray' },
  [AccountStatus.PAIRING]: { label: 'Pairing', tone: 'amber' },
  [AccountStatus.CONNECTING]: { label: 'Connecting', tone: 'amber' },
  [AccountStatus.CONNECTED]: { label: 'Connected', tone: 'green' },
  [AccountStatus.DISCONNECTED]: { label: 'Disconnected', tone: 'amber' },
  [AccountStatus.LOGGED_OUT]: { label: 'Logged out', tone: 'red' },
  [AccountStatus.BANNED]: { label: 'Banned', tone: 'red' },
}

export function statusMeta(status: AccountStatus) {
  return STATUS_META[status] ?? STATUS_META[AccountStatus.UNSPECIFIED]
}
