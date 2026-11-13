package roster

import (
	"fmt"
	"io"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/xuri/excelize/v2"

	"simsa/internal/export"
	"simsa/internal/httpx"
)

const (
	teamsPerField  = 20
	membersPerTeam = 2
	maxCellLen     = 100
)

var columns = []string{"팀", "작품 이름", "학번", "성명"}

// row는 엑셀 한 줄 = 학생 한 명.
type row struct {
	line                           int
	team, project, studentNo, name string
}

func templateBook() *export.Book {
	b := export.NewBook("명단 양식")
	b.Sheet("명단", columns...)
	return b
}

// parseSheet는 첫 번째 시트를 읽는다. 파일을 아예 못 읽으면 err, 내용 문제는 problems로 돌려준다.
func parseSheet(r io.Reader) (rows []row, problems []string, err error) {
	f, err := excelize.OpenReader(r)
	if err != nil {
		return nil, nil, httpx.BadRequest("엑셀 파일을 읽을 수 없습니다. 양식 파일(.xlsx)을 사용하세요.")
	}
	defer f.Close()

	all, err := f.GetRows(f.GetSheetList()[0])
	if err != nil {
		return nil, nil, httpx.BadRequest("엑셀 파일을 읽을 수 없습니다.")
	}
	if len(all) == 0 || !slices.Equal(trimAll(pad(all[0])), columns) {
		return nil, []string{"첫 줄 제목이 양식과 다릅니다: " + strings.Join(columns, ", ")}, nil
	}

	for i, cells := range all[1:] {
		c := trimAll(pad(cells))
		if strings.Join(c, "") == "" {
			continue // 빈 줄은 건너뛴다
		}
		line := i + 2
		if slices.Contains(c, "") {
			problems = append(problems, fmt.Sprintf("%d번째 줄: 빈칸이 있습니다.", line))
			continue
		}
		if slices.ContainsFunc(c, func(v string) bool { return utf8.RuneCountInString(v) > maxCellLen }) {
			problems = append(problems, fmt.Sprintf("%d번째 줄: 글자 수가 너무 많습니다.", line))
			continue
		}
		rows = append(rows, row{line: line, team: c[0], project: c[1], studentNo: c[2], name: c[3]})
	}
	return rows, problems, nil
}

func pad(cells []string) []string {
	out := make([]string, len(columns))
	copy(out, cells)
	return out
}

func trimAll(cells []string) []string {
	for i := range cells {
		cells[i] = strings.TrimSpace(cells[i])
	}
	return cells
}

// validate는 분야 하나의 명단 규칙을 검사한다. takenNos는 다른 분야에 이미 있는 학번.
func validate(rows []row, takenNos map[string]bool) []string {
	var problems []string
	seen := map[string]int{}
	members := map[string]int{}
	projects := map[string]string{}

	for _, r := range rows {
		if first, dup := seen[r.studentNo]; dup {
			problems = append(problems, fmt.Sprintf("%d번째 줄: 학번 %s가 %d번째 줄과 겹칩니다.", r.line, r.studentNo, first))
		}
		seen[r.studentNo] = r.line
		if takenNos[r.studentNo] {
			problems = append(problems, fmt.Sprintf("%d번째 줄: 학번 %s는 다른 분야에 이미 등록되어 있습니다.", r.line, r.studentNo))
		}
		if p, ok := projects[r.team]; ok && p != r.project {
			problems = append(problems, fmt.Sprintf("%d번째 줄: %s의 작품 이름이 위 줄과 다릅니다.", r.line, r.team))
		}
		projects[r.team] = r.project
		members[r.team]++
	}

	for _, team := range sortedKeys(members) {
		if members[team] != membersPerTeam {
			problems = append(problems, fmt.Sprintf("%s: 학생이 %d명입니다 (%d명이어야 함).", team, members[team], membersPerTeam))
		}
	}
	if len(members) != teamsPerField {
		problems = append(problems, fmt.Sprintf("팀이 %d개입니다 (%d개여야 함).", len(members), teamsPerField))
	}
	return problems
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}
