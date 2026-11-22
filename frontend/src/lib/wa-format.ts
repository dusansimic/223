/**
 * Minimal WhatsApp text formatting renderer.
 * Supports *bold*, _italic_, ~strike~, ```mono```, `inline code`,
 * "> quote" lines and "- " / "* " / "1. " lists. Input is HTML-escaped first,
 * so the returned string is safe for dangerouslySetInnerHTML.
 */

const ESC: Record<string, string> = {
  '&': '&amp;',
  '<': '&lt;',
  '>': '&gt;',
  '"': '&quot;',
  "'": '&#39;',
}

export function escapeHtml(s: string): string {
  return s.replace(/[&<>"']/g, (c) => ESC[c]!)
}

const CODE_CLASS = 'rounded bg-muted px-1 py-0.5 font-mono text-[0.9em] whitespace-pre-wrap'
const OPEN = '\u0001'
const CLOSE = '\u0002'

function inline(escaped: string, codes: string[]): string {
  let s = escaped
  const rules: [string, string][] = [
    ['*', 'strong'],
    ['_', 'em'],
    ['~', 's'],
  ]
  for (const [mark, tag] of rules) {
    const m = mark === '*' ? '\\*' : mark
    // marker must hug non-space text and not touch word characters or itself on the outside
    const re = new RegExp(
      `(^|[^\\w${m}])${m}(?![\\s${m}])([^\\n${m}]*?[^\\s${m}])${m}(?![\\w${m}])`,
      'g',
    )
    s = s.replace(re, (_all, pre: string, body: string) => `${pre}<${tag}>${body}</${tag}>`)
  }
  return s.replace(new RegExp(`${OPEN}(\\d+)${CLOSE}`, 'g'), (_a, i: string) => codes[Number(i)]!)
}

export function waFormatToHtml(text: string): string {
  const codes: string[] = []
  const stash = (code: string) => {
    codes.push(`<code class="${CODE_CLASS}">${code}</code>`)
    return `${OPEN}${codes.length - 1}${CLOSE}`
  }
  let src = escapeHtml(text.replace(/\r\n?/g, '\n'))
  src = src.replace(/```([\s\S]+?)```/g, (_a, c: string) => stash(c.replace(/^\n|\n$/g, '')))
  src = src.replace(/`([^`\n]+)`/g, (_a, c: string) => stash(c))

  const out: string[] = []
  const lines = src.split('\n')
  let i = 0
  // after escaping, a quote marker is "&gt;"
  const quoteRe = /^&gt; ?(.*)$/
  const bulletRe = /^[-*] (.*)$/
  const numberRe = /^\d+\. (.*)$/
  while (i < lines.length) {
    const line = lines[i]!
    if (quoteRe.test(line)) {
      const q: string[] = []
      while (i < lines.length && quoteRe.test(lines[i]!)) {
        q.push(inline(quoteRe.exec(lines[i]!)![1]!, codes))
        i++
      }
      out.push(
        `<blockquote class="my-1 border-l-4 border-muted-foreground/40 pl-2">${q.join('<br>')}</blockquote>`,
      )
    } else if (bulletRe.test(line) || numberRe.test(line)) {
      const ordered = numberRe.test(line)
      const re = ordered ? numberRe : bulletRe
      const items: string[] = []
      while (i < lines.length && re.test(lines[i]!)) {
        items.push(`<li>${inline(re.exec(lines[i]!)![1]!, codes)}</li>`)
        i++
      }
      const tag = ordered ? 'ol' : 'ul'
      const cls = ordered ? 'list-decimal' : 'list-disc'
      out.push(`<${tag} class="my-1 ${cls} pl-5">${items.join('')}</${tag}>`)
    } else {
      out.push(inline(line, codes))
      i++
      if (i < lines.length) out.push('<br>')
    }
  }
  return out.join('')
}
