import { useState, type ReactNode } from 'react'

import { Alert, Badge, Button, Card, Loading, SelectField, Table, TextField } from '../../components/ui'
import { api } from '../../lib/api'
import { useAction, useLoad } from '../../lib/hooks'
import type { ChangeAction, FieldSummary, RosterPreview, RosterStudent, RosterTeam } from '../../lib/types'

const actionBadge: Record<ChangeAction, ReactNode> = {
  add: <Badge tone="good">추가</Badge>,
  update: <Badge tone="accent">수정</Badge>,
  remove: <Badge tone="bad">삭제</Badge>,
}

const arrow = (before?: string, after?: string) => (before && after && before !== after ? `${before} → ${after}` : after || before)

export function Roster() {
  const fields = useLoad(() => api.get<FieldSummary[]>('/admin/fields'))
  const [fieldId, setFieldId] = useState<number>()
  const current = fieldId ?? fields.data?.[0]?.id

  if (!fields.data || !current) return <Loading error={fields.error} />
  return (
    <div className="stack">
      <div className="segmented" role="tablist">
        {fields.data.map((f) => (
          <button key={f.id} role="tab" aria-selected={f.id === current}
            className={f.id === current ? 'segment segment--active' : 'segment'} onClick={() => setFieldId(f.id)}>
            {f.name} <span className="muted small">{f.teams}팀 · {f.students}명</span>
          </button>
        ))}
      </div>
      <FieldRoster key={current} fieldId={current} onChanged={fields.reload} />
    </div>
  )
}

function FieldRoster({ fieldId, onChanged }: { fieldId: number; onChanged: () => void }) {
  const roster = useLoad(() => api.get<RosterTeam[]>(`/admin/fields/${fieldId}/roster`), fieldId)
  const reload = () => {
    roster.reload()
    onChanged()
  }

  return (
    <>
      <Upload fieldId={fieldId} onApplied={reload} />
      {roster.data ? <TeamList teams={roster.data} reload={reload} /> : <Loading error={roster.error} />}
    </>
  )
}

function Upload({ fieldId, onApplied }: { fieldId: number; onApplied: () => void }) {
  const [file, setFile] = useState<File>()
  const [preview, setPreview] = useState<RosterPreview>()
  const [message, setMessage] = useState('')
  const action = useAction()

  const form = (token?: string) => {
    const data = new FormData()
    data.append('file', file!)
    if (token) data.append('token', token)
    return data
  }

  const check = () => {
    setMessage('')
    action.run(async () => setPreview(await api.send<RosterPreview>('POST', `/admin/fields/${fieldId}/roster/preview`, form())))
  }

  const approve = () => {
    if (!confirm('미리보기 내용대로 명단을 반영할까요? 반영 직전에 자동으로 백업합니다.')) return
    action.run(async () => {
      await api.send('POST', `/admin/fields/${fieldId}/roster/apply`, form(preview?.token))
      setPreview(undefined)
      setFile(undefined)
      setMessage('명단을 반영했습니다.')
      onApplied()
    })
  }

  const teams = preview?.diff.teams ?? []
  const students = preview?.diff.students ?? []
  const problems = preview?.problems ?? []

  return (
    <Card title="엑셀로 명단 등록">
      <div className="stack">
        <p className="muted small">엑셀 첫 줄 제목: 팀 · 작품 이름 · 학번 · 성명 (한 줄에 학생 한 명, 같은 팀 두 명은 팀 이름을 똑같이)</p>
        <div className="row">
          <input type="file" accept=".xlsx" className="input"
            onChange={(e) => { setFile(e.target.files?.[0]); setPreview(undefined) }} />
          <Button onClick={check} disabled={!file} busy={action.busy}>미리보기</Button>
        </div>
        <Alert>{action.error}</Alert>
        <Alert tone="success">{message}</Alert>

        {preview && problems.length > 0 && (
          <Alert>
            <strong>고쳐야 할 내용이 있어 반영할 수 없습니다.</strong>
            <ul>{problems.map((p) => <li key={p}>{p}</li>)}</ul>
          </Alert>
        )}
        {preview && problems.length === 0 && teams.length + students.length === 0 && (
          <Alert tone="info">현재 명단과 같습니다. 바뀌는 내용이 없습니다.</Alert>
        )}
        {preview && problems.length === 0 && teams.length + students.length > 0 && (
          <>
            {teams.length > 0 && (
              <Table rows={teams} rowKey={(t) => t.action + t.name} columns={[
                { header: '구분', cell: (t) => actionBadge[t.action] },
                { header: '팀', cell: (t) => t.name },
                { header: '작품 이름', cell: (t) => arrow(t.projectBefore, t.projectAfter) },
              ]} />
            )}
            {students.length > 0 && (
              <Table rows={students} rowKey={(s) => s.action + s.studentNo} columns={[
                { header: '구분', cell: (s) => actionBadge[s.action] },
                { header: '학번', cell: (s) => s.studentNo },
                { header: '성명', cell: (s) => arrow(s.nameBefore, s.nameAfter) },
                { header: '팀', cell: (s) => arrow(s.teamBefore, s.teamAfter) },
                { header: '점수', cell: (s) => (s.scoresDeleted && s.action !== 'add' ? <Badge tone="warn">삭제됨</Badge> : '') },
              ]} />
            )}
            <div className="row">
              <Button onClick={approve} busy={action.busy}>승인하고 반영</Button>
              <Button variant="ghost" onClick={() => setPreview(undefined)}>취소</Button>
            </div>
          </>
        )}
      </div>
    </Card>
  )
}

function TeamList({ teams, reload }: { teams: RosterTeam[]; reload: () => void }) {
  const [editing, setEditing] = useState<number>()
  const action = useAction()

  if (teams.length === 0) return <Alert tone="info">등록된 팀이 없습니다. 엑셀 파일로 명단을 올려 주세요.</Alert>

  const act = (message: string, path: string, body?: unknown, twice?: string) => {
    if (!confirm(message) || (twice && !confirm(twice))) return
    action.run(() => api.send('POST', path, body).then(reload))
  }

  return (
    <Card title={`등록된 팀 ${teams.length}개`}>
      <Alert>{action.error}</Alert>
      <div className="roster">
        {teams.map((team) => (
          <div key={team.id} className="roster__team">
            <div className="roster__head">
              <strong>{team.name}</strong>
              <span className="muted">{team.projectTitle}</span>
            </div>
            {team.students.map((s) =>
              editing === s.id ? (
                <StudentEditor key={s.id} student={s} team={team} teams={teams}
                  onDone={() => { setEditing(undefined); reload() }} onCancel={() => setEditing(undefined)} />
              ) : (
                <div key={s.id} className="roster__student">
                  <span>{s.studentNo} · {s.name}</span>
                  <span className="roster__badges">
                    {s.submitted ? <Badge tone="good">제출</Badge> : <Badge>미제출</Badge>}
                    {s.mustChangePassword && <Badge tone="warn">비번 변경 전</Badge>}
                  </span>
                  <span className="roster__actions">
                    <Button variant="ghost" onClick={() => setEditing(s.id)}>수정</Button>
                    <Button variant="ghost" onClick={() => act(`${s.name}의 비밀번호를 1111로 초기화할까요?`, `/admin/students/${s.id}/reset-password`)}>비번 초기화</Button>
                    {s.submitted && (
                      <Button variant="ghost" onClick={() => act(`${s.name}의 제출을 해제할까요? 다시 점수를 수정할 수 있게 됩니다.`, `/admin/students/${s.id}/unsubmit`)}>제출 해제</Button>
                    )}
                    <Button variant="ghost" onClick={() => act(
                      `정말 ${s.name}의 평가를 초기화하시겠습니까?`, '/admin/judging/reset', { studentId: s.id },
                      '초기화하면 되돌릴 수 없습니다. 진짜 초기화하시겠습니까?')}>평가 초기화</Button>
                  </span>
                </div>
              ),
            )}
          </div>
        ))}
      </div>
    </Card>
  )
}

function StudentEditor({ student, team, teams, onDone, onCancel }: {
  student: RosterStudent
  team: RosterTeam
  teams: RosterTeam[]
  onDone: () => void
  onCancel: () => void
}) {
  const [form, setForm] = useState({ studentNo: student.studentNo, name: student.name, teamId: String(team.id) })
  const action = useAction()
  const replaced = form.studentNo.trim() !== student.studentNo
  const moved = form.teamId !== String(team.id)

  const save = () => {
    const warning = replaced
      ? '학번이 바뀌면 다른 학생으로 보고, 이 학생이 입력한 점수를 지우고 비밀번호를 1111로 초기화합니다. 계속할까요?'
      : moved ? '팀을 옮기면 이 학생이 입력한 점수가 지워집니다. 계속할까요?' : ''
    if (warning && !confirm(warning)) return
    action.run(() => api.send('PATCH', `/admin/students/${student.id}`, { ...form, teamId: Number(form.teamId) }).then(onDone))
  }

  return (
    <div className="roster__editor stack">
      <div className="score-grid">
        <TextField label="학번" value={form.studentNo} onChange={(e) => setForm({ ...form, studentNo: e.target.value })} />
        <TextField label="성명" value={form.name} onChange={(e) => setForm({ ...form, name: e.target.value })} />
        <SelectField label="소속 팀" placeholder="팀 선택" value={form.teamId}
          options={teams.map((t) => ({ value: t.id, label: t.name }))}
          onChange={(e) => setForm({ ...form, teamId: e.target.value })} />
      </div>
      {(replaced || moved) && <Alert tone="warning">저장하면 이 학생이 입력한 점수가 지워집니다{replaced ? ' (비밀번호도 1111로 초기화)' : ''}.</Alert>}
      <Alert>{action.error}</Alert>
      <div className="row">
        <Button onClick={save} busy={action.busy}>저장</Button>
        <Button variant="ghost" onClick={onCancel}>취소</Button>
      </div>
    </div>
  )
}
