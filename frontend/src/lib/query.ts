import { createConnectQueryKey } from '@connectrpc/connect-query'
import type { DescMethodUnary } from '@bufbuild/protobuf'
import { queryClient } from '@/lib/transport'

export function invalidate(schema: DescMethodUnary) {
  return queryClient.invalidateQueries({
    queryKey: createConnectQueryKey({ schema, cardinality: undefined }),
  })
}
