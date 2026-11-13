import { useState, type FormEvent } from 'react'
import { Link } from 'react-router'

import { Alert, Button, Card, Loading, Page, SelectField, TextField } from '../components/ui'
import { api } from '../lib/api'
import { useAction, useLoad } from '../lib/hooks'
import type { Options } from '../lib/types'

const ranks = ['1위', '2위', '3위']
const STAFF = 'staff' // 소속 목록의 "교직원" (학과 없음)
const emptyPicks = () => ['', '', '']

export function Vote() {
  const options = useLoad(() => api.get<Options>('/options'))
  const [done, setDone] = useState(false)

  return (
    <Page title="온라인 투표" subtitle="학부마다 마음에 드는 작품 1·2·3위를 골라 주세요." back="/">
      {done ? <Done /> : options.data ? <VoteForm options={options.data} onDone={() => setDone(true)} /> : <Loading error={options.error} />}
    </Page>
  )
}

function Done() {
  return (
    <div className="stack center">
      <div className="done-mark" aria-hidden>✓</div>
      <h2>투표가 완료되었습니다</h2>
      <p className="muted">참여해 주셔서 감사합니다.</p>
      <Link to="/" className="btn btn--secondary">처음으로</Link>
    </div>
  )
}

function VoteForm({ options, onDone }: { options: Options; onDone: () => void }) {
  const [fieldId, setFieldId] = useState('')
  const [departmentId, setDepartmentId] = useState('')
  const [studentNo, setStudentNo] = useState('')
  const [name, setName] = useState('')
  const [picks, setPicks] = useState<Record<number, string[]>>({})
  const action = useAction()

  if (options.voting !== 'open') {
    return <Alert tone="info">{options.voting === 'ready' ? '투표가 아직 시작되지 않았습니다.' : '투표가 종료되었습니다.'}</Alert>
  }

  const staff = fieldId === STAFF
  const departments = options.fields.find((f) => String(f.id) === fieldId)?.departments ?? []
  const picksOf = (id: number) => picks[id] ?? emptyPicks()
  const allPicked = options.fields.every((f) => picksOf(f.id).every(Boolean))
  const ready = (staff || departmentId) && studentNo.trim() && name.trim() && allPicked
  const departmentHint = staff ? '교직원은 학과를 선택하지 않습니다' : fieldId ? '학과 선택' : '학부를 먼저 선택하세요'


  const pick = (field: number, rank: number, team: string) => {
    const next = [...picksOf(field)]
    next[rank] = team
    setPicks({ ...picks, [field]: next })
  }

  const submit = (e: FormEvent) => {
    e.preventDefault()
    const body = {
      voterType: staff ? 'staff' : 'student',
      studentNo: studentNo.trim(),
      name: name.trim(),
      departmentId: staff ? 0 : Number(departmentId),
      choices: options.fields.map((f) => ({ fieldId: f.id, teamIds: picksOf(f.id).map(Number) })),
    }
    action.run(() => api.send('POST', '/vote', body).then(onDone))
  }

  return (
    <form className="stack" onSubmit={submit}>
      <Card title="내 정보">
        <div className="stack">
          <SelectField label="학부" placeholder="학부 선택" value={fieldId}
            options={[...options.fields.map((f) => ({ value: f.id, label: f.name })), { value: STAFF, label: '교직원' }]}
            onChange={(e) => { setFieldId(e.target.value); setDepartmentId('') }} />
          <SelectField label="학과" placeholder={departmentHint} value={departmentId}
            disabled={!fieldId || staff} options={departments.map((d) => ({ value: d.id, label: d.name }))}
            onChange={(e) => setDepartmentId(e.target.value)} />
          <TextField label="학번 / 사번" value={studentNo} onChange={(e) => setStudentNo(e.target.value)} autoComplete="off" />
          <TextField label="이름" value={name} onChange={(e) => setName(e.target.value)} autoComplete="name" />
        </div>
      </Card>

      {options.fields.map((field) => {
        const chosen = picksOf(field.id)
        return (
          <Card key={field.id} title={`${field.name} 작품`}>
            <div className="stack">
              {ranks.map((label, rank) => (
                <SelectField key={label} label={label} placeholder="팀 선택" value={chosen[rank]}
                  onChange={(e) => pick(field.id, rank, e.target.value)}
                  options={field.teams.map((t) => ({
                    value: t.id,
                    label: t.name,
                    disabled: chosen.some((c, r) => r !== rank && c === String(t.id)), // 같은 작품 중복 선택 방지
                  }))} />
              ))}
            </div>
          </Card>
        )
      })}

      <div className="sticky-actions">
        <Alert>{action.error}</Alert>
        {!ready && <p className="muted small center">내 정보와 모든 학부의 1·2·3위를 골라야 제출할 수 있습니다.</p>}
        <Button type="submit" disabled={!ready} busy={action.busy}>투표 제출</Button>
      </div>
    </form>
  )
}
