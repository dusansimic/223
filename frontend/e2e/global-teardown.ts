import fs from 'node:fs'
import pg from 'pg'
import { DATABASE_URL, STATE_FILE, type E2EState } from './db.ts'

export default async function globalTeardown() {
  if (!fs.existsSync(STATE_FILE)) return
  const state = JSON.parse(fs.readFileSync(STATE_FILE, 'utf8')) as E2EState
  const client = new pg.Client({ connectionString: DATABASE_URL })
  await client.connect()
  try {
    // Deleting the user cascades to sessions, account, groups, messages, targets, schedules, deliveries.
    await client.query('DELETE FROM deliveries WHERE account_id = $1', [state.accountId])
    await client.query('DELETE FROM users WHERE id = $1', [state.userId])
  } finally {
    await client.end()
  }
  fs.rmSync(STATE_FILE, { force: true })
}
