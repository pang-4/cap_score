package auth

import (
	"sync"
	"time"
)

const (
	maxLoginFails = 5
	lockDuration  = time.Minute
)

// loginLimiter는 계정별 연속 로그인 실패를 세어 일정 횟수를 넘으면 잠시 막는다.
// 실제로 있는 계정만 기록하므로 메모리가 계정 수 이상으로 늘지 않는다.
type loginLimiter struct {
	mu    sync.Mutex
	fails map[string]*loginFailure
}

type loginFailure struct {
	count       int
	lockedUntil time.Time
}

func newLoginLimiter() *loginLimiter {
	return &loginLimiter{fails: make(map[string]*loginFailure)}
}

func (l *loginLimiter) Locked(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	f := l.fails[key]
	return f != nil && time.Now().Before(f.lockedUntil)
}

func (l *loginLimiter) Fail(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	f := l.fails[key]
	if f == nil {
		f = &loginFailure{}
		l.fails[key] = f
	}
	f.count++
	if f.count >= maxLoginFails {
		f.count = 0
		f.lockedUntil = time.Now().Add(lockDuration)
	}
}

func (l *loginLimiter) Reset(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.fails, key)
}
