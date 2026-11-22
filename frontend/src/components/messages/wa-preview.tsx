import { waFormatToHtml } from '@/lib/wa-format'

export function WaPreview({ body }: { body: string }) {
  return (
    <div className="rounded-lg bg-muted/40 p-3">
      <p className="mb-2 text-xs font-medium text-muted-foreground">WhatsApp preview</p>
      <div
        className="max-w-md rounded-lg rounded-tl-none bg-emerald-900/60 px-3 py-2 text-sm break-words"
        // waFormatToHtml escapes all input before adding markup
        dangerouslySetInnerHTML={{ __html: waFormatToHtml(body) || '&nbsp;' }}
      />
    </div>
  )
}
