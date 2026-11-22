import { expect, test } from 'vitest'
import { escapeHtml, waFormatToHtml } from '@/lib/wa-format'

test('escapes html', () => {
  expect(escapeHtml('<b>&"\'')).toBe('&lt;b&gt;&amp;&quot;&#39;')
  expect(waFormatToHtml('<script>alert(1)</script>')).toBe('&lt;script&gt;alert(1)&lt;/script&gt;')
})

test('bold italic strike', () => {
  expect(waFormatToHtml('*bold* and _it_ and ~gone~')).toBe(
    '<strong>bold</strong> and <em>it</em> and <s>gone</s>',
  )
})

test('markers inside words or with spaces are left alone', () => {
  expect(waFormatToHtml('snake_case_name')).toBe('snake_case_name')
  expect(waFormatToHtml('2 * 3 * 4')).toBe('2 * 3 * 4')
})

test('nesting', () => {
  expect(waFormatToHtml('*bold _both_*')).toBe('<strong>bold <em>both</em></strong>')
})

test('mono is not formatted inside', () => {
  const html = waFormatToHtml('```*x*```')
  expect(html).toContain('<code')
  expect(html).toContain('*x*')
  expect(html).not.toContain('<strong>')
  expect(waFormatToHtml('use `a_b_c` ok')).toContain('a_b_c</code>')
})

test('quotes and lists', () => {
  const q = waFormatToHtml('> hi\n> *there*')
  expect(q).toContain('<blockquote')
  expect(q).toContain('hi<br><strong>there</strong>')
  const l = waFormatToHtml('- one\n- two\n* three')
  expect(l.match(/<li>/g)).toHaveLength(3)
  expect(l).toContain('<ul')
  expect(waFormatToHtml('1. a\n2. b')).toContain('<ol')
})

test('newlines become br', () => {
  expect(waFormatToHtml('a\nb')).toBe('a<br>b')
})
