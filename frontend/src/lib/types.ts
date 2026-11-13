// 서버 응답 모양 (backend/README.md의 API 표와 같다)

export type Role = 'admin' | 'student'
export type Status = 'ready' | 'open' | 'closed'

export type Session = { role: Role; name: string; mustChangePassword: boolean }

export type Scores = {
  creativity: number | null
  technical: number | null
  feasibility: number | null
}

export type TargetTeam = Scores & {
  id: number
  name: string
  projectTitle: string
  status: 'complete' | 'partial' | 'empty'
}

export type JudgingSheet = {
  judging: Status
  finalized: boolean
  field: string
  submitted: boolean
  completed: number
  teams: TargetTeam[]
}

export type AdminState = { judging: Status; voting: Status; finalized: boolean }

export type FieldSummary = { id: number; name: string; teams: number; students: number }

export type RosterStudent = {
  id: number
  studentNo: string
  name: string
  submitted: boolean
  mustChangePassword: boolean
}

export type RosterTeam = { id: number; name: string; projectTitle: string; students: RosterStudent[] }

export type ChangeAction = 'add' | 'update' | 'remove'

export type TeamChange = { action: ChangeAction; name: string; projectBefore?: string; projectAfter?: string }

export type StudentChange = {
  action: ChangeAction
  studentNo: string
  nameBefore?: string
  nameAfter?: string
  teamBefore?: string
  teamAfter?: string
  scoresDeleted: boolean
}

export type RosterPreview = {
  problems: string[] | null
  diff: { teams: TeamChange[] | null; students: StudentChange[] | null }
  token?: string
}

export type TeamProgress = {
  fieldId: number
  fieldName: string
  teamId: number
  teamName: string
  members: number
  submitted: number
}

type FieldTeam = { fieldId: number; fieldName: string; teamId: number; teamName: string; projectTitle: string }

export type TeamResult = FieldTeam & {
  average: number | null
  total: number
  count: number
  maxCount: number
  rank: number
  tied: boolean
}

export type Submission = { name: string; submitted: number; students: number }

export type Results = { teams: TeamResult[]; submissions: Submission[] }

export type TeamVotes = FieldTeam & {
  first: number
  second: number
  third: number
  total: number
  rank: number
  tied: boolean
}

export type VoteResults = { voters: number; teams: TeamVotes[] }

export type VoteOptions = {
  voting: Status
  fields: {
    id: number
    name: string
    departments: { id: number; name: string }[]
    teams: { id: number; name: string; projectTitle: string }[]
  }[]
}
