import { useEffect, useState, type ReactNode } from 'react'
import { Navigate, useNavigate } from 'react-router'

import { api, setToken, setUnauthorizedHandler } from './api'
import { AuthContext, useAuth, type AuthValue } from './session'
import type { Role, Session } from './types'

export function AuthProvider({ children }: { children: ReactNode }) {
  const [session, setSession] = useState<Session | null>(null)
  const navigate = useNavigate()

  const clear = () => {
    setToken('')
    setSession(null)
  }

  useEffect(() => {
    setUnauthorizedHandler(() => {
      clear()
      navigate('/login', { replace: true, state: { expired: true } })
    })
  }, [navigate])

  // start는 로그인 응답의 토큰을 기억하고 로그인 상태를 만든다.
  const start = async (path: string, body: unknown) => {
    const { token, ...next } = await api.send<Session & { token: string }>('POST', path, body)
    setToken(token)
    setSession(next)
    return next
  }

  const value: AuthValue = {
    session,
    adminLogin: (username, password) => start('/auth/login', { username, password }),
    judgeLogin: (teamId, studentNo, name) => start('/auth/judge', { teamId, studentNo, name }),
    logout: () => {
      api.send('POST', '/auth/logout').catch(() => {})
      clear()
      navigate('/', { replace: true })
    },
  }

  return <AuthContext.Provider value={value}>{children}</AuthContext.Provider>
}

// Guard는 역할이 맞지 않으면 그 역할의 로그인 화면으로 보낸다.
export function Guard({ role, children }: { role: Role; children: ReactNode }) {
  const { session } = useAuth()
  if (!session || session.role !== role) return <Navigate to={role === 'admin' ? '/admin/login' : '/login'} replace />
  return children
}
