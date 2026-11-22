import { spawnSync } from 'node:child_process'
import fs from 'node:fs'
import path from 'node:path'
import pg from 'pg'
import { DATABASE_URL, STATE_FILE, type E2EState } from './db.ts'

export default async function globalSetup() {
  const client = new pg.Client({ connectionString: DATABASE_URL })
  try {
    await client.connect()
  } catch (e) {
    throw new Error(
      `E2E: cannot reach Postgres at ${DATABASE_URL}. Start it with "make db-up". (${String(e)})`,
    )
  }

  const username = `e2e_${Date.now()}`
  const password = 'e2e-password-123'
  const backend = path.resolve(import.meta.dirname, '../../backend')
  const res = spawnSync('go', ['run', './cmd/wasched', 'user', 'create', '--username', username], {
    cwd: backend,
    input: `${password}\n`,
    env: { ...process.env, DATABASE_URL },
    encoding: 'utf8',
  })
  if (res.status !== 0) {
    await client.end()
    throw new Error(`E2E: user create failed: ${res.stderr || res.stdout}`)
  }

  try {
    const u = await client.query<{ id: string }>('SELECT id FROM users WHERE username = $1', [
      username,
    ])
    const userId = Number(u.rows[0]!.id)
    const a = await client.query<{ id: string }>(
      `INSERT INTO wa_accounts (user_id, device_jid, phone, push_name, status, linked_at, last_connected_at, groups_synced_at)
       VALUES ($1, $2, '381600000000', 'E2E', 'connected', now(), now(), now())
       ON CONFLICT (user_id) DO UPDATE SET status = 'connected'
       RETURNING id`,
      [userId, `${username}@s.whatsapp.net`],
    )
    const accountId = Number(a.rows[0]!.id)
    const groups: [string, string, string | null, string | null, boolean, boolean][] = [
      ['1111111111@g.us', 'Čačak Running Club', 'comm-1@g.us', 'Zajednica Šabac', false, true],
      ['2222222222@g.us', 'Family', null, null, false, true],
      ['3333333333@g.us', 'Announcements', null, null, true, false],
    ]
    for (const [jid, name, cj, cn, announce, admin] of groups) {
      await client.query(
        `INSERT INTO wa_groups (account_id, jid, name, community_jid, community_name, is_announce, self_is_admin, participant_count)
         VALUES ($1,$2,$3,$4,$5,$6,$7,12)`,
        [accountId, jid, name, cj, cn, announce, admin],
      )
    }
    const state: E2EState = { username, password, userId, accountId }
    fs.mkdirSync(path.dirname(STATE_FILE), { recursive: true })
    fs.writeFileSync(STATE_FILE, JSON.stringify(state))
  } finally {
    await client.end()
  }
}
