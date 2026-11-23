// Package httpx는 JSON 입출력과 공통 미들웨어를 제공한다.
package httpx

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"unicode"
)

const maxBodyBytes = 64 << 10

// ReadJSON은 크기 제한 안에서 JSON 객체 하나를 읽는다. 정의되지 않은 필드는 거부한다.
func ReadJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil || dec.Decode(&struct{}{}) != io.EOF {
		Error(w, http.StatusBadRequest, "요청 형식이 올바르지 않습니다.")
		return false
	}
	return true
}

func WriteJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		log.Printf("응답 쓰기 실패: %v", err)
	}
}

func Error(w http.ResponseWriter, status int, msg string) {
	WriteJSON(w, status, map[string]string{"error": msg})
}

// Internal은 상세 오류를 로그에만 남기고 사용자에게는 일반 문구만 보낸다.
func Internal(w http.ResponseWriter, err error) {
	log.Printf("서버 오류: %v", err)
	Error(w, http.StatusInternalServerError, "서버 오류가 발생했습니다.")
}

// Secure는 보안 헤더를 붙이고 패닉이 나도 서버가 죽지 않게 한다.
func Secure(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Content-Security-Policy", "default-src 'self'; frame-ancestors 'none'; base-uri 'self'; form-action 'self'")
		h.Set("Cache-Control", "no-store")
		h.Set("X-Robots-Tag", "noindex, nofollow") // 검색 결과에 주소가 나오지 않게

		defer func() {
			if p := recover(); p != nil {
				if err, ok := p.(error); ok && errors.Is(err, http.ErrAbortHandler) {
					panic(p)
				}
				log.Printf("패닉: %v", p)
				Error(w, http.StatusInternalServerError, "서버 오류가 발생했습니다.")
			}
		}()
		if strings.HasPrefix(r.URL.Path, "/api/") {
			w = &failLog{ResponseWriter: w, r: r}
		}
		next.ServeHTTP(w, r)
	})
}

// failLog는 API가 거절·실패한 요청(4xx·5xx)을 "방식 주소 상태 문구"로 로그에 남긴다 (행사 중 원인 확인용).
// 요청 본문(학번·이름 등)은 남기지 않는다. 응답 문구는 사용자에게 보여주는 안내문뿐이다.
type failLog struct {
	http.ResponseWriter
	r      *http.Request
	status int
}

func (f *failLog) WriteHeader(status int) {
	f.status = status
	f.ResponseWriter.WriteHeader(status)
}

func (f *failLog) Write(b []byte) (int, error) {
	if f.status == 0 {
		f.status = http.StatusOK
	}
	if f.status >= 400 {
		msg := string(b)
		if len(msg) > 200 {
			msg = msg[:200]
		}
		log.Printf("거절 %s %s %d %s", f.r.Method, f.r.URL.Path, f.status, strings.TrimSpace(msg))
	}
	return f.ResponseWriter.Write(b)
}

// Problem은 사용자에게 그대로 보여줘도 되는 오류다 (상태 코드 + 문구).
type Problem struct {
	Status int
	Msg    string
}

func (p *Problem) Error() string { return p.Msg }

func BadRequest(msg string) error { return &Problem{http.StatusBadRequest, msg} }
func Forbidden(msg string) error  { return &Problem{http.StatusForbidden, msg} }
func NotFound(msg string) error   { return &Problem{http.StatusNotFound, msg} }
func Conflict(msg string) error   { return &Problem{http.StatusConflict, msg} }

// Fail은 Problem이면 그 문구를, 아니면 일반 서버 오류를 응답한다.
func Fail(w http.ResponseWriter, err error) {
	var p *Problem
	if errors.As(err, &p) {
		Error(w, p.Status, p.Msg)
		return
	}
	Internal(w, err)
}

// Respond는 err가 있으면 Fail, 없으면 v를 200으로 보낸다.
func Respond(w http.ResponseWriter, v any, err error) {
	if err != nil {
		Fail(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, v)
}

func PathID(r *http.Request, name string) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue(name), 10, 64)
	if err != nil || id <= 0 {
		return 0, BadRequest("잘못된 주소입니다.")
	}
	return id, nil
}

// Done은 err가 있으면 Fail, 없으면 204(내용 없음)를 보낸다.
func Done(w http.ResponseWriter, err error) {
	if err != nil {
		Fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// CleanText는 앞뒤 공백과 보이지 않는 서식 문자(엑셀·복사에서 딸려 오는 글자 방향 표시 U+202D 등)를 지운다.
func CleanText(s string) string {
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, s))
}

// CleanID는 학번·사번용: CleanText에 더해 안쪽 공백까지 모두 지운다.
func CleanID(s string) string {
	return strings.Join(strings.Fields(CleanText(s)), "")
}
