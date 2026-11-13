import { Alert, Badge, Button, Card, Loading, Progress, Table } from '../../components/ui'
import { api } from '../../lib/api'
import { groupByField, rankLabel } from '../../lib/format'
import { useAction, useLoad } from '../../lib/hooks'
import type { AdminState, Results as ResultsData } from '../../lib/types'

export function Results() {
  const results = useLoad(() => api.get<ResultsData>('/admin/results'))
  const state = useLoad(() => api.get<AdminState>('/admin/state'))
  const action = useAction()
  const r = results.data
  const finalized = state.data?.finalized

  const toggleFinal = () => {
    const message = finalized
      ? '결과 확정을 해제할까요? 해제하면 점수·명단을 다시 바꿀 수 있습니다.'
      : '결과를 확정할까요? 확정하면 점수 변경, 평가 초기화, 명단 수정이 모두 막힙니다.'
    if (!confirm(message)) return
    action.run(() => api.send('POST', finalized ? '/admin/results/unfinalize' : '/admin/results/finalize').then(state.reload))
  }

  if (!r) return <Loading error={results.error} />
  return (
    <div className="stack">
      <Card title={<>학생 심사 결과 {finalized ? <Badge tone="good">확정됨</Badge> : <Badge>확정 전</Badge>}</>}
        actions={<>
          <Button variant="secondary" onClick={() => api.download('/admin/results/export/xlsx', '학생심사결과.xlsx')}>엑셀</Button>
          <Button variant="secondary" onClick={() => api.download('/admin/results/export/pdf', '학생심사결과.pdf')}>PDF</Button>
          <Button variant={finalized ? 'ghost' : 'primary'} busy={action.busy} onClick={toggleFinal}>
            {finalized ? '확정 해제' : '결과 확정'}
          </Button>
        </>}>
        <Alert>{action.error}</Alert>
        <div className="summary">
          {r.submissions.map((f) => (
            <div key={f.name} className="summary__item">
              <span className="muted small">{f.name} 제출 건수</span>
              <Progress value={f.submitted} max={f.students} label={`${f.submitted} / ${f.students}명`} />
            </div>
          ))}
        </div>
        <p className="muted small">평균은 제출된 평가 중 세 항목을 모두 입력한 것만 계산합니다. 순위: 평균 → 누적 총점, 둘 다 같으면 공동 순위.</p>
      </Card>

      {groupByField(r.teams).map((field) => (
        <Card key={field.id} title={field.name}>
          <Table rows={field.rows} rowKey={(t) => t.teamId} rowClass={(t) => (t.tied ? 'row--tied' : '')} columns={[
            { header: '순위', cell: (t) => rankLabel(t.rank, t.tied) },
            { header: '작품', cell: (t) => <><strong>{t.projectTitle}</strong><br /><span className="muted small">{t.teamName}</span></> },
            { header: '평균', align: 'right', cell: (t) => (t.average === null ? '-' : t.average.toFixed(2)) },
            { header: '누적 총점', align: 'right', cell: (t) => t.total },
            { header: '평가 인원', align: 'right', cell: (t) => `${t.count} / ${t.maxCount}` },
          ]} />
          {field.rows.some((t) => t.tied) && <p className="muted small">공동 순위가 있습니다. 실제 점수를 보고 최종 순위를 정해 주세요.</p>}
        </Card>
      ))}
    </div>
  )
}
