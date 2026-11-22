import { useQuery } from '@connectrpc/connect-query'
import { WhatsAppService } from '@/gen/wasched/v1/whatsapp_pb'

export function useAccount(enabled = true) {
  return useQuery(WhatsAppService.method.getAccount, {}, { refetchInterval: 10_000, enabled })
}
