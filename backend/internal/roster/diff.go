package roster

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"

	"github.com/jackc/pgx/v5"
)

const (
	actionAdd    = "add"
	actionUpdate = "update"
	actionRemove = "remove"
)

type TeamChange struct {
	Action      string `json:"action"`
	Field       string `json:"field"`
	Name        string `json:"name"`
	OrderBefore int    `json:"orderBefore,omitempty"`
	OrderAfter  int    `json:"orderAfter,omitempty"`
	DeptBefore  string `json:"departmentBefore,omitempty"`
	DeptAfter   string `json:"departmentAfter,omitempty"`
	id          int64
	deptID      int64
	key         teamKey
}

type MemberChange struct {
	Action       string `json:"action"`
	Field        string `json:"field"`
	Team         string `json:"team"`
	StudentNo    string `json:"studentNo"`
	NameBefore   string `json:"nameBefore,omitempty"`
	NameAfter    string `json:"nameAfter,omitempty"`
	JudgeRemoved bool   `json:"judgeRemoved"` // 심사단이던 팀원이 빠지면 심사단 자리와 점수가 함께 지워짐
	id           int64
	team         teamKey
}

type Diff struct {
	Teams   []TeamChange   `json:"teams"`
	Members []MemberChange `json:"members"`
}

// Token은 미리보기와 승인 사이에 명단이 바뀌지 않았는지 확인하는 값이다.
func (d Diff) Token() string {
	b, _ := json.Marshal(d)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

type dbTeam struct {
	id     int64
	order  int
	field  string
	deptID int64 // 학과가 없으면 0 (학과 저장 전에 올린 명단)
	dept   string
}

type dbMember struct {
	id      int64
	name    string
	isJudge bool
}

type memberKey struct {
	team teamKey
	no   string
}

// current는 DB에 있는 전체 명단이다.
type current struct {
	teams   map[teamKey]dbTeam
	members map[memberKey]dbMember
}

func loadCurrent(ctx context.Context, tx pgx.Tx, lock bool) (current, error) {
	cur := current{teams: map[teamKey]dbTeam{}, members: map[memberKey]dbMember{}}
	sql := `SELECT t.id, t.field_id, f.name, t.name, t.sort_order, COALESCE(d.id, 0), COALESCE(d.name, '')
		FROM teams t JOIN fields f ON f.id = t.field_id LEFT JOIN departments d ON d.id = t.department_id`
	if lock {
		sql += ` FOR UPDATE OF t`
	}
	rows, err := tx.Query(ctx, sql)
	if err != nil {
		return cur, err
	}
	var t dbTeam
	var k teamKey
	if _, err := pgx.ForEachRow(rows, []any{&t.id, &k.fieldID, &t.field, &k.name, &t.order, &t.deptID, &t.dept}, func() error {
		cur.teams[k] = t
		return nil
	}); err != nil {
		return cur, err
	}

	rows, err = tx.Query(ctx, `
		SELECT m.id, t.field_id, t.name, m.student_no, m.name, j.id IS NOT NULL
		FROM members m JOIN teams t ON t.id = m.team_id LEFT JOIN judges j ON j.member_id = m.id`)
	if err != nil {
		return cur, err
	}
	var m dbMember
	var mk memberKey
	_, err = pgx.ForEachRow(rows, []any{&m.id, &mk.team.fieldID, &mk.team.name, &mk.no, &m.name, &m.isJudge}, func() error {
		cur.members[mk] = m
		return nil
	})
	return cur, err
}

// computeDiff는 엑셀 명단을 DB 명단과 비교해 추가·수정·삭제할 항목을 정해진 순서로 만든다.
func computeDiff(cur current, rows []row) Diff {
	fieldName := map[int64]string{}
	wantTeams := map[teamKey]int{}
	wantDept := map[teamKey]row{}
	wantMembers := map[memberKey]string{}
	for _, r := range rows {
		k := teamKey{r.fieldID, r.team}
		fieldName[r.fieldID] = r.field
		wantTeams[k] = r.order
		wantDept[k] = r
		wantMembers[memberKey{k, r.studentNo}] = r.name
	}
	for k, t := range cur.teams {
		if _, ok := fieldName[k.fieldID]; !ok {
			fieldName[k.fieldID] = t.field
		}
	}

	var d Diff
	for k, order := range wantTeams {
		have, ok := cur.teams[k]
		want := wantDept[k]
		switch {
		case !ok:
			d.Teams = append(d.Teams, TeamChange{Action: actionAdd, Name: k.name, OrderAfter: order,
				DeptAfter: want.dept, deptID: want.deptID, key: k})
		case have.order != order || have.deptID != want.deptID:
			c := TeamChange{Action: actionUpdate, Name: k.name, OrderBefore: have.order, OrderAfter: order,
				deptID: want.deptID, id: have.id, key: k}
			if have.deptID != want.deptID {
				c.DeptBefore, c.DeptAfter = have.dept, want.dept
			}
			d.Teams = append(d.Teams, c)
		}
	}
	for k, have := range cur.teams {
		if _, ok := wantTeams[k]; !ok {
			d.Teams = append(d.Teams, TeamChange{Action: actionRemove, Name: k.name, OrderBefore: have.order,
				DeptBefore: have.dept, id: have.id, key: k})
		}
	}

	for k, name := range wantMembers {
		have, ok := cur.members[k]
		switch {
		case !ok:
			d.Members = append(d.Members, MemberChange{Action: actionAdd, Team: k.team.name, StudentNo: k.no, NameAfter: name, team: k.team})
		case have.name != name:
			d.Members = append(d.Members, MemberChange{Action: actionUpdate, Team: k.team.name, StudentNo: k.no,
				NameBefore: have.name, NameAfter: name, id: have.id, team: k.team})
		}
	}
	for k, have := range cur.members {
		if _, ok := wantMembers[k]; !ok {
			d.Members = append(d.Members, MemberChange{Action: actionRemove, Team: k.team.name, StudentNo: k.no,
				NameBefore: have.name, JudgeRemoved: have.isJudge, id: have.id, team: k.team})
		}
	}

	for i := range d.Teams {
		d.Teams[i].Field = fieldName[d.Teams[i].key.fieldID]
	}
	for i := range d.Members {
		d.Members[i].Field = fieldName[d.Members[i].team.fieldID]
	}
	order := func(k teamKey) int { return cmp.Or(wantTeams[k], cur.teams[k].order) }
	slices.SortFunc(d.Teams, func(a, b TeamChange) int {
		return cmp.Or(cmp.Compare(a.key.fieldID, b.key.fieldID), cmp.Compare(order(a.key), order(b.key)), cmp.Compare(a.Name, b.Name))
	})
	slices.SortFunc(d.Members, func(a, b MemberChange) int {
		return cmp.Or(cmp.Compare(a.team.fieldID, b.team.fieldID), cmp.Compare(order(a.team), order(b.team)),
			cmp.Compare(a.Team, b.Team), cmp.Compare(a.StudentNo, b.StudentNo))
	})
	return d
}

// apply는 Diff를 DB에 반영한다. 팀을 먼저 만들고, 팀원을 바꾼 뒤, 없어진 팀을 지운다.
func apply(ctx context.Context, tx pgx.Tx, cur current, d Diff) error {
	teamIDs := map[teamKey]int64{}
	for k, t := range cur.teams {
		teamIDs[k] = t.id
	}

	for _, c := range d.Teams {
		var err error
		switch c.Action {
		case actionAdd:
			var id int64
			err = tx.QueryRow(ctx, `INSERT INTO teams (field_id, department_id, name, sort_order) VALUES ($1, $2, $3, $4) RETURNING id`,
				c.key.fieldID, c.deptID, c.Name, c.OrderAfter).Scan(&id)
			teamIDs[c.key] = id
		case actionUpdate:
			_, err = tx.Exec(ctx, `UPDATE teams SET sort_order = $1, department_id = $2, updated_at = now() WHERE id = $3`,
				c.OrderAfter, c.deptID, c.id)
		}
		if err != nil {
			return err
		}
	}

	for _, c := range d.Members {
		var err error
		switch c.Action {
		case actionRemove:
			_, err = tx.Exec(ctx, `DELETE FROM members WHERE id = $1`, c.id) // 심사단·점수도 함께 삭제 (CASCADE)
		case actionUpdate:
			_, err = tx.Exec(ctx, `UPDATE members SET name = $1 WHERE id = $2`, c.NameAfter, c.id)
		case actionAdd:
			_, err = tx.Exec(ctx, `INSERT INTO members (team_id, student_no, name) VALUES ($1, $2, $3)`,
				teamIDs[c.team], c.StudentNo, c.NameAfter)
		}
		if err != nil {
			return err
		}
	}

	for _, c := range d.Teams {
		if c.Action == actionRemove {
			if _, err := tx.Exec(ctx, `DELETE FROM teams WHERE id = $1`, c.id); err != nil {
				return err
			}
		}
	}

	return dropOwnTeamScores(ctx, tx)
}

// dropOwnTeamScores는 명단이 바뀌어 심사단이 평가하던 팀의 팀원이 되었으면 그 점수를 지운다 (본인 팀은 평가 불가).
func dropOwnTeamScores(ctx context.Context, tx pgx.Tx) error {
	_, err := tx.Exec(ctx, `
		DELETE FROM evaluations e USING judges j, members m
		WHERE e.judge_id = j.id AND m.team_id = e.team_id AND m.student_no = j.student_no`)
	return err
}
