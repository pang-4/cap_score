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

  const value: AuthValue = {
    session,
    login: async (username, password) => {
      const res = await api.send<Session & { token: string }>('POST', '/auth/login', { username, password })
      setToken(res.token)
      const next = { role: res.role, name: res.name, mustChangePassword: res.mustChangePassword }
      setSession(next)
      return next
    },
    logout: () => {
      api.send('POST', '/auth/logout').catch(() => {})
      clear()
      navigate('/', { replace: true })
    },
    passwordChanged: () => setSession((s) => s && { ...s, mustChangePassword: false }),
  }

  return <AuthContext.Provider value={value}>{children}</AuthContext.Provider>
}

// Guard는 역할이 맞지 않으면 로그인 화면으로, 비밀번호 변경이 필요하면 변경 화면으로 보낸다.
export function Guard({ role, allowMustChange = false, children }: { role: Role; allowMustChange?: boolean; children: ReactNode }) {
  const { session } = useAuth()
  if (!session || session.role !== role) return <Navigate to="/login" replace />
  if (session.mustChangePassword && !allowMustChange) return <Navigate to="/judge/password" replace />
  return children
}
