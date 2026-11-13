import type { Status } from './types'

export const statusLabel: Record<Status, string> = { ready: '시작 전', open: '진행 중', closed: '종료' }

export function rankLabel(rank: number, tied: boolean) {
  return tied ? `공동 ${rank}위` : `${rank}위`
}

// groupByField는 분야 순서를 유지하며 행을 분야별로 묶는다.
export function groupByField<T extends { fieldId: number; fieldName: string }>(rows: T[]) {
  const groups: { id: number; name: string; rows: T[] }[] = []
  for (const row of rows) {
    let group = groups.find((g) => g.id === row.fieldId)
    if (!group) {
      group = { id: row.fieldId, name: row.fieldName, rows: [] }
      groups.push(group)
    }
    group.rows.push(row)
  }
  return groups
}
