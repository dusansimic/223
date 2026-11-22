import { expect, test, type Page } from '@playwright/test'
import { readState } from './db.ts'

const TZ = 'Europe/Belgrade'
const MONTHS = [
  'January',
  'February',
  'March',
  'April',
  'May',
  'June',
  'July',
  'August',
  'September',
  'October',
  'November',
  'December',
]

/** Wall-clock parts of `d` in the user's default timezone. */
function partsIn(d: Date) {
  const f = new Intl.DateTimeFormat('en-GB', {
    timeZone: TZ,
    year: 'numeric',
    month: 'numeric',
    day: 'numeric',
    hour: '2-digit',
    minute: '2-digit',
    hourCycle: 'h23',
  })
  const p = Object.fromEntries(f.formatToParts(d).map((x) => [x.type, x.value]))
  return {
    year: Number(p.year),
    month: Number(p.month),
    day: Number(p.day),
    time: `${p.hour}:${p.minute}`,
  }
}

async function pickDay(page: Page, year: number, month: number, day: number) {
  await page
    .getByRole('button', { name: /Pick a date|\d{4}$/ })
    .first()
    .click()
  await expect(page.getByRole('grid')).toBeVisible()
  const label = `${MONTHS[month - 1]} ${day}`
  const cell = page.getByRole('gridcell').getByRole('button', {
    name: new RegExp(`${label}(st|nd|rd|th), ${year}`),
  })
  // The calendar opens on the form's default month; page forward if needed.
  for (let i = 0; i < 3 && (await cell.count()) === 0; i++) {
    await page.getByRole('button', { name: /next month/i }).click()
  }
  await cell.click()
}

test('login, schedule a message, see it sent', async ({ page }) => {
  const { username, password } = readState()

  // Login
  await page.goto('/login')
  await page.getByLabel('Username').fill(username)
  await page.getByLabel('Password').fill(password)
  await page.getByRole('button', { name: 'Sign in' }).click()
  await expect(page.getByTitle(username)).toBeVisible()

  // Create message
  await page.goto('/messages')
  await page.getByRole('button', { name: 'New message' }).click()
  const title = `E2E message ${Date.now()}`
  await page.getByRole('textbox', { name: 'Title' }).fill(title)
  await page.getByRole('textbox', { name: 'Message' }).fill('Hello *bold* world')
  await page.getByRole('button', { name: 'Create' }).click()
  await expect(page).toHaveURL(/\/messages\/\d+$/)
  await expect(page.getByRole('textbox', { name: 'Title' })).toHaveValue(title)
  await expect(page.getByText('WhatsApp preview').locator('..').locator('strong')).toHaveText(
    'bold',
  )

  // Group picker
  await page.getByRole('button', { name: 'Add groups' }).click()
  const dialog = page.getByRole('dialog')
  await dialog.getByPlaceholder('Search groups...').fill('cacak')
  const cacak = dialog.getByRole('option', { name: /Čačak Running Club/ })
  await expect(cacak).toBeVisible()
  await expect(cacak).toContainText('Zajednica Šabac')
  await dialog.getByPlaceholder('Search groups...').fill('')
  const announce = dialog.getByRole('option', { name: /Announcements/ })
  await expect(announce).toBeVisible()
  await expect(announce).toHaveAttribute('aria-disabled', 'true')
  await dialog.getByRole('option', { name: /Family/ }).click()
  await dialog.getByPlaceholder('Search groups...').fill('cacak')
  await expect(cacak).toBeVisible()
  await cacak.click()
  await dialog.getByRole('button', { name: 'Add 2 groups' }).click()
  await expect(page.getByRole('row', { name: /Čačak Running Club/ })).toBeVisible()
  await expect(page.getByRole('row', { name: /Family/ })).toBeVisible()

  // Weekly schedule on Čačak: Mon + Thu 09:00 -> 5 preview dates
  const cacakRow = page.getByRole('row', { name: /Čačak Running Club/ })
  await cacakRow.getByRole('button', { name: 'schedule', exact: true }).click()
  const sd = page.getByRole('dialog')
  await sd.getByRole('tab', { name: 'Weekly' }).click()
  await sd.getByRole('button', { name: 'Add time' }).click()
  await sd.getByRole('button', { name: 'Mon', exact: true }).click()
  await sd.getByRole('button', { name: 'Thu', exact: true }).click()
  const runs = sd.getByRole('listitem')
  await expect(runs).toHaveCount(5)
  await expect(runs.first()).toContainText('09:00')
  await sd.getByRole('button', { name: 'Save' }).click()
  await expect(cacakRow.getByText(/Mon/)).toBeVisible()

  // Once schedule on Family, 60-120 s in the future
  const when = partsIn(new Date(Date.now() + 60_000 + 59_000))
  const familyRow = page.getByRole('row', { name: /Family/ })
  await familyRow.getByRole('button', { name: 'schedule', exact: true }).click()
  const od = page.getByRole('dialog')
  await pickDay(page, when.year, when.month, when.day)
  await od.locator('#sd-once-time').fill(when.time)
  await expect(od.getByRole('listitem').first()).toContainText(when.time)
  await od.getByRole('button', { name: 'Save' }).click()
  await expect(od).toBeHidden()
  await expect(familyRow.getByText(when.time)).toBeVisible()

  // Activate
  await page.getByRole('button', { name: 'Activate' }).click()
  await expect(page.getByRole('button', { name: 'Pause' })).toBeVisible()

  // Upcoming lists it
  await page.goto('/upcoming')
  await expect(page.getByRole('link', { name: title }).first()).toBeVisible()

  // History: wait for the once delivery to be Sent
  await page.goto('/history')
  const sentRow = page
    .getByRole('row')
    .filter({ hasText: title })
    .filter({ hasText: 'Family' })
    .filter({ hasText: 'Sent' })
  await expect(async () => {
    await page.reload()
    await expect(sentRow).toBeVisible({ timeout: 2_000 })
  }).toPass({ timeout: 170_000, intervals: [5_000] })

  // Logout
  await page.getByRole('button', { name: 'Log out' }).click()
  await expect(page).toHaveURL(/\/login/)
})
