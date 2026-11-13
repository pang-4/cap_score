import { useState, type FormEvent } from 'react'
import { useNavigate } from 'react-router'

import { Alert, Button, Page, TextField } from '../components/ui'
import { useAction } from '../lib/hooks'
import { useAuth } from '../lib/session'

export function AdminLogin() {
  const { adminLogin } = useAuth()
  const navigate = useNavigate()
  const [username, setUsername] = useState('')
  const [password, setPassword] = useState('')
  const action = useAction()

  const submit = (e: FormEvent) => {
    e.preventDefault()
    action.run(async () => {
      await adminLogin(username.trim(), password)
      navigate('/admin', { replace: true })
    })
  }

  return (
    <Page title="관리자 로그인" back="/login">
      <form className="stack" onSubmit={submit}>
        <TextField label="아이디" autoComplete="username" required value={username} onChange={(e) => setUsername(e.target.value)} />
        <TextField label="비밀번호" type="password" autoComplete="current-password" required
          value={password} onChange={(e) => setPassword(e.target.value)} />
        <Alert>{action.error}</Alert>
        <Button type="submit" busy={action.busy}>로그인</Button>
      </form>
    </Page>
  )
}
