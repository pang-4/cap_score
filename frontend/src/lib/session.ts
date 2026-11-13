import { createContext, useContext } from 'react'

import type { Session } from './types'

export type AuthValue = {
  session: Session | null
  login: (username: string, password: string) => Promise<Session>
  logout: () => void
  passwordChanged: () => void
}

export const AuthContext = createContext<AuthValue | null>(null)

export function useAuth() {
  const value = useContext(AuthContext)
  if (!value) throw new Error('AuthProvider 밖에서 useAuth를 썼습니다')
  return value
}

// homeFor는 로그인한 사람이 처음 갈 화면이다.
export function homeFor(session: Session) {
  if (session.role === 'admin') return '/admin'
  return session.mustChangePassword ? '/judge/password' : '/judge'
}
