import { useState, type FormEvent } from 'react'
import { useNavigate } from 'react-router'

import { Alert, Button, Page, TextField } from '../components/ui'
import { api } from '../lib/api'
import { useAuth } from '../lib/session'
import { useAction } from '../lib/hooks'

export function ChangePassword() {
  const { session, passwordChanged, logout } = useAuth()
  const navigate = useNavigate()
  const [form, setForm] = useState({ current: '', new: '', confirm: '' })
  const action = useAction()
  const set = (key: keyof typeof form) => (e: { target: { value: string } }) => setForm({ ...form, [key]: e.target.value })

  const submit = (e: FormEvent) => {
    e.preventDefault()
    if (form.new === '1111') return action.setError('초기 비밀번호(1111)는 사용할 수 없습니다.')
    if (form.new !== form.confirm) return action.setError('새 비밀번호와 확인 값이 다릅니다.')
    action.run(async () => {
      await api.send('POST', '/auth/password', form)
      passwordChanged()
      navigate('/judge', { replace: true })
    })
  }

  return (
    <Page title="비밀번호 변경" subtitle={`${session?.name}님, 처음 로그인하면 비밀번호를 바꿔야 합니다.`}
      actions={<Button variant="ghost" onClick={logout}>로그아웃</Button>}>
      <form className="stack" onSubmit={submit}>
        <TextField label="현재 비밀번호" type="password" autoComplete="current-password" required
          hint="처음이라면 1111" value={form.current} onChange={set('current')} />
        <TextField label="새 비밀번호" type="password" autoComplete="new-password" required
          value={form.new} onChange={set('new')} />
        <TextField label="새 비밀번호 확인" type="password" autoComplete="new-password" required
          value={form.confirm} onChange={set('confirm')} />
        <Alert>{action.error}</Alert>
        <Button type="submit" busy={action.busy}>변경하고 심사 시작</Button>
      </form>
    </Page>
  )
}
