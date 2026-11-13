import { Button, Card, Loading, Table } from '../../components/ui'
import { api } from '../../lib/api'
import { groupByField, rankLabel } from '../../lib/format'
import { useLoad } from '../../lib/hooks'
import type { TeamVotes, VoteResults } from '../../lib/types'

const medals = ['🥇', '🥈', '🥉']

export function Voting() {
  const votes = useLoad(() => api.get<VoteResults>('/admin/voting/results'))
  const v = votes.data
  if (!v) return <Loading error={votes.error} />

  return (
    <div className="stack">
      <Card title={`온라인 투표 결과 · 투표자 ${v.voters}명`}
        actions={<>
          <Button variant="ghost" onClick={votes.reload}>새로 고침</Button>
          <Button variant="secondary" onClick={() => api.download('/admin/voting/export/xlsx', '온라인투표결과.xlsx')}>엑셀</Button>
          <Button variant="secondary" onClick={() => api.download('/admin/voting/export/pdf', '온라인투표결과.pdf')}>PDF</Button>
        </>}>
        <p className="muted small">순위: 1위 표 → 2위 표 → 3위 표 수. 모두 같으면 공동 순위. 결과는 관리자에게만 보입니다.</p>
      </Card>

      <div className="grid-2">
        {groupByField(v.teams).map((field) => (
          <Card key={field.id} title={field.name}>
            <Podium teams={field.rows.filter((t) => t.rank <= 3 && t.total > 0)} />
            <Table rows={field.rows} rowKey={(t) => t.teamId} columns={[
              { header: '순위', cell: (t) => rankLabel(t.rank, t.tied) },
              { header: '작품', cell: (t) => t.projectTitle },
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
          <span aria-hidden>{medals[t.rank - 1]}</span>
          <strong>{t.projectTitle}</strong>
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
