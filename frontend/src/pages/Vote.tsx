import { useState, type FormEvent } from 'react'
import { Link } from 'react-router'

import { Alert, Button, Card, Loading, Page, SelectField, TextField } from '../components/ui'
import { api } from '../lib/api'
import { useAction, useLoad } from '../lib/hooks'
import type { Options } from '../lib/types'

const ranks = ['1위', '2위', '3위']
// 학부 목록 끝에 붙는 교직원·산업체 (학과 없음)
const extraAffiliations = [
  { value: 'staff', label: '교직원' },
  { value: 'industry', label: '산업체' },
]
const emptyPicks = () => ['', '', '']

export function Vote() {
  const options = useLoad(() => api.get<Options>('/options'))
  const [done, setDone] = useState(false)

  return (
    <Page title="온라인 투표" back="/">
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
  const [staffDept, setStaffDept] = useState('') // 교직원 부서
  const [idValue, setIdValue] = useState('') // 학번·사번, 산업체는 업체명
  const [name, setName] = useState('')
  const [picks, setPicks] = useState<Record<number, string[]>>({})
  const action = useAction()

  if (options.voting !== 'open') {
    return <Alert tone="info">{options.voting === 'ready' ? '투표가 아직 시작되지 않았습니다.' : '투표가 종료되었습니다.'}</Alert>
  }

  const voterType = extraAffiliations.some((a) => a.value === fieldId) ? fieldId : 'student'
  const industry = voterType === 'industry'
  const staff = voterType === 'staff'
  const noDepartment = voterType !== 'student'
  const departments = options.fields.find((f) => String(f.id) === fieldId)?.departments ?? []
  const picksOf = (id: number) => picks[id] ?? emptyPicks()
  const allPicked = options.fields.every((f) => picksOf(f.id).every(Boolean))
  const ready = (staff ? staffDept.trim() : noDepartment || departmentId) && idValue.trim() && name.trim() && allPicked
  const departmentHint = noDepartment ? '-' : fieldId ? '학과 선택' : '학부를 먼저 선택하세요'

  // 소속 종류(학생/교직원/산업체)가 바뀌면 학과와 번호·업체명 칸을 비운다
  const chooseAffiliation = (value: string) => {
    const kind = (v: string) => (extraAffiliations.some((a) => a.value === v) ? v : 'student')
    if (kind(value) !== kind(fieldId)) setIdValue('')
    setFieldId(value)
    setDepartmentId('')
    setStaffDept('')
  }


  const pick = (field: number, rank: number, team: string) => {
    const next = [...picksOf(field)]
    next[rank] = team
    setPicks({ ...picks, [field]: next })
  }

  const submit = (e: FormEvent) => {
    e.preventDefault()
    const body = {
      voterType,
      studentNo: industry ? '' : idValue.trim(),
      organization: industry ? idValue.trim() : staff ? staffDept.trim() : '',
      name: name.trim(),
      departmentId: noDepartment ? 0 : Number(departmentId),
      choices: options.fields.map((f) => ({ fieldId: f.id, teamIds: picksOf(f.id).map(Number) })),
    }
    action.run(() => api.send('POST', '/vote', body).then(onDone))
  }

  return (
    <form className="stack" onSubmit={submit}>
      <Alert tone="info">
        <strong>{options.fields.map((f) => f.name).join(' · ')}</strong> {options.fields.length}개 분야마다
        마음에 드는 작품을 <strong>1위 2위 3위</strong>로 하나씩 골라 투표해 주세요.
        투표는 한 사람당 한 번만 할 수 있습니다.
      </Alert>
      <Card title="내 정보">
        <div className="stack">
          <SelectField label="학부" placeholder="학부 선택" value={fieldId}
            options={[...options.fields.map((f) => ({ value: f.id, label: f.name })), ...extraAffiliations]}
            onChange={(e) => chooseAffiliation(e.target.value)} />
          {staff ? (
            <TextField label="부서" value={staffDept} onChange={(e) => setStaffDept(e.target.value)} autoComplete="organization-title" />
          ) : (
            <SelectField label="학과" placeholder={departmentHint} value={departmentId}
              disabled={!fieldId || noDepartment} options={departments.map((d) => ({ value: d.id, label: d.name }))}
              onChange={(e) => setDepartmentId(e.target.value)} />
          )}
          <TextField label={industry ? '업체명' : staff ? '사번' : '학번'} value={idValue} onChange={(e) => setIdValue(e.target.value)}
            autoComplete={industry ? 'organization' : 'off'} />
          <TextField label="성명" value={name} onChange={(e) => setName(e.target.value)} autoComplete="name" />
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
        <Button type="submit" disabled={!ready} busy={action.busy}>투표 제출</Button>
      </div>
    </form>
  )
}
