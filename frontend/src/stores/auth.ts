import { create } from 'zustand'
import type { User } from '@/gen/wasched/v1/auth_pb'

interface AuthState {
  user: User | null
  /** true once the initial Me call has resolved (success or not). */
  ready: boolean
  setUser: (user: User | null) => void
  clear: () => void
}

export const useAuth = create<AuthState>((set) => ({
  user: null,
  ready: false,
  setUser: (user) => set({ user, ready: true }),
  clear: () => set({ user: null, ready: true }),
}))
