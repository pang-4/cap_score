// 서버 응답 모양 (backend/README.md의 API 표와 같다)

export type Role = 'admin' | 'student'
export type Status = 'ready' | 'open' | 'closed'

export type Session = { role: Role; name: string; team?: string }

export type Scores = {
  creativity: number | null
  technical: number | null
  feasibility: number | null
}

export type TargetTeam = Scores & {
  id: number
  name: string
  status: 'complete' | 'partial' | 'empty'
}

export type JudgingSheet = {
  judging: Status
  finalized: boolean
  field: string
  team: string
  submitted: boolean
  completed: number
  teams: TargetTeam[]
}

export type AdminState = { judging: Status; voting: Status; finalized: boolean }

export type FieldSummary = { id: number; name: string; teams: number; members: number; judges: number }

export type RosterMember = {
  id: number
  studentNo: string
  name: string
  judge: { id: number; slot: number; submitted: boolean } | null
}

export type RosterTeam = { id: number; name: string; order: number; department: string; members: RosterMember[] }

export type ChangeAction = 'add' | 'update' | 'remove'

export type TeamChange = {
  action: ChangeAction
  field: string
  name: string
  orderBefore?: number
  orderAfter?: number
  departmentBefore?: string
  departmentAfter?: string
}

export type MemberChange = {
  action: ChangeAction
  field: string
  team: string
  studentNo: string
  nameBefore?: string
  nameAfter?: string
  judgeRemoved: boolean
}

export type RosterPreview = {
  problems: string[] | null
  warnings: string[] | null
  fields: { name: string; teams: number; members: number }[]
  diff: { teams: TeamChange[] | null; members: MemberChange[] | null }
  token?: string
}

export type TeamProgress = {
  fieldId: number
  fieldName: string
  teamId: number
  teamName: string
  seats: number
  judges: number
  submitted: number
}

type FieldTeam = { fieldId: number; fieldName: string; teamId: number; teamName: string; department: string }

export type TeamResult = FieldTeam & {
  average: number | null
  total: number
  count: number
  maxCount: number
  rank: number
  tied: boolean
}

export type Submission = { name: string; submitted: number; seats: number }

export type Results = { teams: TeamResult[]; submissions: Submission[] }

export type TeamVotes = FieldTeam & {
  first: number
  second: number
  third: number
  total: number
  score: number // 1위 3점 + 2위 2점 + 3위 1점
  rank: number
  tied: boolean
}

export type VoteResults = { voters: number; teams: TeamVotes[] }

// 로그인·투표 화면이 같이 쓰는 공개 목록 (팀원 정보는 없음)
export type Options = {
  judging: Status
  voting: Status
  fields: {
    id: number
    name: string
    departments: { id: number; name: string }[]
    teams: { id: number; name: string; departmentId: number | null }[]
  }[]
}
