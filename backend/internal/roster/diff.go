package roster

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"

	"github.com/jackc/pgx/v5"
)

const (
	actionAdd    = "add"
	actionUpdate = "update"
	actionRemove = "remove"
)

type TeamChange struct {
	Action        string `json:"action"`
	Name          string `json:"name"`
	ProjectBefore string `json:"projectBefore,omitempty"`
	ProjectAfter  string `json:"projectAfter,omitempty"`
	id            int64
}

type StudentChange struct {
	Action        string `json:"action"`
	StudentNo     string `json:"studentNo"`
	NameBefore    string `json:"nameBefore,omitempty"`
	NameAfter     string `json:"nameAfter,omitempty"`
	TeamBefore    string `json:"teamBefore,omitempty"`
	TeamAfter     string `json:"teamAfter,omitempty"`
	ScoresDeleted bool   `json:"scoresDeleted"` // 팀이 바뀌거나 삭제되면 그 학생이 입력한 점수가 지워짐
	id            int64
}

type Diff struct {
	Teams    []TeamChange    `json:"teams"`
	Students []StudentChange `json:"students"`
}

// Token은 미리보기와 승인 사이에 명단이 바뀌지 않았는지 확인하는 값이다.
func (d Diff) Token() string {
	b, _ := json.Marshal(d)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

type dbTeam struct {
	id      int64
	project string
}

type dbStudent struct {
	id         int64
	name, team string
}

// current는 DB에 있는 한 분야의 명단이다.
type current struct {
	teams    map[string]dbTeam
	students map[string]dbStudent
}

func loadCurrent(ctx context.Context, q pgx.Tx, fieldID int64, lock bool) (current, error) {
	cur := current{teams: map[string]dbTeam{}, students: map[string]dbStudent{}}
	sql := `SELECT id, name, project_title FROM teams WHERE field_id = $1`
	if lock {
		sql += ` FOR UPDATE`
	}
	rows, err := q.Query(ctx, sql, fieldID)
	if err != nil {
		return cur, err
	}
	var id int64
	var name, project string
	if _, err := pgx.ForEachRow(rows, []any{&id, &name, &project}, func() error {
		cur.teams[name] = dbTeam{id: id, project: project}
		return nil
	}); err != nil {
		return cur, err
	}

	rows, err = q.Query(ctx, `
		SELECT s.id, s.student_no, s.name, t.name
		FROM students s JOIN teams t ON t.id = s.team_id
		WHERE t.field_id = $1`, fieldID)
	if err != nil {
		return cur, err
	}
	var no, team string
	_, err = pgx.ForEachRow(rows, []any{&id, &no, &name, &team}, func() error {
		cur.students[no] = dbStudent{id: id, name: name, team: team}
		return nil
	})
	return cur, err
}

// takenElsewhere는 다른 분야에 등록된 학번 목록이다.
func takenElsewhere(ctx context.Context, q pgx.Tx, fieldID int64) (map[string]bool, error) {
	rows, err := q.Query(ctx, `
		SELECT s.student_no FROM students s JOIN teams t ON t.id = s.team_id WHERE t.field_id <> $1`, fieldID)
	if err != nil {
		return nil, err
	}
	nos, err := pgx.CollectRows(rows, pgx.RowTo[string])
	taken := make(map[string]bool, len(nos))
	for _, no := range nos {
		taken[no] = true
	}
	return taken, err
}

// computeDiff는 엑셀 명단을 DB 명단과 비교해 추가·수정·삭제할 항목을 정해진 순서로 만든다.
func computeDiff(cur current, rows []row) Diff {
	wantTeams := map[string]string{}
	wantStudents := map[string]row{}
	for _, r := range rows {
		wantTeams[r.team] = r.project
		wantStudents[r.studentNo] = r
	}

	var d Diff
	for _, name := range sortedKeys(wantTeams) {
		have, ok := cur.teams[name]
		switch {
		case !ok:
			d.Teams = append(d.Teams, TeamChange{Action: actionAdd, Name: name, ProjectAfter: wantTeams[name]})
		case have.project != wantTeams[name]:
			d.Teams = append(d.Teams, TeamChange{Action: actionUpdate, Name: name, id: have.id,
				ProjectBefore: have.project, ProjectAfter: wantTeams[name]})
		}
	}
	for _, name := range sortedKeys(cur.teams) {
		if _, ok := wantTeams[name]; !ok {
			d.Teams = append(d.Teams, TeamChange{Action: actionRemove, Name: name, id: cur.teams[name].id,
				ProjectBefore: cur.teams[name].project})
		}
	}

	for _, no := range sortedKeys(wantStudents) {
		want := wantStudents[no]
		have, ok := cur.students[no]
		switch {
		case !ok:
			d.Students = append(d.Students, StudentChange{Action: actionAdd, StudentNo: no,
				NameAfter: want.name, TeamAfter: want.team})
		case have.name != want.name || have.team != want.team:
			d.Students = append(d.Students, StudentChange{Action: actionUpdate, StudentNo: no, id: have.id,
				NameBefore: have.name, NameAfter: want.name, TeamBefore: have.team, TeamAfter: want.team,
				ScoresDeleted: have.team != want.team})
		}
	}
	for _, no := range sortedKeys(cur.students) {
		if _, ok := wantStudents[no]; !ok {
			have := cur.students[no]
			d.Students = append(d.Students, StudentChange{Action: actionRemove, StudentNo: no, id: have.id,
				NameBefore: have.name, TeamBefore: have.team, ScoresDeleted: true})
		}
	}
	return d
}

// apply는 Diff를 DB에 반영한다. 학생이 옮겨 간 뒤에 팀을 지워야 하므로 순서가 중요하다.
func apply(ctx context.Context, tx pgx.Tx, fieldID int64, cur current, d Diff, initialHash string) error {
	teamIDs := map[string]int64{}
	for name, t := range cur.teams {
		teamIDs[name] = t.id
	}

	for _, c := range d.Teams {
		var err error
		switch c.Action {
		case actionAdd:
			var id int64
			err = tx.QueryRow(ctx, `
				INSERT INTO teams (field_id, name, project_title) VALUES ($1, $2, $3) RETURNING id`,
				fieldID, c.Name, c.ProjectAfter).Scan(&id)
			teamIDs[c.Name] = id
		case actionUpdate:
			_, err = tx.Exec(ctx, `UPDATE teams SET project_title = $1, updated_at = now() WHERE id = $2`,
				c.ProjectAfter, c.id)
		}
		if err != nil {
			return err
		}
	}

	for _, c := range d.Students {
		var err error
		switch c.Action {
		case actionRemove:
			_, err = tx.Exec(ctx, `DELETE FROM students WHERE id = $1`, c.id)
		case actionUpdate:
			_, err = tx.Exec(ctx, `UPDATE students SET name = $1, team_id = $2, updated_at = now() WHERE id = $3`,
				c.NameAfter, teamIDs[c.TeamAfter], c.id)
			if err == nil && c.ScoresDeleted {
				err = clearScores(ctx, tx, c.id)
			}
		case actionAdd:
			_, err = tx.Exec(ctx, `
				INSERT INTO students (student_no, name, team_id, password_hash) VALUES ($1, $2, $3, $4)`,
				c.StudentNo, c.NameAfter, teamIDs[c.TeamAfter], initialHash)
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
	return nil
}

// clearScores는 학생이 입력한 점수를 지우고 제출 상태를 되돌린다 (심사자 교체·팀 이동 시).
func clearScores(ctx context.Context, tx pgx.Tx, studentID int64) error {
	if _, err := tx.Exec(ctx, `DELETE FROM evaluations WHERE student_id = $1`, studentID); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `UPDATE students SET submitted_at = NULL WHERE id = $1`, studentID)
	return err
}
