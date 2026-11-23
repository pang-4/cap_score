package limit

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestBucket(t *testing.T) {
	l := &limiter{rule: Rule{PerSec: 10, Burst: 3}, buckets: map[string]*bucket{}}
	now := time.Now()
	for i := range 3 {
		if !l.allow("a", now) {
			t.Fatalf("%d번째 요청이 막힘", i+1)
		}
	}
	if l.allow("a", now) {
		t.Fatal("한도를 넘었는데 통과")
	}
	if !l.allow("b", now) {
		t.Fatal("다른 IP까지 막힘")
	}
	if !l.allow("a", now.Add(100*time.Millisecond)) {
		t.Fatal("0.1초 뒤 1개가 다시 채워지지 않음")
	}
}

func TestClientIP(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "/api/options", nil)
	r.Header.Set("CF-Connecting-IP", "203.0.113.7")

	r.RemoteAddr = "127.0.0.1:5000" // 터널(로컬)에서 온 요청 → Cloudflare 헤더 믿음
	if got := ClientIP(r); got != "203.0.113.7" {
		t.Fatalf("터널 요청 IP: %s", got)
	}
	r.RemoteAddr = "198.51.100.9:5000" // 밖에서 직접 온 요청 → 위조 가능한 헤더 무시
	if got := ClientIP(r); got != "198.51.100.9" {
		t.Fatalf("직접 요청 IP: %s", got)
	}
}
