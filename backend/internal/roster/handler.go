// Package roster는 관리자의 명단·계정 관리(엑셀 등록, 학생 수정, 비밀번호 초기화)를 담당한다.
package roster

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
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
	db     *pgxpool.Pool
	ops    *ops.Runner
	hasher *auth.Hasher
}

func NewHandler(db *pgxpool.Pool, runner *ops.Runner, hasher *auth.Hasher) *Handler {
	return &Handler{db: db, ops: runner, hasher: hasher}
}

func (h *Handler) Routes(mux *http.ServeMux, a *auth.Handler) {
	admin := func(fn http.HandlerFunc) http.HandlerFunc { return a.Require(fn, auth.RoleAdmin) }
	mux.HandleFunc("GET /api/admin/roster/template.xlsx", admin(h.template))
	mux.HandleFunc("GET /api/admin/fields", admin(h.fields))
	mux.HandleFunc("GET /api/admin/fields/{fieldId}/roster", admin(h.roster))
	mux.HandleFunc("POST /api/admin/fields/{fieldId}/roster/preview", admin(h.preview))
	mux.HandleFunc("POST /api/admin/fields/{fieldId}/roster/apply", admin(h.apply))
	mux.HandleFunc("PATCH /api/admin/students/{id}", admin(h.updateStudent))
	mux.HandleFunc("POST /api/admin/students/{id}/reset-password", admin(h.resetPassword))
}

func (h *Handler) template(w http.ResponseWriter, r *http.Request) {
	if err := export.Send(w, "roster-template.xlsx", export.XLSXType, templateBook().WriteXLSX); err != nil {
		httpx.Fail(w, err)
	}
}

type fieldSummary struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	Teams    int    `json:"teams"`
	Students int    `json:"students"`
}

func (h *Handler) fields(w http.ResponseWriter, r *http.Request) {
	rows, err := h.db.Query(r.Context(), `
		SELECT f.id, f.name, count(DISTINCT t.id)::int, count(s.id)::int
		FROM fields f
		LEFT JOIN teams t ON t.field_id = f.id
		LEFT JOIN students s ON s.team_id = t.id
		GROUP BY f.id ORDER BY f.sort_order`)
	if err != nil {
		httpx.Fail(w, err)
		return
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[fieldSummary])
	httpx.Respond(w, list, err)
}

type studentView struct {
	ID                 int64  `json:"id"`
	StudentNo          string `json:"studentNo"`
	Name               string `json:"name"`
	Submitted          bool   `json:"submitted"`
	MustChangePassword bool   `json:"mustChangePassword"`
}

type teamView struct {
	ID           int64         `json:"id"`
	Name         string        `json:"name"`
	ProjectTitle string        `json:"projectTitle"`
	Students     []studentView `json:"students"`
}

func (h *Handler) roster(w http.ResponseWriter, r *http.Request) {
	fieldID, err := httpx.PathID(r, "fieldId")
	if err != nil {
		httpx.Fail(w, err)
		return
	}
	rows, err := h.db.Query(r.Context(), `
		SELECT t.id, t.name, t.project_title,
		       COALESCE(json_agg(json_build_object(
		           'id', s.id, 'studentNo', s.student_no, 'name', s.name,
		           'submitted', s.submitted_at IS NOT NULL, 'mustChangePassword', s.must_change_password)
		         ORDER BY s.student_no) FILTER (WHERE s.id IS NOT NULL), '[]')
		FROM teams t LEFT JOIN students s ON s.team_id = t.id
		WHERE t.field_id = $1
		GROUP BY t.id ORDER BY t.id`, fieldID)
	if err != nil {
		httpx.Fail(w, err)
		return
	}
	teams, err := pgx.CollectRows(rows, pgx.RowToStructByPos[teamView])
	httpx.Respond(w, teams, err)
}

// readUpload는 업로드한 엑셀을 크기 제한 안에서 읽어 해석한다.
func readUpload(w http.ResponseWriter, r *http.Request) ([]row, []string, error) {
	r.Body = http.MaxBytesReader(w, r.Body, maxUploadBytes)
	file, _, err := r.FormFile("file")
	if err != nil {
		return nil, nil, httpx.BadRequest("엑셀 파일을 첨부하세요 (최대 5MB).")
	}
	defer file.Close()
	data, err := io.ReadAll(file)
	if err != nil {
		return nil, nil, httpx.BadRequest("파일을 읽을 수 없습니다.")
	}
	return parseSheet(bytes.NewReader(data))
}

type previewResponse struct {
	Problems []string `json:"problems"`
	Diff     Diff     `json:"diff"`
	Token    string   `json:"token,omitempty"` // 문제가 없을 때만 발급
}

// plan은 미리보기와 승인이 똑같이 쓰는 계산이다: 검사 → 비교.
func plan(ctx context.Context, tx pgx.Tx, fieldID int64, rows []row, problems []string, lock bool) (current, previewResponse, error) {
	var exists bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM fields WHERE id = $1)`, fieldID).Scan(&exists); err != nil {
		return current{}, previewResponse{}, err
	}
	if !exists {
		return current{}, previewResponse{}, httpx.NotFound("없는 분야입니다.")
	}
	taken, err := takenElsewhere(ctx, tx, fieldID)
	if err != nil {
		return current{}, previewResponse{}, err
	}
	cur, err := loadCurrent(ctx, tx, fieldID, lock)
	if err != nil {
		return current{}, previewResponse{}, err
	}
	if problems == nil {
		problems = validate(rows, taken)
	}
	resp := previewResponse{Problems: problems, Diff: computeDiff(cur, rows)}
	if len(problems) == 0 {
		resp.Token = resp.Diff.Token()
	}
	return cur, resp, nil
}

func (h *Handler) preview(w http.ResponseWriter, r *http.Request) {
	fieldID, err := httpx.PathID(r, "fieldId")
	if err != nil {
		httpx.Fail(w, err)
		return
	}
	rows, problems, err := readUpload(w, r)
	if err != nil {
		httpx.Fail(w, err)
		return
	}
	var resp previewResponse
	err = pgx.BeginFunc(r.Context(), h.db, func(tx pgx.Tx) error {
		_, resp, err = plan(r.Context(), tx, fieldID, rows, problems, false)
		return err
	})
	httpx.Respond(w, resp, err)
}

func (h *Handler) apply(w http.ResponseWriter, r *http.Request) {
	fieldID, err := httpx.PathID(r, "fieldId")
	if err != nil {
		httpx.Fail(w, err)
		return
	}
	rows, problems, err := readUpload(w, r)
	if err != nil {
		httpx.Fail(w, err)
		return
	}
	ctx := r.Context()
	initialHash, err := h.hasher.Hash(ctx, auth.InitialPassword) // 새 학생 모두 같은 초기 비밀번호라 한 번만 계산
	if err != nil {
		httpx.Fail(w, err)
		return
	}

	var d Diff
	detail := map[string]any{"fieldId": fieldID}
	err = h.ops.BackupTx(ctx, auth.SessionFrom(ctx).Actor(), "roster.apply", detail, func(tx pgx.Tx) error {
		st, err := ops.LockState(ctx, tx)
		if err != nil {
			return err
		}
		if err := st.RequireNotFinalized(); err != nil {
			return err
		}
		cur, resp, err := plan(ctx, tx, fieldID, rows, problems, true)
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
		detail["teams"], detail["students"] = len(d.Teams), len(d.Students)
		return apply(ctx, tx, fieldID, cur, d, initialHash)
	})
	httpx.Respond(w, d, err)
}

type updateStudentRequest struct {
	StudentNo string `json:"studentNo"`
	Name      string `json:"name"`
	TeamID    int64  `json:"teamId"`
}

func (req *updateStudentRequest) normalize() error {
	req.StudentNo, req.Name = strings.TrimSpace(req.StudentNo), strings.TrimSpace(req.Name)
	if req.StudentNo == "" || req.Name == "" || req.TeamID <= 0 {
		return httpx.BadRequest("학번, 성명, 소속 팀을 모두 입력하세요.")
	}
	if utf8.RuneCountInString(req.StudentNo) > maxCellLen || utf8.RuneCountInString(req.Name) > maxCellLen {
		return httpx.BadRequest("글자 수가 너무 많습니다.")
	}
	return nil
}

// updateStudent는 학생 정보를 고친다. 학번이 바뀌면 다른 사람으로 보고 점수·비밀번호를 초기화하고,
// 팀이 바뀌면 평가 대상이 달라지므로 점수를 지운다.
func (h *Handler) updateStudent(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.PathID(r, "id")
	if err != nil {
		httpx.Fail(w, err)
		return
	}
	var req updateStudentRequest
	if !httpx.ReadJSON(w, r, &req) {
		return
	}
	if err := req.normalize(); err != nil {
		httpx.Fail(w, err)
		return
	}

	ctx := r.Context()
	detail := map[string]any{"studentId": id, "studentNo": req.StudentNo, "teamId": req.TeamID}
	err = h.ops.BackupTx(ctx, auth.SessionFrom(ctx).Actor(), "student.update", detail, func(tx pgx.Tx) error {
		st, err := ops.LockState(ctx, tx)
		if err != nil {
			return err
		}
		if err := st.RequireNotFinalized(); err != nil {
			return err
		}
		var oldNo string
		var oldTeam int64
		err = tx.QueryRow(ctx, `SELECT student_no, team_id FROM students WHERE id = $1 FOR UPDATE`, id).Scan(&oldNo, &oldTeam)
		if errors.Is(err, pgx.ErrNoRows) {
			return httpx.NotFound("없는 학생입니다.")
		}
		if err != nil {
			return err
		}

		_, err = tx.Exec(ctx, `UPDATE students SET student_no = $1, name = $2, team_id = $3, updated_at = now() WHERE id = $4`,
			req.StudentNo, req.Name, req.TeamID, id)
		switch {
		case ops.IsUniqueViolation(err, "students_student_no_key"):
			return httpx.Conflict("이미 등록된 학번입니다.")
		case ops.IsForeignKeyViolation(err):
			return httpx.BadRequest("없는 팀입니다.")
		case err != nil:
			return err
		}

		replaced := oldNo != req.StudentNo
		detail["replaced"] = replaced
		if replaced {
			if err := h.resetCredentials(ctx, tx, id); err != nil {
				return err
			}
		}
		if replaced || oldTeam != req.TeamID {
			return clearScores(ctx, tx, id)
		}
		return nil
	})
	httpx.Done(w, err)
}

func (h *Handler) resetPassword(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.PathID(r, "id")
	if err != nil {
		httpx.Fail(w, err)
		return
	}
	ctx := r.Context()
	err = h.ops.Tx(ctx, auth.SessionFrom(ctx).Actor(), "student.reset_password", map[string]any{"studentId": id},
		func(tx pgx.Tx) error { return h.resetCredentials(ctx, tx, id) })
	httpx.Done(w, err)
}

// resetCredentials는 비밀번호를 1111로 되돌리고, 다음 로그인 때 다시 바꾸게 하며, 로그인을 끊는다.
func (h *Handler) resetCredentials(ctx context.Context, tx pgx.Tx, studentID int64) error {
	hash, err := h.hasher.Hash(ctx, auth.InitialPassword)
	if err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, `
		UPDATE students SET password_hash = $1, must_change_password = true, updated_at = now() WHERE id = $2`,
		hash, studentID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return httpx.NotFound("없는 학생입니다.")
	}
	_, err = tx.Exec(ctx, `DELETE FROM sessions WHERE student_id = $1`, studentID)
	return err
}
