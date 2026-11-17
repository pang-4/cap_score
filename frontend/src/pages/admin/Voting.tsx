import { useState } from 'react'

import { Alert, Button, Card, Checkbox, Loading, Table } from '../../components/ui'
import { api } from '../../lib/api'
import { groupByField, rankLabel } from '../../lib/format'
import { useAction, useLoad } from '../../lib/hooks'
import type { TeamVotes, VoteResults } from '../../lib/types'

export function Voting() {
  const votes = useLoad(() => api.get<VoteResults>('/admin/voting/results'))
  const v = votes.data
  if (!v) return <Loading error={votes.error} />

  return (
    <div className="stack">
      <Card title={`온라인 투표 결과 · 투표자 ${v.voters}명`}
        actions={<Button variant="ghost" onClick={votes.reload}>새로 고침</Button>}>
        <p className="muted small">순위: 1위 표 → 2위 표 → 3위 표 수. 모두 같으면 공동 순위. 결과는 관리자에게만 보입니다.</p>
        <ExportBox fields={groupByField(v.teams).map((f) => ({ id: f.id, name: f.name }))} />
      </Card>

      <div className="grid-2">
        {groupByField(v.teams).map((field) => (
          <Card key={field.id} title={field.name}>
            <Podium teams={field.rows.filter((t) => t.rank <= 3 && t.total > 0)} />
            <Table rows={field.rows} rowKey={(t) => t.teamId} columns={[
              { header: '순위', cell: (t) => rankLabel(t.rank, t.tied) },
              { header: '학과', cell: (t) => t.department || '-' },
              { header: '팀', cell: (t) => t.teamName },
              { header: '1위', align: 'right', cell: (t) => <VoteBar value={t.first} max={field.rows[0]?.first || 1} /> },
              { header: '2위', align: 'right', cell: (t) => t.second },
              { header: '3위', align: 'right', cell: (t) => t.third },
              { header: '합계', align: 'right', cell: (t) => t.total },
            ]} />
          </Card>
        ))}
      </div>
    </div>
  )
}

function Podium({ teams }: { teams: TeamVotes[] }) {
  if (teams.length === 0) return <p className="muted small">아직 투표가 없습니다.</p>
  return (
    <ol className="podium">
      {teams.map((t) => (
        <li key={t.teamId}>
          <span className="podium__rank">{t.rank}위</span>
          <strong>{t.teamName}</strong>
          <span className="muted small">{rankLabel(t.rank, t.tied)} · 1위 {t.first}표 · 2위 {t.second}표 · 3위 {t.third}표</span>
        </li>
      ))}
    </ol>
  )
}

function VoteBar({ value, max }: { value: number; max: number }) {
  return (
    <span className="vote-bar">
      <span className="vote-bar__fill" style={{ width: `${(value / max) * 100}%` }} />
      <span className="vote-bar__value">{value}</span>
    </span>
  )
}

// ExportBox는 내려받을 내용(투표 결과·투표자 명단)과 학부를 체크해서 엑셀·PDF로 받는다.
function ExportBox({ fields }: { fields: { id: number; name: string }[] }) {
  const [results, setResults] = useState(true)
  const [voters, setVoters] = useState(true)
  const [picked, setPicked] = useState<number[]>(() => fields.map((f) => f.id))
  const action = useAction()
  const ready = voters || (results && picked.length > 0)

  const toggle = (id: number, on: boolean) => setPicked(on ? [...picked, id] : picked.filter((p) => p !== id))

  const download = (format: 'xlsx' | 'pdf') => {
    const query = new URLSearchParams()
    if (results && picked.length > 0) {
      query.append('part', 'results')
      picked.forEach((id) => query.append('field', String(id)))
    }
    if (voters) query.append('part', 'voters')
    const name = results && picked.length > 0 ? '온라인투표결과' : '온라인투표_투표자명단'
    action.run(() => api.download(`/admin/voting/export/${format}?${query}`, `${name}.${format}`))
  }

  return (
    <div className="export-box">
      <span className="export-box__label">내려받을 내용</span>
      <div className="row">
        <Checkbox label="학부별 투표 결과" checked={results} onChange={setResults} />
        <Checkbox label="투표자 명단" checked={voters} onChange={setVoters} />
      </div>
      {results && (
        <>
          <span className="export-box__label">투표 결과에 넣을 학부</span>
          <div className="row">
            {fields.map((f) => (
              <Checkbox key={f.id} label={f.name} checked={picked.includes(f.id)} onChange={(on) => toggle(f.id, on)} />
            ))}
          </div>
        </>
      )}
      <Alert>{action.error}</Alert>
      <div className="export-box__buttons">
        <Button disabled={!ready} busy={action.busy} onClick={() => download('xlsx')}>엑셀로 받기</Button>
        <Button disabled={!ready} busy={action.busy} onClick={() => download('pdf')}>PDF로 받기</Button>
      </div>
      {!ready && <span className="muted small">내려받을 내용을 하나 이상 고르세요.</span>}
    </div>
  )
}
