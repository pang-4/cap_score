// Package limit은 IP마다 API 요청 수를 제한해 봇·반복 요청이 서버를 독차지하지 못하게 한다.
//
// 학교 와이파이처럼 수백 명이 같은 IP로 나가는 경우가 있으므로 한도는 넉넉하게 잡는다.
// 사람이 쓰는 속도로는 걸리지 않고, 1초에 수십~수백 번 두드리는 자동화 요청만 걸린다.
package limit

import (
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"simsa/internal/httpx"
)

// Rule은 토큰 버킷 규칙이다: 1초에 PerSec개씩 채워지고 최대 Burst개까지 한꺼번에 쓸 수 있다.
type Rule struct {
	PerSec float64
	Burst  float64
}

var (
	// 부하 테스트(같은 IP 300명 동시 투표) 기준: 한꺼번에 300건은 통과, 이후 초당 20건씩.
	// 넘치는 요청은 화면이 1~2초 뒤 자동으로 다시 보낸다 (frontend/src/lib/api.ts).
	ReadRule  = Rule{PerSec: 50, Burst: 300} // API 조회 (GET)
	WriteRule = Rule{PerSec: 20, Burst: 300} // 투표·로그인·저장 (POST/PUT)
)

type bucket struct {
	tokens float64
	last   time.Time
}

type limiter struct {
	rule    Rule
	mu      sync.Mutex
	buckets map[string]*bucket
}

func newLimiter(rule Rule) *limiter {
	l := &limiter{rule: rule, buckets: map[string]*bucket{}}
	go l.sweep()
	return l
}

func (l *limiter) allow(key string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	b, ok := l.buckets[key]
	if !ok {
		b = &bucket{tokens: l.rule.Burst, last: now}
		l.buckets[key] = b
	}
	b.tokens = min(l.rule.Burst, b.tokens+now.Sub(b.last).Seconds()*l.rule.PerSec)
	b.last = now
	if b.tokens < 1 {
		return false
	}
	b.tokens--
	return true
}

// sweep은 가득 찬(한동안 요청이 없던) 버킷을 지워 메모리가 쌓이지 않게 한다.
func (l *limiter) sweep() {
	full := time.Duration(l.rule.Burst/l.rule.PerSec*float64(time.Second)) + time.Minute
	for range time.Tick(time.Minute) {
		cutoff := time.Now().Add(-full)
		l.mu.Lock()
		for k, b := range l.buckets {
			if b.last.Before(cutoff) {
				delete(l.buckets, k)
			}
		}
		l.mu.Unlock()
	}
}

// ClientIP는 요청한 사람의 IP다. Cloudflare 터널은 이 PC 안(127.0.0.1)에서 들어오므로,
// 그때만 Cloudflare가 붙여 주는 CF-Connecting-IP를 믿는다 (밖에서 직접 온 요청의 위조 헤더는 무시).
func ClientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		if cf := strings.TrimSpace(r.Header.Get("CF-Connecting-IP")); net.ParseIP(cf) != nil {
			return cf
		}
	}
	return host
}

// API는 /api/ 요청에만 IP별 한도를 건다. 화면 파일은 Cloudflare가 캐시하므로 제한하지 않는다.
func API(read, write Rule, next http.Handler) http.Handler {
	reads, writes := newLimiter(read), newLimiter(write)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			l := reads
			if r.Method != http.MethodGet && r.Method != http.MethodHead {
				l = writes
			}
			if !l.allow(ClientIP(r), time.Now()) {
				w.Header().Set("Retry-After", "1")
				httpx.Error(w, http.StatusTooManyRequests, "요청이 너무 많습니다. 잠시 후 다시 시도하세요.")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}
