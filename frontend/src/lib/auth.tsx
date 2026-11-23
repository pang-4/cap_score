import { useEffect, useState, type ReactNode } from 'react'
import { Navigate, useNavigate } from 'react-router'

import { api, hasToken, restoreSession, setToken, setUnauthorizedHandler } from './api'
import { AuthContext, useAuth, type AuthValue } from './session'
import { Loading } from '../components/ui'
import type { Role, Session } from './types'

export function AuthProvider({ children }: { children: ReactNode }) {
  const [session, setSession] = useState<Session | null>(null)
  // 로그아웃 중에는 Guard가 로그인 화면으로 보내지 않고 첫 화면 이동을 기다린다
  const [leaving, setLeaving] = useState(false)
  const [restoring, setRestoring] = useState(hasToken)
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

  // 새로고침해도 로그인 유지: 저장된 토큰이 아직 유효하면 그 로그인 상태로 시작한다.
  useEffect(() => {
    if (!hasToken()) return
    restoreSession<Session>()
      .then((saved) => (saved ? setSession(saved) : setToken('')))
      .catch(() => {}) // 네트워크 오류면 토큰은 두고, 다음 요청에서 다시 확인
      .finally(() => setRestoring(false))
  }, [])

  // start는 로그인 응답의 토큰을 기억하고 로그인 상태를 만든다.
  const start = async (path: string, body: unknown) => {
    const { token, ...next } = await api.send<Session & { token: string }>('POST', path, body)
    setToken(token)
    setLeaving(false)
    setSession(next)
    return next
  }

  const value: AuthValue = {
    session,
    leaving,
    restoring,
    adminLogin: (username, password) => start('/auth/login', { username, password }),
    judgeLogin: (teamId, studentNo, name) => start('/auth/judge', { teamId, studentNo, name }),
    logout: () => {
      api.send('POST', '/auth/logout').catch(() => {})
      setLeaving(true)
      navigate('/', { replace: true })
      clear()
    },
  }

  return <AuthContext.Provider value={value}>{children}</AuthContext.Provider>
}

// Guard는 역할이 맞지 않으면 그 역할의 로그인 화면으로 보낸다.
export function Guard({ role, children }: { role: Role; children: ReactNode }) {
  const { session, leaving, restoring } = useAuth()
  if (restoring) return <Loading />
  if (!session && leaving) return null
  if (!session || session.role !== role) return <Navigate to={role === 'admin' ? '/admin/login' : '/login'} replace />
  return children
}
