import { useState, type FormEvent } from 'react'
import { Link, useLocation, useNavigate } from 'react-router'

import { Alert, Button, Loading, Page, SelectField, TextField } from '../components/ui'
import { api, ApiError } from '../lib/api'
import { useAction, useLoad } from '../lib/hooks'
import { useAuth } from '../lib/session'
import type { Options } from '../lib/types'

// 학생 심사단 로그인: 학부 → 팀 선택, 이름·학번 입력. 로그인하는 순간 그 팀의 심사단이 된다.
export function Login() {
  const options = useLoad(() => api.get<Options>('/options'))
  const expired = (useLocation().state as { expired?: boolean } | null)?.expired

  return (
    <Page title="학생 심사단 로그인" subtitle="내 학부와 팀을 고르고 이름·학번을 입력하세요." back="/">
      {expired && <Alert tone="info">로그인이 만료되었습니다. 다시 로그인하세요.</Alert>}
      {options.data ? <JudgeForm options={options.data} /> : <Loading error={options.error} />}
      <p className="center small admin-link">
        <Link to="/admin/login">관리자 로그인</Link>
      </p>
    </Page>
  )
}

function JudgeForm({ options }: { options: Options }) {
  const { judgeLogin } = useAuth()
  const navigate = useNavigate()
  const [fieldId, setFieldId] = useState('')
  const [teamId, setTeamId] = useState('')
  const [name, setName] = useState('')
  const [studentNo, setStudentNo] = useState('')
  const action = useAction()
  const teams = options.fields.find((f) => String(f.id) === fieldId)?.teams ?? []

  const submit = (e: FormEvent) => {
    e.preventDefault()
    action.run(async () => {
      try {
        await judgeLogin(Number(teamId), studentNo.trim(), name.trim())
        navigate('/judge', { replace: true })
      } catch (err) {
        // 팀 인원 초과·다른 팀 소속은 팝업으로도 알린다
        if (err instanceof ApiError && err.status === 409) alert(err.message)
        throw err
      }
    })
  }

  return (
    <form className="stack" onSubmit={submit}>
      <SelectField label="학부" placeholder="학부 선택" value={fieldId} required
        options={options.fields.map((f) => ({ value: f.id, label: f.name }))}
        onChange={(e) => { setFieldId(e.target.value); setTeamId('') }} />
      <SelectField label="팀" placeholder={fieldId ? '팀 선택' : '학부를 먼저 선택하세요'} value={teamId} required
        disabled={!fieldId} options={teams.map((t) => ({ value: t.id, label: t.name }))}
        onChange={(e) => setTeamId(e.target.value)} />
      <TextField label="이름" autoComplete="name" required value={name} onChange={(e) => setName(e.target.value)} />
      <TextField label="학번" inputMode="numeric" autoComplete="off" required value={studentNo}
        onChange={(e) => setStudentNo(e.target.value)} />
      <Alert>{action.error}</Alert>
      <Button type="submit" busy={action.busy} disabled={!teamId}>로그인</Button>
      <p className="muted small center">한 팀에서 먼저 로그인한 2명이 심사단이 됩니다.</p>
    </form>
  )
}
