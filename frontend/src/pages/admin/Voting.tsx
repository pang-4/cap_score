import { useState, type FormEvent } from 'react'

import { Alert, Button, Card, Checkbox, Loading, Table, TextField } from '../../components/ui'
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
        <p className="muted small">순위: 점수 = 1위 표 × 3점 + 2위 표 × 2점 + 3위 표 × 1점, 점수 높은 순. 점수가 같으면 공동 순위. 결과는 관리자에게만 보입니다.</p>
        <ExportBox fields={groupByField(v.teams).map((f) => ({ id: f.id, name: f.name }))} />
      </Card>

      <VoterSearch />

      <div className="grid-2">
        {groupByField(v.teams).map((field) => (
          <Card key={field.id} title={field.name}>
            <Podium teams={field.rows.filter((t) => t.rank <= 3 && t.total > 0)} />
            <Table rows={field.rows} rowKey={(t) => t.teamId} columns={[
              { header: '순위', cell: (t) => rankLabel(t.rank, t.tied) },
              { header: '학과', cell: (t) => t.department || '-' },
              { header: '팀', cell: (t) => t.teamName },
              { header: '점수', align: 'right', cell: (t) => <VoteBar value={t.score} max={field.rows[0]?.score || 1} /> },
              { header: '1위', align: 'right', cell: (t) => t.first },
              { header: '2위', align: 'right', cell: (t) => t.second },
              { header: '3위', align: 'right', cell: (t) => t.third },
              { header: '표 합계', align: 'right', cell: (t) => t.total },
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
          <span className="muted small">{rankLabel(t.rank, t.tied)} · {t.score}점 · 1위 {t.first}표 · 2위 {t.second}표 · 3위 {t.third}표</span>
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

type Voter = { id: string; name: string; group: string; dept: string; at: string }

// VoterSearch는 어떤 사람이 이미 투표했는지 학번·사번, 이름, 업체명 일부로 확인한다 (띄어쓰기·하이픈·대소문자 무시).
function VoterSearch() {
  const [query, setQuery] = useState('')
  const [result, setResult] = useState<{ query: string; voters: Voter[] }>()
  const action = useAction()

  const search = (e: FormEvent) => {
    e.preventDefault()
    const q = query.trim()
    action.run(async () => {
      const voters = await api.get<Voter[] | null>(`/admin/voting/voters?q=${encodeURIComponent(q)}`)
      setResult({ query: q, voters: voters ?? [] })
    })
  }

  return (
    <Card title="투표자 찾기">
      <form className="stack" onSubmit={search}>
        <p className="muted small">이미 투표했는지 확인합니다. 학번·사번, 이름, 업체명의 일부만 넣어도 됩니다 (최근 투표 순 최대 30명).</p>
        <div className="row" style={{ alignItems: 'flex-end' }}>
          <TextField label="학번·이름·업체명" value={query} onChange={(e) => setQuery(e.target.value)} type="search" />
          <Button type="submit" disabled={!query.trim()} busy={action.busy}>찾기</Button>
        </div>
        <Alert>{action.error}</Alert>
        {result && (result.voters.length === 0
          ? <Alert tone="info">“{result.query}”(으)로 투표한 기록이 없습니다.</Alert>
          : <Table rows={result.voters} rowKey={(r) => r.id + r.name + r.at} columns={[
              { header: '학번·사번·업체명', cell: (r) => r.id },
              { header: '이름', cell: (r) => r.name },
              { header: '소속', cell: (r) => r.group },
              { header: '학과·부서', cell: (r) => r.dept },
              { header: '투표 시각', cell: (r) => r.at },
            ]} />)}
      </form>
    </Card>
  )
}
