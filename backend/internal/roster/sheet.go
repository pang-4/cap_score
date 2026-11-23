package roster

import (
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/xuri/excelize/v2"

	"simsa/internal/export"
	"simsa/internal/httpx"
)

const maxCellLen = 100

// 명단 엑셀의 열. 제목으로 찾으므로 순서는 상관없고, 과제명 등 다른 열은 무시한다.
const (
	colField  = "학부"
	colDept   = "학과"
	colTeam   = "팀명"
	colMember = "팀원"
	colNo     = "학번"
	colOrder  = "팀순서"
)

var requiredColumns = []string{colField, colDept, colTeam, colMember, colNo, colOrder}

// row는 엑셀 한 줄 = 팀원 한 명.
type row struct {
	line            int
	fieldID, deptID int64
	field, team     string
	dept            string // DB에 등록된 학과 이름 (엑셀 표기가 달라도 이 이름으로 맞춤)
	studentNo, name string
	order           int
}

// catalog는 학부·학과 이름을 비교 키로 찾는 표다.
type catalog struct {
	fieldIDs map[string]int64
	depts    map[int64]map[string]dept // 학부 id → 학과 비교 키 → 학과
}

type dept struct {
	id   int64
	name string
}

func templateBook() *export.Book {
	b := export.NewBook("명단 양식")
	b.Sheet("명단", colField, "학과", colTeam, "과제명", colMember, colNo, colOrder)
	return b
}

// fieldKey는 학부 이름 비교용 키다. "AI.SW", "AI·SW", "ai sw"를 같은 학부로 본다.
func fieldKey(name string) string {
	return strings.ToUpper(strings.Map(func(r rune) rune {
		if strings.ContainsRune(".·・ -_", r) {
			return -1
		}
		return r
	}, name))
}

// deptKey는 학과 이름 비교용 키다. 띄어쓰기·가운뎃점과 끝의 "학과"/"과" 차이를 무시한다.
// 예: "사회체육과" = "사회체육학과", "패션·리빙디자인과" = "패션리빙디자인과"
func deptKey(name string) string {
	k := fieldKey(name)
	if t, ok := strings.CutSuffix(k, "학과"); ok {
		return t
	}
	return strings.TrimSuffix(k, "과")
}

// numberText는 엑셀이 숫자로 저장한 학번·순서(예: 2.023021091E9)를 정수 문자열로 바꾼다.
func numberText(s string) string {
	if f, err := strconv.ParseFloat(s, 64); err == nil && f == float64(int64(f)) && strings.ContainsAny(s, ".eE") {
		return strconv.FormatInt(int64(f), 10)
	}
	return s
}

// parseSheet는 첫 번째 시트를 읽는다. 파일을 못 읽으면 err, 내용 문제는 problems로 돌려준다.
func parseSheet(r io.Reader, cat catalog) (rows []row, problems []string, err error) {
	f, err := excelize.OpenReader(r)
	if err != nil {
		return nil, nil, httpx.BadRequest("엑셀 파일을 읽을 수 없습니다. .xlsx 파일인지 확인하세요.")
	}
	defer f.Close()
	all, err := f.GetRows(f.GetSheetList()[0])
	if err != nil || len(all) == 0 {
		return nil, nil, httpx.BadRequest("엑셀 파일을 읽을 수 없습니다.")
	}

	index := map[string]int{}
	for i, h := range all[0] {
		index[strings.TrimSpace(h)] = i
	}
	var missing []string
	for _, c := range requiredColumns {
		if _, ok := index[c]; !ok {
			missing = append(missing, c)
		}
	}
	if len(missing) > 0 {
		return nil, []string{"첫 줄에 이 제목이 없습니다: " + strings.Join(missing, ", ")}, nil
	}

	for i, cells := range all[1:] {
		get := func(col string) string {
			if j := index[col]; j < len(cells) {
				return numberText(httpx.CleanText(cells[j]))
			}
			return ""
		}
		values := []string{get(colField), get(colTeam), get(colMember), get(colNo), get(colOrder), get(colDept)}
		line := i + 2
		switch {
		case strings.Join(values, "") == "":
			continue // 빈 줄
		case slices.Contains(values, ""):
			problems = append(problems, fmt.Sprintf("%d번째 줄: 빈칸이 있습니다.", line))
			continue
		case slices.ContainsFunc(values, func(v string) bool { return utf8.RuneCountInString(v) > maxCellLen }):
			problems = append(problems, fmt.Sprintf("%d번째 줄: 글자 수가 너무 많습니다.", line))
			continue
		}
		fieldID, ok := cat.fieldIDs[fieldKey(values[0])]
		if !ok {
			problems = append(problems, fmt.Sprintf("%d번째 줄: 없는 학부입니다 (%s).", line, values[0]))
			continue
		}
		d, ok := cat.depts[fieldID][deptKey(values[5])]
		if !ok {
			problems = append(problems, fmt.Sprintf("%d번째 줄: %s 학부에 없는 학과입니다 (%s).", line, values[0], values[5]))
			continue
		}
		order, err := strconv.Atoi(values[4])
		if err != nil || order <= 0 {
			problems = append(problems, fmt.Sprintf("%d번째 줄: 팀순서는 1 이상의 정수여야 합니다 (%s).", line, values[4]))
			continue
		}
		rows = append(rows, row{line: line, fieldID: fieldID, deptID: d.id, field: values[0], team: values[1],
			dept: d.name, name: values[2], studentNo: httpx.CleanID(values[3]), order: order})
	}
	return rows, problems, nil
}

type teamKey struct {
	fieldID int64
	name    string
}

// check는 명단 규칙을 검사한다. problems가 있으면 반영할 수 없고, warnings는 알려주기만 한다.
func check(rows []row) (problems, warnings []string) {
	orderOf := map[teamKey]int{}
	deptOf := map[teamKey]string{}
	teamAt := map[[2]int64]string{} // (학부, 팀순서) → 팀명
	inTeam := map[teamKey]map[string]bool{}
	names := map[string]map[string]bool{}
	teamsOf := map[string]map[teamKey]bool{}

	for _, r := range rows {
		k := teamKey{r.fieldID, r.team}
		if o, ok := orderOf[k]; ok && o != r.order {
			problems = append(problems, fmt.Sprintf("%d번째 줄: %s 팀의 팀순서가 위 줄(%d)과 다릅니다.", r.line, r.team, o))
		}
		orderOf[k] = r.order
		if d, ok := deptOf[k]; ok && d != r.dept {
			problems = append(problems, fmt.Sprintf("%d번째 줄: %s 팀의 학과가 위 줄(%s)과 다릅니다.", r.line, r.team, d))
		}
		deptOf[k] = r.dept
		slot := [2]int64{r.fieldID, int64(r.order)}
		if other, ok := teamAt[slot]; ok && other != r.team {
			problems = append(problems, fmt.Sprintf("%d번째 줄: 팀순서 %d가 %s 팀과 겹칩니다.", r.line, r.order, other))
		}
		teamAt[slot] = r.team

		if inTeam[k] == nil {
			inTeam[k] = map[string]bool{}
		}
		if inTeam[k][r.studentNo] {
			problems = append(problems, fmt.Sprintf("%d번째 줄: %s 팀에 학번 %s가 두 번 있습니다.", r.line, r.team, r.studentNo))
		}
		inTeam[k][r.studentNo] = true

		if names[r.studentNo] == nil {
			names[r.studentNo], teamsOf[r.studentNo] = map[string]bool{}, map[teamKey]bool{}
		}
		names[r.studentNo][r.name] = true
		teamsOf[r.studentNo][k] = true
	}

	for _, no := range sortedKeys(names) {
		if len(names[no]) > 1 {
			warnings = append(warnings, fmt.Sprintf("학번 %s의 이름이 줄마다 다릅니다: %s (팀마다 그 줄의 이름으로 로그인)", no, strings.Join(sortedKeys(names[no]), ", ")))
		}
	}
	multi := 0 // 같은 학부의 여러 팀에 이름이 있는 사람 (다른 학부 팀끼리는 따로 심사단 가능)
	for _, teams := range teamsOf {
		seen := map[int64]bool{}
		for k := range teams {
			if seen[k.fieldID] {
				multi++
				break
			}
			seen[k.fieldID] = true
		}
	}
	if multi > 0 {
		warnings = append(warnings, fmt.Sprintf("같은 학부의 여러 팀에 이름이 있는 학번 %d명: 학부마다 먼저 로그인한 한 팀에서만 심사단이 되고, 본인이 속한 팀은 모두 평가하지 않습니다.", multi))
	}
	var small []string
	for k, members := range inTeam {
		if len(members) < 2 {
			small = append(small, fmt.Sprintf("%s 팀은 팀원이 %d명이라 심사단도 %d명까지만 가능합니다.", k.name, len(members), len(members)))
		}
	}
	slices.Sort(small)
	return problems, append(warnings, small...)
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}
