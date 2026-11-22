export function GroupLabel({ group, community }: { group: string; community?: string }) {
  return (
    <span className="min-w-0">
      <span className="font-medium">{group || 'Unknown group'}</span>
      {community && <span className="text-muted-foreground"> ({community})</span>}
    </span>
  )
}
