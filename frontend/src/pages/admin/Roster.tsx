import { useState, type FormEvent, type ReactNode } from 'react'

import { Alert, Badge, Button, Card, Loading, Table, TextField } from '../../components/ui'
import { api } from '../../lib/api'
import { useAction, useLoad } from '../../lib/hooks'
import type { ChangeAction, FieldSummary, RosterMember, RosterPreview, RosterTeam } from '../../lib/types'

const actionBadge: Record<ChangeAction, ReactNode> = {
  add: <Badge tone="good">추가</Badge>,
  update: <Badge tone="accent">수정</Badge>,
  remove: <Badge tone="bad">삭제</Badge>,
}

const arrow = (before?: string | number, after?: string | number) =>
  before && after && before !== after ? `${before} → ${after}` : (after ?? before)

export function Roster() {
  const fields = useLoad(() => api.get<FieldSummary[]>('/admin/fields'))
  const [fieldId, setFieldId] = useState<number>()
  const current = fieldId ?? fields.data?.[0]?.id

  return (
    <div className="stack">
      <Upload onApplied={fields.reload} />
      {!fields.data || !current ? <Loading error={fields.error} /> : (
        <>
          <div className="segmented" role="tablist">
            {fields.data.map((f) => (
              <button key={f.id} role="tab" aria-selected={f.id === current}
                className={f.id === current ? 'segment segment--active' : 'segment'} onClick={() => setFieldId(f.id)}>
                {f.name} <span className="muted small">{f.teams}팀 · {f.members}명 · 심사단 {f.judges}</span>
              </button>
            ))}
          </div>
          <FieldRoster key={current} fieldId={current} onChanged={fields.reload} />
        </>
      )}
    </div>
  )
}

function Upload({ onApplied }: { onApplied: () => void }) {
  const [file, setFile] = useState<File>()
  const [inputKey, setInputKey] = useState(0) // 바꾸면 파일 입력칸을 새로 그려 선택을 지운다
  const [preview, setPreview] = useState<RosterPreview>()
  const [message, setMessage] = useState('')
  const action = useAction()

  const teams = preview?.diff.teams ?? []
  const members = preview?.diff.members ?? []
  const problems = preview?.problems ?? []
  const warnings = preview?.warnings ?? []
  const count = (list: { action: ChangeAction }[], a: ChangeAction) => list.filter((c) => c.action === a).length

  const form = (token?: string) => {
    const data = new FormData()
    data.append('file', file!)
    if (token) data.append('token', token)
    return data
  }

  // clearFile은 고른 파일과 미리보기를 모두 지운다 (X 버튼, 반영 완료 후).
  const clearFile = () => {
    setFile(undefined)
    setPreview(undefined)
    action.setError('')
    setInputKey((k) => k + 1)
  }

  const check = () => {
    setMessage('')
    action.run(async () => setPreview(await api.send<RosterPreview>('POST', '/admin/roster/preview', form())))
  }

  const approve = () => {
    const removedJudges = members.filter((m) => m.judgeRemoved).length
    const warning = removedJudges ? `\n심사단 ${removedJudges}명이 명단에서 빠져 그 사람들의 점수도 지워집니다.` : ''
    if (!confirm(`미리보기 내용대로 명단을 반영할까요? 반영 직전에 자동으로 백업합니다.${warning}`)) return
    action.run(async () => {
      await api.send('POST', '/admin/roster/apply', form(preview?.token))
      clearFile()
      setMessage('명단을 반영했습니다.')
      onApplied()
    })
  }

  return (
    <Card title="전체 명단 엑셀 등록">
      <div className="stack">
        <p className="muted small">첫 줄 제목에 학부 · 팀명 · 팀원 · 학번 · 팀순서가 있어야 합니다 (학과·과제명 등 다른 열은 무시). 학부별로 나눠 팀순서대로 등록합니다.</p>
        <div className="row">
          <input key={inputKey} type="file" accept=".xlsx" className="input"
            onChange={(e) => { setFile(e.target.files?.[0]); setPreview(undefined); setMessage('') }} />
          {file && <Button variant="ghost" aria-label="선택한 파일 취소" title="선택 취소" onClick={clearFile}>✕</Button>}
          <Button onClick={check} disabled={!file} busy={action.busy}>미리보기</Button>
        </div>
        <Alert>{action.error}</Alert>
        <Alert tone="success">{message}</Alert>

        {preview && (
          <>
            <div className="summary">
              {preview.fields.map((f) => (
                <div key={f.name} className="summary__item">
                  <span className="muted small">{f.name}</span>
                  <strong>{f.teams}팀 · {f.members}명</strong>
                </div>
              ))}
            </div>
            {problems.length > 0 && (
              <Alert>
                <strong>고쳐야 할 내용이 있어 반영할 수 없습니다.</strong>
                <ul>{problems.map((p) => <li key={p}>{p}</li>)}</ul>
              </Alert>
            )}
            {warnings.length > 0 && (
              <Alert tone="warning">
                <strong>확인해 주세요 (반영은 가능)</strong>
                <ul>{warnings.map((w) => <li key={w}>{w}</li>)}</ul>
              </Alert>
            )}
            {problems.length === 0 && teams.length + members.length === 0 && (
              <Alert tone="info">현재 명단과 같습니다. 바뀌는 내용이 없습니다.</Alert>
            )}
            {problems.length === 0 && teams.length + members.length > 0 && (
              <>
                <p>
                  팀 추가 {count(teams, 'add')} · 순서·학과 변경 {count(teams, 'update')} · 삭제 {count(teams, 'remove')} /
                  팀원 추가 {count(members, 'add')} · 이름 변경 {count(members, 'update')} · 삭제 {count(members, 'remove')}
                </p>
                <details>
                  <summary>바뀌는 내용 자세히 보기</summary>
                  {teams.length > 0 && (
                    <Table rows={teams} rowKey={(t) => t.action + t.field + t.name} columns={[
                      { header: '구분', cell: (t) => actionBadge[t.action] },
                      { header: '학부', cell: (t) => t.field },
                      { header: '팀', cell: (t) => t.name },
                      { header: '학과', cell: (t) => arrow(t.departmentBefore, t.departmentAfter) },
                      { header: '팀순서', cell: (t) => arrow(t.orderBefore, t.orderAfter) },
                    ]} />
                  )}
                  {members.length > 0 && (
                    <Table rows={members} rowKey={(m) => m.action + m.field + m.team + m.studentNo} columns={[
                      { header: '구분', cell: (m) => actionBadge[m.action] },
                      { header: '팀', cell: (m) => `${m.field} · ${m.team}` },
                      { header: '학번', cell: (m) => m.studentNo },
                      { header: '이름', cell: (m) => arrow(m.nameBefore, m.nameAfter) },
                      { header: '', cell: (m) => (m.judgeRemoved ? <Badge tone="warn">심사단 해제·점수 삭제</Badge> : '') },
                    ]} />
                  )}
                </details>
                <div className="row">
                  <Button onClick={approve} busy={action.busy}>승인하고 반영</Button>
                  <Button variant="ghost" onClick={clearFile}>취소</Button>
                </div>
              </>
            )}
          </>
        )}
      </div>
    </Card>
  )
}

function FieldRoster({ fieldId, onChanged }: { fieldId: number; onChanged: () => void }) {
  const roster = useLoad(() => api.get<RosterTeam[]>(`/admin/fields/${fieldId}/roster`), fieldId)
  const action = useAction()
  const [query, setQuery] = useState('')
  const [editing, setEditing] = useState<number>() // 학번·이름 고치는 중인 팀원
  const [adding, setAdding] = useState<number>() // 팀원을 추가하는 중인 팀

  if (!roster.data) return <Loading error={roster.error} />
  if (roster.data.length === 0) return <Alert tone="info">등록된 팀이 없습니다. 위에서 명단 엑셀을 올려 주세요.</Alert>

  // act는 확인을 모두 받은 뒤 실행하고 명단을 새로 고친다.
  const act = (path: string, body: unknown, ...confirms: string[]) => {
    if (!confirms.every((m) => confirm(m))) return
    action.run(() => api.send('POST', path, body)).then(() => {
      roster.reload()
      onChanged()
    })
  }

  const judgeActions = (m: RosterMember) => {
    const j = m.judge!
    return (
      <span className="roster__actions">
        {j.submitted && (
          <Button variant="ghost" onClick={() => act(`/admin/judges/${j.id}/unsubmit`, undefined,
            `${m.name}의 제출을 해제할까요? 다시 점수를 수정할 수 있게 됩니다.`)}>제출 해제</Button>
        )}
        <Button variant="ghost" onClick={() => act('/admin/judging/reset', { judgeId: j.id },
          `정말 ${m.name}의 평가를 초기화하시겠습니까?`, '초기화하면 되돌릴 수 없습니다. 진짜 초기화하시겠습니까?')}>평가 초기화</Button>
        <Button variant="ghost" onClick={() => act(`/admin/judges/${j.id}/release`, undefined,
          `${m.name}을(를) 심사단에서 해제할까요? 이 사람이 입력한 점수가 모두 지워지고, 다른 팀원이 로그인할 수 있게 됩니다.`,
          '해제하면 되돌릴 수 없습니다. 진짜 해제하시겠습니까?')}>심사단 해제</Button>
      </span>
    )
  }

  // 검색: 팀명·이름·학번 일부로 찾기 (띄어쓰기 무시)
  const key = (v: string) => v.replace(/\s/g, '').toLowerCase()
  const q = key(query)
  const matches = (m: RosterMember) => key(m.name).includes(q) || key(m.studentNo).includes(q)
  const teams = q ? roster.data.filter((t) => key(t.name).includes(q) || t.members.some(matches)) : roster.data
  const saved = () => {
    setEditing(undefined)
    setAdding(undefined)
    roster.reload()
    onChanged()
  }

  const remove = (m: RosterMember, team: RosterTeam) => {
    const warn = m.judge
      ? `${m.name}은(는) 심사단입니다. 명단에서 삭제하면 심사단 자리와 이 사람이 입력한 점수가 모두 지워집니다. 삭제할까요?`
      : `${team.name} 팀에서 ${m.name}(${m.studentNo})을(를) 명단에서 삭제할까요?`
    if (!confirm(warn) || !confirm('삭제하면 되돌릴 수 없습니다. 진짜 삭제하시겠습니까?')) return
    action.run(() => api.send('DELETE', `/admin/members/${m.id}`)).then(saved)
  }

  return (
    <Card title={`등록된 팀 ${roster.data.length}개`}>
      <Alert>{action.error}</Alert>
      <TextField label="찾기" placeholder="팀명, 이름, 학번" value={query} onChange={(e) => setQuery(e.target.value)} type="search" />
      {q && teams.length === 0 && <p className="muted small">찾는 팀·학생이 이 학부에 없습니다.</p>}
      <div className="roster">
        {teams.map((team) => (
          <div key={team.id} className="roster__team">
            <div className="roster__head">
              <span className="muted small">{team.order}</span>
              <strong>{team.name}</strong>
              <span className="muted small">{team.department || '학과 없음'}</span>
              <span className="muted small">팀원 {team.members.length}명 · 심사단 {team.members.filter((m) => m.judge).length}/2</span>
              {adding !== team.id && (
                <span className="roster__edit"><Button variant="ghost" onClick={() => setAdding(team.id)}>+ 팀원 추가</Button></span>
              )}
            </div>
            {adding === team.id && (
              <MemberForm path={`/admin/teams/${team.id}/members`} method="POST" submitLabel="추가"
                note={`${team.name} 팀에 추가합니다. 명단 엑셀을 다시 올리면 엑셀 내용으로 돌아가니 엑셀에도 넣어 두세요.`}
                onDone={saved} onCancel={() => setAdding(undefined)} />
            )}
            {team.members.map((m) => (
              <div key={m.id} className={m.judge ? 'roster__student roster__student--judge' : 'roster__student'}>
                <span>{m.name} <span className="muted small">{m.studentNo}</span></span>
                {m.judge && (
                  <span className="roster__badges">
                    <Badge tone="accent">심사단 {m.judge.slot}번</Badge>
                    {m.judge.submitted ? <Badge tone="good">제출</Badge> : <Badge>미제출</Badge>}
                  </span>
                )}
                {editing !== m.id && (
                  <span className="roster__edit">
                    <Button variant="ghost" onClick={() => setEditing(m.id)}>수정</Button>
                    <Button variant="ghost" onClick={() => remove(m, team)}>삭제</Button>
                  </span>
                )}
                {m.judge && judgeActions(m)}
                {editing === m.id && (
                  <MemberForm path={`/admin/members/${m.id}`} method="PATCH" submitLabel="저장" initial={m}
                    note="명단 엑셀을 다시 올리면 엑셀 내용으로 돌아갑니다. 엑셀도 함께 고쳐 두세요."
                    onDone={saved} onCancel={() => setEditing(undefined)} />
                )}
              </div>
            ))}
          </div>
        ))}
      </div>
    </Card>
  )
}

// MemberForm은 팀원 추가(POST)와 학번·이름 수정(PATCH)에 함께 쓴다. 심사단의 학번을 고쳐도 로그인·점수는 유지된다.
function MemberForm({ path, method, submitLabel, note, initial, onDone, onCancel }: {
  path: string
  method: 'POST' | 'PATCH'
  submitLabel: string
  note: string
  initial?: { studentNo: string; name: string }
  onDone: () => void
  onCancel: () => void
}) {
  const [studentNo, setStudentNo] = useState(initial?.studentNo ?? '')
  const [name, setName] = useState(initial?.name ?? '')
  const action = useAction()
  const changed = studentNo.trim() !== (initial?.studentNo ?? '') || name.trim() !== (initial?.name ?? '')

  const save = (e: FormEvent) => {
    e.preventDefault()
    action.run(() => api.send(method, path, { studentNo, name })).then((ok) => ok && onDone())
  }

  return (
    <form className="roster__editor stack" onSubmit={save}>
      <TextField label="학번" value={studentNo} onChange={(e) => setStudentNo(e.target.value)} inputMode="numeric" autoFocus />
      <TextField label="성명" value={name} onChange={(e) => setName(e.target.value)} />
      <p className="muted small">{note}</p>
      <Alert>{action.error}</Alert>
      <div className="row">
        <Button type="submit" disabled={!changed || !studentNo.trim() || !name.trim()} busy={action.busy}>{submitLabel}</Button>
        <Button type="button" variant="ghost" onClick={onCancel}>취소</Button>
      </div>
    </form>
  )
}
