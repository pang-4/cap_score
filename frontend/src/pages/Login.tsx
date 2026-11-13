import { useState, type FormEvent } from 'react'
import { useLocation, useNavigate } from 'react-router'

import { Alert, Button, Page, TextField } from '../components/ui'
import { homeFor, useAuth } from '../lib/session'
import { useAction } from '../lib/hooks'

export function Login() {
  const { login } = useAuth()
  const navigate = useNavigate()
  const expired = (useLocation().state as { expired?: boolean } | null)?.expired
  const [username, setUsername] = useState('')
  const [password, setPassword] = useState('')
  const action = useAction()

  const submit = (e: FormEvent) => {
    e.preventDefault()
    action.run(async () => navigate(homeFor(await login(username.trim(), password)), { replace: true }))
  }

  return (
    <Page title="학생 심사단 로그인" subtitle="학번과 비밀번호를 입력하세요." back="/">
      <form className="stack" onSubmit={submit}>
        {expired && <Alert tone="info">로그인이 만료되었습니다. 다시 로그인하세요.</Alert>}
        <TextField label="학번" autoComplete="username" inputMode="text" required
          value={username} onChange={(e) => setUsername(e.target.value)} />
        <TextField label="비밀번호" type="password" autoComplete="current-password" required
          hint="처음 로그인하면 초기 비밀번호는 1111입니다."
          value={password} onChange={(e) => setPassword(e.target.value)} />
        <Alert>{action.error}</Alert>
        <Button type="submit" busy={action.busy}>로그인</Button>
      </form>
    </Page>
  )
}
