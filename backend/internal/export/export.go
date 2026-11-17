// Package export는 표 형태의 자료를 엑셀(xlsx)과 PDF로 만든다.
package export

import (
	"bytes"
	_ "embed"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/go-pdf/fpdf"
	"github.com/xuri/excelize/v2"

	"simsa/internal/httpx"
)

//go:embed fonts/NanumGothic-Regular.ttf
var koreanFont []byte

type Sheet struct {
	Name    string
	Headers []string
	Rows    [][]any
}

// Book은 시트 여러 개를 만든 순서대로 모은다.
type Book struct {
	Title  string
	sheets []*Sheet
	byName map[string]*Sheet
}

func NewBook(title string) *Book {
	return &Book{Title: title, byName: map[string]*Sheet{}}
}

// Sheet는 이름이 같은 시트가 있으면 그것을, 없으면 새로 만들어 돌려준다.
func (b *Book) Sheet(name string, headers ...string) *Sheet {
	if s, ok := b.byName[name]; ok {
		return s
	}
	s := &Sheet{Name: name, Headers: headers}
	b.sheets = append(b.sheets, s)
	b.byName[name] = s
	return s
}

func (s *Sheet) Add(cells ...any) { s.Rows = append(s.Rows, cells) }

func (b *Book) Empty() bool { return len(b.sheets) == 0 }

// safeCell은 엑셀이 수식으로 실행하지 않도록 수식 시작 문자 앞에 '를 붙인다 (CSV/수식 인젝션 방지).
func safeCell(v any) any {
	str, ok := v.(string)
	if ok && str != "" && strings.ContainsRune("=+-@\t\r", rune(str[0])) {
		return "'" + str
	}
	return v
}

func (b *Book) WriteXLSX(w io.Writer) error {
	f := excelize.NewFile()
	defer f.Close()
	bold, err := f.NewStyle(&excelize.Style{Font: &excelize.Font{Bold: true}})
	if err != nil {
		return err
	}
	for i, s := range b.sheets {
		if i == 0 {
			err = f.SetSheetName("Sheet1", s.Name)
		} else {
			_, err = f.NewSheet(s.Name)
		}
		if err != nil {
			return err
		}
		if err := writeSheet(f, s, bold); err != nil {
			return err
		}
	}
	return f.Write(w)
}

func writeSheet(f *excelize.File, s *Sheet, headerStyle int) error {
	header := make([]any, len(s.Headers))
	for i, h := range s.Headers {
		header[i] = h
	}
	if err := f.SetSheetRow(s.Name, "A1", &header); err != nil {
		return err
	}
	last, _ := excelize.CoordinatesToCellName(len(s.Headers), 1)
	if err := f.SetCellStyle(s.Name, "A1", last, headerStyle); err != nil {
		return err
	}
	for i, w := range s.colChars() { // 긴 학과 이름도 잘리지 않게 열마다 내용 길이에 맞춤
		col, _ := excelize.ColumnNumberToName(i + 1)
		if err := f.SetColWidth(s.Name, col, col, min(max(float64(w)*1.1+2, 10), 60)); err != nil {
			return err
		}
	}
	for i, row := range s.Rows {
		cells := make([]any, len(row))
		for j, v := range row {
			cells[j] = safeCell(v)
		}
		cell, _ := excelize.CoordinatesToCellName(1, i+2)
		if err := f.SetSheetRow(s.Name, cell, &cells); err != nil {
			return err
		}
	}
	return nil
}

// colChars는 열마다 가장 긴 칸의 글자 폭이다 (한글 등 넓은 글자는 2칸으로 센다).
func (s *Sheet) colChars() []int {
	widths := make([]int, len(s.Headers))
	measure := func(i int, v any) {
		n := 0
		for _, r := range fmt.Sprint(v) {
			n++
			if r >= 0x1100 {
				n++
			}
		}
		widths[i] = max(widths[i], n)
	}
	for i, h := range s.Headers {
		measure(i, h)
	}
	for _, row := range s.Rows {
		for i, v := range row {
			measure(i, v)
		}
	}
	return widths
}

func (b *Book) WritePDF(w io.Writer) error {
	pdf := fpdf.New("L", "mm", "A4", "")
	pdf.AddUTF8FontFromBytes("nanum", "", koreanFont)
	pdf.SetAutoPageBreak(true, 12)
	left, _, right, _ := pdf.GetMargins()
	pageW, _ := pdf.GetPageSize()

	for _, s := range b.sheets {
		pdf.AddPage()
		pdf.SetFont("nanum", "", 14)
		pdf.CellFormat(0, 10, b.Title+" — "+s.Name, "", 1, "L", false, 0, "")
		pdf.SetFont("nanum", "", 9)
		// 열 폭: 가장 긴 글자 + 여백을 기준으로 정하고, 합이 쪽 너비에 맞도록 늘리거나 줄인다
		colW := make([]float64, len(s.Headers))
		sum := 0.0
		for i, h := range s.Headers {
			colW[i] = pdf.GetStringWidth(h)
			for _, row := range s.Rows {
				if i < len(row) {
					colW[i] = max(colW[i], pdf.GetStringWidth(fmt.Sprint(row[i])))
				}
			}
			colW[i] += 4
			sum += colW[i]
		}
		for i := range colW {
			colW[i] *= (pageW - left - right) / sum
		}

		pdf.SetFillColor(230, 230, 230)
		for i, h := range s.Headers {
			pdf.CellFormat(colW[i], 7, h, "1", 0, "C", true, 0, "")
		}
		pdf.Ln(-1)
		for _, row := range s.Rows {
			for i, v := range row {
				pdf.CellFormat(colW[i], 6, fmt.Sprint(v), "1", 0, "C", false, 0, "")
			}
			pdf.Ln(-1)
		}
	}
	return pdf.Output(w)
}

// Send는 파일을 메모리에 다 만든 뒤 보낸다 (중간에 실패해도 깨진 파일이 나가지 않게).
func Send(w http.ResponseWriter, filename, contentType string, write func(io.Writer) error) error {
	var buf bytes.Buffer
	if err := write(&buf); err != nil {
		return err
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Disposition", `attachment; filename="`+filename+`"`)
	_, err := w.Write(buf.Bytes())
	return err
}

const (
	XLSXType = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
	PDFType  = "application/pdf"
)

// Handler는 같은 자료를 경로의 {format}(xlsx/pdf)에 맞춰 내려보내는 공통 처리다.
func Handler(name string, load func(*http.Request) (*Book, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		book, err := load(r)
		if err == nil {
			switch r.PathValue("format") {
			case "xlsx":
				err = Send(w, name+".xlsx", XLSXType, book.WriteXLSX)
			case "pdf":
				err = Send(w, name+".pdf", PDFType, book.WritePDF)
			default:
				http.NotFound(w, r)
				return
			}
		}
		if err != nil {
			httpx.Fail(w, err)
		}
	}
}
