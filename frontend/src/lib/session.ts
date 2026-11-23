import { createContext, useContext } from 'react'

import type { Session } from './types'

export type AuthValue = {
  session: Session | null
  leaving: boolean
  restoring: boolean // 새로고침 뒤 저장된 로그인을 확인하는 중
  adminLogin: (username: string, password: string) => Promise<Session>
  judgeLogin: (teamId: number, studentNo: string, name: string) => Promise<Session>
  logout: () => void
}

export const AuthContext = createContext<AuthValue | null>(null)

export function useAuth() {
  const value = useContext(AuthContext)
  if (!value) throw new Error('AuthProvider 밖에서 useAuth를 썼습니다')
  return value
}
