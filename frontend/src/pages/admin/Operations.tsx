import { Alert, Badge, Button, Card, Loading, Progress } from '../../components/ui'
import { api } from '../../lib/api'
import { groupByField, statusLabel } from '../../lib/format'
import { useAction, useLoad } from '../../lib/hooks'
import type { AdminState, Status, TeamProgress } from '../../lib/types'

const statusTone: Record<Status, 'neutral' | 'good' | 'bad'> = { ready: 'neutral', open: 'good', closed: 'bad' }

export function Operations() {
  const state = useLoad(() => api.get<AdminState>('/admin/state'))
  const progress = useLoad(() => api.get<TeamProgress[]>('/admin/judging/progress'))
  const action = useAction()

  // run은 확인을 받은 뒤 버튼 동작을 실행하고 화면을 새로 고친다.
  const run = (path: string, body: unknown, ...confirms: string[]) => {
    if (!confirms.every((m) => confirm(m))) return
    action.run(() => api.send('POST', path, body)).then(() => {
      state.reload()
      progress.reload()
    })
  }

  const s = state.data
  if (!s) return <Loading error={state.error} />

  return (
    <div className="stack">
      <Alert>{action.error}</Alert>
      <div className="grid-2">
        <Card title={<>학생 심사 <Badge tone={statusTone[s.judging]}>{statusLabel[s.judging]}</Badge></>}>
          <div className="row">
            <Button disabled={s.judging !== 'ready'} busy={action.busy}
              onClick={() => run('/admin/judging/open', undefined, '심사를 시작할까요? 학생들이 점수를 입력할 수 있게 됩니다.')}>심사 시작</Button>
            <Button variant="danger" disabled={s.judging !== 'open'} busy={action.busy}
              onClick={() => run('/admin/judging/close', undefined, '심사를 종료할까요? 종료하면 더 이상 점수를 입력·수정·제출할 수 없습니다.')}>심사 종료</Button>
          </div>
        </Card>
        <Card title={<>온라인 투표 <Badge tone={statusTone[s.voting]}>{statusLabel[s.voting]}</Badge></>}>
          <div className="row">
            <Button disabled={s.voting !== 'ready'} busy={action.busy}
              onClick={() => run('/admin/voting/open', undefined, '온라인 투표를 시작할까요?')}>투표 시작</Button>
            <Button variant="danger" disabled={s.voting !== 'open'} busy={action.busy}
              onClick={() => run('/admin/voting/close', undefined, '온라인 투표를 종료할까요? 종료하면 더 이상 투표할 수 없습니다.')}>투표 종료</Button>
          </div>
        </Card>
      </div>

      <Card title="진행 현황 (팀별 제출 인원)" actions={<Button variant="ghost" onClick={progress.reload}>새로 고침</Button>}>
        {progress.data ? (
          <div className="stack">
            {groupByField(progress.data).map((field) => {
              const submitted = field.rows.reduce((n, t) => n + t.submitted, 0)
              const members = field.rows.reduce((n, t) => n + t.members, 0)
              return (
                <div key={field.id} className="progress-field">
                  <div className="progress-field__head">
                    <strong>{field.name}</strong>
                    <Progress value={submitted} max={members} label={`${submitted} / ${members}명 제출`} />
                  </div>
                  <div className="chips">
                    {field.rows.map((t) => (
                      <span key={t.teamId} className={t.submitted === t.members && t.members > 0 ? 'chip chip--done' : 'chip'}>
                        {t.teamName} {t.submitted}/{t.members}
                      </span>
                    ))}
                  </div>
                </div>
              )
            })}
          </div>
        ) : <Loading error={progress.error} />}
      </Card>

      <Card title="전체 평가 초기화">
        <p className="muted small">모든 학생의 점수와 제출 상태를 지웁니다. 실행 직전에 자동으로 백업합니다. 학생 한 명만 초기화하려면 명단·계정 화면을 쓰세요.</p>
        <Button variant="danger" disabled={s.finalized} busy={action.busy}
          onClick={() => run('/admin/judging/reset', {}, '정말 평가를 초기화하시겠습니까?', '초기화하면 되돌릴 수 없습니다. 진짜 초기화하시겠습니까?')}>
          전체 평가 초기화
        </Button>
      </Card>
    </div>
  )
}
