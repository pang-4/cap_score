import { useState, type FormEvent } from 'react'
import { Link } from 'react-router'

import { Alert, Button, Card, Page, TextField } from '../components/ui'
import { api } from '../lib/api'
import { useAction } from '../lib/hooks'

const kinds = [
  { value: 'student', label: '학생' },
  { value: 'staff', label: '교직원' },
  { value: 'industry', label: '산업체' },
]

type CheckResult = { voted: boolean; at?: string; nameMismatch?: boolean }

// VoteCheck는 투표할 때 넣은 정보(학번·사번 또는 업체명 + 성명)로 본인이 투표했는지 확인한다.
export function VoteCheck() {
  const [kind, setKind] = useState('student')
  const [idValue, setIdValue] = useState('') // 학번·사번, 산업체는 업체명
  const [name, setName] = useState('')
  const [result, setResult] = useState<CheckResult>()
  const action = useAction()
  const industry = kind === 'industry'
  const idLabel = industry ? '업체명' : kind === 'staff' ? '사번' : '학번'

  const chooseKind = (value: string) => {
    setKind(value)
    setIdValue('')
    setResult(undefined)
  }

  const submit = (e: FormEvent) => {
    e.preventDefault()
    const body = {
      voterType: kind,
      studentNo: industry ? '' : idValue.trim(),
      organization: industry ? idValue.trim() : '',
      name: name.trim(),
    }
    action.run(async () => setResult(await api.send<CheckResult>('POST', '/vote/check', body)))
  }

  return (
    <Page title="내 투표 확인" back="/">
      <form className="stack" onSubmit={submit}>
        <Alert tone="info">투표할 때 입력한 {idLabel}과(와) 성명을 넣으면 투표가 되었는지 확인할 수 있습니다.</Alert>
        <Card>
          <div className="stack">
            <div className="segmented" role="radiogroup" aria-label="소속">
              {kinds.map((k) => (
                <button key={k.value} type="button" role="radio" aria-checked={k.value === kind}
                  className={k.value === kind ? 'segment segment--active' : 'segment'} onClick={() => chooseKind(k.value)}>
                  {k.label}
                </button>
              ))}
            </div>
            <TextField label={idLabel} value={idValue} onChange={(e) => { setIdValue(e.target.value); setResult(undefined) }}
              autoComplete={industry ? 'organization' : 'off'} inputMode={industry ? 'text' : 'numeric'} />
            <TextField label="성명" value={name} onChange={(e) => { setName(e.target.value); setResult(undefined) }} autoComplete="name" />
          </div>
        </Card>
        <Alert>{action.error}</Alert>
        {result && <Outcome result={result} idLabel={idLabel} />}
        <Button type="submit" disabled={!idValue.trim() || !name.trim()} busy={action.busy}>확인</Button>
      </form>
    </Page>
  )
}

function Outcome({ result, idLabel }: { result: CheckResult; idLabel: string }) {
  if (result.nameMismatch) {
    return <Alert tone="warning">이 {idLabel}(으)로 <strong>다른 성명의 투표</strong>가 있습니다. 본인이 투표하지 않았다면 행사 운영 본부에 알려 주세요.</Alert>
  }
  if (result.voted) {
    return <Alert tone="success"><strong>투표가 완료되었습니다.</strong> ({result.at} 투표) 투표는 한 사람당 한 번만 할 수 있습니다.</Alert>
  }
  return (
    <Alert tone="info">
      아직 투표한 기록이 없습니다. <Link to="/vote">온라인 투표 하러 가기 ›</Link>
    </Alert>
  )
}
