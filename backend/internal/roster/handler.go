// Package roster는 관리자의 명단 관리(전체 명단 엑셀 업로드 → 학부별 자동 등록, 분야별 명단 보기)를 담당한다.
package roster

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"simsa/internal/auth"
	"simsa/internal/export"
	"simsa/internal/httpx"
	"simsa/internal/ops"
)

const maxUploadBytes = 5 << 20

type Handler struct {
	db  *pgxpool.Pool
	ops *ops.Runner
}

func NewHandler(db *pgxpool.Pool, runner *ops.Runner) *Handler {
	return &Handler{db: db, ops: runner}
}

func (h *Handler) Routes(mux *http.ServeMux, a *auth.Handler) {
	admin := func(fn http.HandlerFunc) http.HandlerFunc { return a.Require(fn, auth.RoleAdmin) }
	mux.HandleFunc("GET /api/admin/roster/template.xlsx", admin(h.template))
	mux.HandleFunc("POST /api/admin/roster/preview", admin(h.preview))
	mux.HandleFunc("POST /api/admin/roster/apply", admin(h.apply))
	mux.HandleFunc("GET /api/admin/fields", admin(h.fields))
	mux.HandleFunc("GET /api/admin/fields/{fieldId}/roster", admin(h.roster))
	mux.HandleFunc("PATCH /api/admin/members/{id}", admin(h.editMember))
	mux.HandleFunc("POST /api/admin/teams/{teamId}/members", admin(h.addMember))
	mux.HandleFunc("DELETE /api/admin/members/{id}", admin(h.removeMember))
}

// readMember는 학번·이름 입력을 정리하고 검사한다.
func readMember(w http.ResponseWriter, r *http.Request) (memberEdit, bool) {
	var req memberEdit
	if !httpx.ReadJSON(w, r, &req) {
		return req, false
	}
	req.StudentNo, req.Name = httpx.CleanID(req.StudentNo), httpx.CleanText(req.Name)
	switch {
	case req.StudentNo == "" || req.Name == "":
		httpx.Fail(w, httpx.BadRequest("학번과 이름을 모두 입력하세요."))
		return req, false
	case utf8.RuneCountInString(req.StudentNo) > maxCellLen || utf8.RuneCountInString(req.Name) > maxCellLen:
		httpx.Fail(w, httpx.BadRequest("글자 수가 너무 많습니다."))
		return req, false
	}
	return req, true
}

// lockRoster는 결과 확정 전인지 확인한다 (확정 후에는 명단을 바꿀 수 없음).
func lockRoster(ctx context.Context, tx pgx.Tx) error {
	st, err := ops.LockState(ctx, tx)
	if err != nil {
		return err
	}
	return st.RequireNotFinalized()
}

// addMember는 명단에 없던 팀원을 팀에 추가한다.
func (h *Handler) addMember(w http.ResponseWriter, r *http.Request) {
	teamID, err := httpx.PathID(r, "teamId")
	if err != nil {
		httpx.Fail(w, err)
		return
	}
	req, ok := readMember(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	detail := map[string]any{"teamId": teamID, "member": req}
	err = h.ops.Tx(ctx, auth.SessionFrom(ctx).Actor(), "member.add", detail, func(tx pgx.Tx) error {
		if err := lockRoster(ctx, tx); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `INSERT INTO members (team_id, student_no, name) SELECT id, $2, $3 FROM teams WHERE id = $1`,
			teamID, req.StudentNo, req.Name)
		switch {
		case ops.IsUniqueViolation(err, "members_team_id_student_no_key"):
			return httpx.Conflict("이 팀에 이미 있는 학번입니다.")
		case err != nil:
			return err
		case tag.RowsAffected() == 0:
			return httpx.NotFound("팀을 찾을 수 없습니다. 명단을 새로 고쳐 보세요.")
		}
		return dropOwnTeamScores(ctx, tx) // 같은 학부 다른 팀 심사단이 이 팀을 평가했으면 그 점수는 지움
	})
	httpx.Done(w, err)
}

// removeMember는 팀원을 명단에서 뺀다. 심사단이면 심사단 자리·점수·로그인도 함께 지워진다 (CASCADE). 지우기 전 자동 백업.
func (h *Handler) removeMember(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.PathID(r, "id")
	if err != nil {
		httpx.Fail(w, err)
		return
	}
	ctx := r.Context()
	detail := map[string]any{"memberId": id}
	err = h.ops.BackupTx(ctx, auth.SessionFrom(ctx).Actor(), "member.remove", detail, func(tx pgx.Tx) error {
		if err := lockRoster(ctx, tx); err != nil {
			return err
		}
		var m memberEdit
		var teamID int64
		var judge bool
		err := tx.QueryRow(ctx, `
			DELETE FROM members m WHERE id = $1
			RETURNING student_no, name, team_id, EXISTS (SELECT 1 FROM judges j WHERE j.member_id = m.id)`, id).
			Scan(&m.StudentNo, &m.Name, &teamID, &judge)
		if errors.Is(err, pgx.ErrNoRows) {
			return httpx.NotFound("팀원을 찾을 수 없습니다. 명단을 새로 고쳐 보세요.")
		}
		detail["member"], detail["teamId"], detail["wasJudge"] = m, teamID, judge
		return err
	})
	httpx.Done(w, err)
}

type memberEdit struct {
	StudentNo string `json:"studentNo"`
	Name      string `json:"name"`
}

// editMember는 등록된 팀원 한 명의 학번·이름을 고친다 (엑셀 오타 바로잡기).
// 심사단이면 심사단 학번도 함께 바뀌고(FK ON UPDATE CASCADE), 로그인·점수는 그대로 유지된다.
func (h *Handler) editMember(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.PathID(r, "id")
	if err != nil {
		httpx.Fail(w, err)
		return
	}
	req, ok := readMember(w, r)
	if !ok {
		return
	}

	ctx := r.Context()
	detail := map[string]any{"memberId": id, "after": req}
	err = h.ops.Tx(ctx, auth.SessionFrom(ctx).Actor(), "member.edit", detail, func(tx pgx.Tx) error {
		if err := lockRoster(ctx, tx); err != nil {
			return err
		}
		var before memberEdit
		err := tx.QueryRow(ctx, `SELECT student_no, name FROM members WHERE id = $1 FOR UPDATE`, id).Scan(&before.StudentNo, &before.Name)
		if errors.Is(err, pgx.ErrNoRows) {
			return httpx.NotFound("팀원을 찾을 수 없습니다. 명단을 새로 고쳐 보세요.")
		}
		if err != nil {
			return err
		}
		detail["before"] = before
		_, err = tx.Exec(ctx, `UPDATE members SET student_no = $1, name = $2 WHERE id = $3`, req.StudentNo, req.Name, id)
		switch {
		case ops.IsUniqueViolation(err, "members_team_id_student_no_key"):
			return httpx.Conflict("같은 팀에 이미 있는 학번입니다.")
		case ops.IsUniqueViolation(err, "judges_student_no_field_id_key"):
			return httpx.Conflict("이 학번은 이미 같은 학부 다른 팀의 심사단입니다.")
		case err != nil:
			return err
		}
		return dropOwnTeamScores(ctx, tx)
	})
	httpx.Done(w, err)
}

func (h *Handler) template(w http.ResponseWriter, r *http.Request) {
	if err := export.Send(w, "roster-template.xlsx", export.XLSXType, templateBook().WriteXLSX); err != nil {
		httpx.Fail(w, err)
	}
}

type fieldSummary struct {
	ID      int64  `json:"id"`
	Name    string `json:"name"`
	Teams   int    `json:"teams"`
	Members int    `json:"members"`
	Judges  int    `json:"judges"`
}

func (h *Handler) fields(w http.ResponseWriter, r *http.Request) {
	rows, err := h.db.Query(r.Context(), `
		SELECT f.id, f.name, count(DISTINCT t.id)::int, count(m.id)::int, count(j.id)::int
		FROM fields f
		LEFT JOIN teams t ON t.field_id = f.id
		LEFT JOIN members m ON m.team_id = t.id
		LEFT JOIN judges j ON j.member_id = m.id
		GROUP BY f.id ORDER BY f.sort_order`)
	if err != nil {
		httpx.Fail(w, err)
		return
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[fieldSummary])
	httpx.Respond(w, list, err)
}

type judgeView struct {
	ID        int64 `json:"id"`
	Slot      int   `json:"slot"`
	Submitted bool  `json:"submitted"`
}

type memberView struct {
	ID        int64      `json:"id"`
	StudentNo string     `json:"studentNo"`
	Name      string     `json:"name"`
	Judge     *judgeView `json:"judge"` // 심사단이 아니면 null
}

type teamView struct {
	ID         int64        `json:"id"`
	Name       string       `json:"name"`
	Order      int          `json:"order"`
	Department string       `json:"department"` // 학과 저장 전에 올린 명단이면 빈 문자열
	Members    []memberView `json:"members"`
}

// roster는 분야 하나의 명단을 팀순서대로 보여준다. 심사단은 앞에, 나머지 팀원은 학번순.
func (h *Handler) roster(w http.ResponseWriter, r *http.Request) {
	fieldID, err := httpx.PathID(r, "fieldId")
	if err != nil {
		httpx.Fail(w, err)
		return
	}
	rows, err := h.db.Query(r.Context(), `
		SELECT t.id, t.name, t.sort_order, COALESCE(d.name, ''),
		       COALESCE(json_agg(json_build_object(
		           'id', m.id, 'studentNo', m.student_no, 'name', m.name,
		           'judge', CASE WHEN j.id IS NULL THEN NULL
		                    ELSE json_build_object('id', j.id, 'slot', j.slot, 'submitted', j.submitted_at IS NOT NULL) END)
		         ORDER BY j.slot NULLS LAST, m.student_no) FILTER (WHERE m.id IS NOT NULL), '[]')
		FROM teams t
		LEFT JOIN departments d ON d.id = t.department_id
		LEFT JOIN members m ON m.team_id = t.id
		LEFT JOIN judges j ON j.member_id = m.id
		WHERE t.field_id = $1
		GROUP BY t.id, d.name ORDER BY t.sort_order`, fieldID)
	if err != nil {
		httpx.Fail(w, err)
		return
	}
	teams, err := pgx.CollectRows(rows, pgx.RowToStructByPos[teamView])
	httpx.Respond(w, teams, err)
}

// readUpload는 업로드한 엑셀을 크기 제한 안에서 메모리로 읽는다.
func readUpload(w http.ResponseWriter, r *http.Request) ([]byte, error) {
	r.Body = http.MaxBytesReader(w, r.Body, maxUploadBytes)
	file, _, err := r.FormFile("file")
	if err != nil {
		return nil, httpx.BadRequest("엑셀 파일을 첨부하세요 (최대 5MB).")
	}
	defer file.Close()
	data, err := io.ReadAll(file)
	if err != nil {
		return nil, httpx.BadRequest("파일을 읽을 수 없습니다.")
	}
	return data, nil
}

type fieldCount struct {
	id      int64
	Name    string `json:"name"`
	Teams   int    `json:"teams"`
	Members int    `json:"members"`
}

type previewResponse struct {
	Problems []string     `json:"problems"`
	Warnings []string     `json:"warnings"`
	Fields   []fieldCount `json:"fields"` // 엑셀에 있는 학부별 팀·팀원 수
	Diff     Diff         `json:"diff"`
	Token    string       `json:"token,omitempty"` // 문제가 없을 때만 발급
}

// plan은 미리보기와 승인이 똑같이 쓰는 계산이다: 해석 → 검사 → DB와 비교.
func plan(ctx context.Context, tx pgx.Tx, data []byte, lock bool) (current, previewResponse, error) {
	var resp previewResponse
	cat, names, err := loadCatalog(ctx, tx)
	if err != nil {
		return current{}, resp, err
	}
	rows, problems, err := parseSheet(bytes.NewReader(data), cat)
	if err != nil {
		return current{}, resp, err
	}
	more, warnings := check(rows)
	resp.Problems, resp.Warnings = append(problems, more...), warnings
	resp.Fields = countByField(rows, names)

	cur, err := loadCurrent(ctx, tx, lock)
	if err != nil {
		return current{}, resp, err
	}
	resp.Diff = computeDiff(cur, rows)
	if len(resp.Problems) == 0 && len(rows) > 0 {
		resp.Token = resp.Diff.Token()
	}
	return cur, resp, nil
}

// loadCatalog는 학부·학과 이름 비교표와, 표시 순서대로의 학부 목록을 돌려준다.
func loadCatalog(ctx context.Context, tx pgx.Tx) (catalog, []fieldCount, error) {
	cat := catalog{fieldIDs: map[string]int64{}, depts: map[int64]map[string]dept{}}
	rows, err := tx.Query(ctx, `SELECT id, name FROM fields ORDER BY sort_order`)
	if err != nil {
		return cat, nil, err
	}
	var list []fieldCount
	var id, fieldID int64
	var name string
	if _, err = pgx.ForEachRow(rows, []any{&id, &name}, func() error {
		cat.fieldIDs[fieldKey(name)] = id
		cat.depts[id] = map[string]dept{}
		list = append(list, fieldCount{id: id, Name: name})
		return nil
	}); err != nil {
		return cat, nil, err
	}
	rows, err = tx.Query(ctx, `SELECT id, field_id, name FROM departments`)
	if err != nil {
		return cat, nil, err
	}
	_, err = pgx.ForEachRow(rows, []any{&id, &fieldID, &name}, func() error {
		cat.depts[fieldID][deptKey(name)] = dept{id: id, name: name}
		return nil
	})
	return cat, list, err
}

func countByField(rows []row, fields []fieldCount) []fieldCount {
	index := map[int64]int{}
	for i, f := range fields {
		index[f.id] = i
	}
	teams := map[teamKey]bool{}
	for _, r := range rows {
		i := index[r.fieldID]
		fields[i].Members++
		if k := (teamKey{r.fieldID, r.team}); !teams[k] {
			teams[k] = true
			fields[i].Teams++
		}
	}
	return fields
}

func (h *Handler) preview(w http.ResponseWriter, r *http.Request) {
	data, err := readUpload(w, r)
	if err != nil {
		httpx.Fail(w, err)
		return
	}
	var resp previewResponse
	err = pgx.BeginFunc(r.Context(), h.db, func(tx pgx.Tx) error {
		_, resp, err = plan(r.Context(), tx, data, false)
		return err
	})
	httpx.Respond(w, resp, err)
}

func (h *Handler) apply(w http.ResponseWriter, r *http.Request) {
	data, err := readUpload(w, r)
	if err != nil {
		httpx.Fail(w, err)
		return
	}
	ctx := r.Context()
	var d Diff
	detail := map[string]any{}
	err = h.ops.BackupTx(ctx, auth.SessionFrom(ctx).Actor(), "roster.apply", detail, func(tx pgx.Tx) error {
		st, err := ops.LockState(ctx, tx)
		if err != nil {
			return err
		}
		if err := st.RequireNotFinalized(); err != nil {
			return err
		}
		cur, resp, err := plan(ctx, tx, data, true)
		if err != nil {
			return err
		}
		if resp.Token == "" {
			return httpx.BadRequest("명단에 문제가 있어 반영할 수 없습니다. 미리보기에서 확인하세요.")
		}
		if resp.Token != r.FormValue("token") {
			return httpx.Conflict("미리보기 이후 명단이 바뀌었습니다. 다시 미리보기를 하세요.")
		}
		d = resp.Diff
		detail["teams"], detail["members"] = len(d.Teams), len(d.Members)
		return apply(ctx, tx, cur, d)
	})
	httpx.Respond(w, d, err)
}
