package auth

import (
	"context"
	"errors"

	"golang.org/x/crypto/bcrypt"
)

const (
	bcryptCost      = bcrypt.DefaultCost
	maxPasswordLen  = 72 // bcrypt가 처리하는 최대 바이트 수
	InitialPassword = "1111"
)

// Hasher는 bcrypt 계산을 정해진 개수만큼만 동시에 실행한다.
// 로그인이 몰려도 CPU를 다 쓰지 않고 차례대로 처리하기 위함.
type Hasher struct {
	slots chan struct{}
	dummy []byte
}

func NewHasher(concurrency int) *Hasher {
	dummy, err := bcrypt.GenerateFromPassword([]byte("timing-dummy"), bcryptCost)
	if err != nil {
		panic(err)
	}
	return &Hasher{slots: make(chan struct{}, concurrency), dummy: dummy}
}

func (h *Hasher) run(ctx context.Context, fn func()) error {
	select {
	case h.slots <- struct{}{}:
		defer func() { <-h.slots }()
		fn()
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (h *Hasher) Hash(ctx context.Context, password string) (string, error) {
	var hash []byte
	var err error
	if runErr := h.run(ctx, func() { hash, err = bcrypt.GenerateFromPassword([]byte(password), bcryptCost) }); runErr != nil {
		return "", runErr
	}
	return string(hash), err
}

// Verify는 비밀번호가 해시와 맞는지 확인한다. 계정이 없어서 hash가 비어 있어도
// 같은 시간이 걸리도록 더미 해시와 비교한다 (계정 존재 여부를 숨기기 위함).
func (h *Hasher) Verify(ctx context.Context, hash, password string) (bool, error) {
	target := []byte(hash)
	if hash == "" {
		target = h.dummy
	}
	var err error
	if runErr := h.run(ctx, func() { err = bcrypt.CompareHashAndPassword(target, []byte(password)) }); runErr != nil {
		return false, runErr
	}
	if errors.Is(err, bcrypt.ErrMismatchedHashAndPassword) {
		return false, nil
	}
	return err == nil && hash != "", err
}
