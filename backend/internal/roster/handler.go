// Package roster는 관리자의 명단 관리(전체 명단 엑셀 업로드 → 학부별 자동 등록, 분야별 명단 보기)를 담당한다.
package roster

import (
	"bytes"
	"context"
	"io"
	"net/http"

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
