import { useState } from 'react'

import { Alert, Badge, Button, Loading, Page, Progress, TextField } from '../components/ui'
import { api } from '../lib/api'
import { useAuth } from '../lib/session'
import { useAction, useLoad } from '../lib/hooks'
import type { JudgingSheet, Scores, TargetTeam } from '../lib/types'

// 배점 (기능명세 2.1) — 서버도 같은 범위로 다시 검사한다.
const criteria: { key: keyof Scores; label: string; min: number; max: number }[] = [
  { key: 'creativity', label: '창의성', min: 20, max: 40 },
  { key: 'technical', label: '기술성', min: 20, max: 40 },
  { key: 'feasibility', label: '실현가능성', min: 10, max: 20 },
]

const statusBadge = {
  complete: <Badge tone="good">입력 완료</Badge>,
  partial: <Badge tone="warn">일부 입력</Badge>,
  empty: <Badge>미입력</Badge>,
}

export function Judge() {
  const { session, logout } = useAuth()
  const sheet = useLoad(() => api.get<JudgingSheet>('/judging'))
  const s = sheet.data

  return (
    <Page title="작품 심사" subtitle={s ? `${s.field} · ${session?.name}` : session?.name}
      actions={<Button variant="ghost" onClick={logout}>로그아웃</Button>}>
      {s ? <Sheet sheet={s} reload={sheet.reload} /> : <Loading error={sheet.error} />}
    </Page>
  )
}

function Sheet({ sheet, reload }: { sheet: JudgingSheet; reload: () => void }) {
  const [openId, setOpenId] = useState<number | null>(null)
  const submit = useAction()
  const editable = sheet.judging === 'open' && !sheet.finalized && !sheet.submitted

  const doSubmit = () => {
    if (!confirm('최종 제출하면 더 이상 수정할 수 없습니다. 제출할까요?')) return
    submit.run(() => api.send('POST', '/judging/submit').then(reload))
  }

  return (
    <div className="stack">
      <StateNotice sheet={sheet} />
      <Progress value={sheet.completed} max={sheet.teams.length} label={`입력 완료 ${sheet.completed} / ${sheet.teams.length}`} />

      <ul className="team-list">
        {sheet.teams.map((team) => (
          <li key={team.id} className={openId === team.id ? 'team team--open' : 'team'}>
            <button className="team__summary" aria-expanded={openId === team.id}
              onClick={() => setOpenId(openId === team.id ? null : team.id)}>
              <span className="team__names">
                <strong>{team.projectTitle}</strong>
                <span className="muted">{team.name}</span>
              </span>
              <span className="team__meta">
                {team.status === 'complete' && <span className="team__total">{total(team)}점</span>}
                {statusBadge[team.status]}
              </span>
            </button>
            {openId === team.id && (
              <ScoreEditor team={team} editable={editable} onSaved={() => { setOpenId(null); reload() }} />
            )}
          </li>
        ))}
      </ul>

      {editable && (
        <div className="sticky-actions">
          <Alert>{submit.error}</Alert>
          <Button onClick={doSubmit} busy={submit.busy}>최종 제출</Button>
        </div>
      )}
    </div>
  )
}

function total(t: Scores) {
  return (t.creativity ?? 0) + (t.technical ?? 0) + (t.feasibility ?? 0)
}

function StateNotice({ sheet }: { sheet: JudgingSheet }) {
  if (sheet.finalized) return <Alert tone="info">결과가 확정되었습니다.</Alert>
  if (sheet.judging === 'ready') return <Alert tone="info">심사가 아직 시작되지 않았습니다. 시작되면 점수를 입력할 수 있습니다.</Alert>
  if (sheet.judging === 'closed') return <Alert tone="info">심사가 종료되었습니다.</Alert>
  if (sheet.submitted) return <Alert tone="success">제출을 마쳤습니다. 수고하셨습니다!</Alert>
  return <Alert tone="info">팀을 눌러 점수를 입력하고 저장하세요. 비워 둔 항목은 평균에서 빠집니다.</Alert>
}

function ScoreEditor({ team, editable, onSaved }: { team: TargetTeam; editable: boolean; onSaved: () => void }) {
  const [values, setValues] = useState(() =>
    Object.fromEntries(criteria.map((c) => [c.key, team[c.key]?.toString() ?? ''])) as Record<keyof Scores, string>,
  )
  const action = useAction()

  // 빈칸은 null, 숫자는 정수·범위 검사 (서버에서도 다시 검사)
  const parse = (): Scores | string => {
    const out = {} as Scores
    for (const c of criteria) {
      const raw = values[c.key].trim()
      if (raw === '') {
        out[c.key] = null
        continue
      }
      const n = Number(raw)
      if (!Number.isInteger(n) || n < c.min || n > c.max) return `${c.label}은(는) ${c.min}~${c.max} 사이 정수로 입력하세요.`
      out[c.key] = n
    }
    return out
  }

  const save = () => {
    const scores = parse()
    if (typeof scores === 'string') return action.setError(scores)
    action.run(() => api.send('PUT', `/judging/evaluations/${team.id}`, scores).then(onSaved))
  }

  return (
    <div className="score-editor">
      <div className="score-grid">
        {criteria.map((c) => (
          <TextField key={c.key} label={c.label} hint={`${c.min}~${c.max}점`} inputMode="numeric" pattern="[0-9]*"
            disabled={!editable} value={values[c.key]} placeholder="-"
            onChange={(e) => setValues({ ...values, [c.key]: e.target.value.replace(/[^0-9]/g, '') })} />
        ))}
      </div>
      <Alert>{action.error}</Alert>
      {editable && <Button onClick={save} busy={action.busy}>저장</Button>}
    </div>
  )
}
