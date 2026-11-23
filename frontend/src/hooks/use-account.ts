import { useQuery } from '@connectrpc/connect-query'
import { WhatsAppService } from '@/gen/s223/v1/whatsapp_pb'

export function useAccount(enabled = true) {
  return useQuery(WhatsAppService.method.getAccount, {}, { refetchInterval: 10_000, enabled })
}
