import fs from 'node:fs'
import path from 'node:path'

export const DATABASE_URL =
  process.env.DATABASE_URL ?? 'postgres://wasched:wasched@localhost:55432/wasched?sslmode=disable'
export const STATE_FILE = path.join(import.meta.dirname, '.state', 'state.json')

export interface E2EState {
  username: string
  password: string
  userId: number
  accountId: number
}

export function readState(): E2EState {
  return JSON.parse(fs.readFileSync(STATE_FILE, 'utf8')) as E2EState
}
