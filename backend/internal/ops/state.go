package ops

import (
	"context"

	"github.com/jackc/pgx/v5"

	"simsa/internal/httpx"
)

type Status string

const (
	Ready  Status = "ready"
	Open   Status = "open"
	Closed Status = "closed"
)

type State struct {
	Judging   Status `json:"judging"`
	Voting    Status `json:"voting"`
	Finalized bool   `json:"finalized"`
}

const stateSQL = `SELECT judging_status, voting_status, results_finalized FROM system_state`

func ReadState(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}) (State, error) {
	var s State
	err := q.QueryRow(ctx, stateSQL).Scan(&s.Judging, &s.Voting, &s.Finalized)
	return s, err
}

// LockState는 트랜잭션이 끝날 때까지 상태가 바뀌지 않게 공유 잠금을 건다.
// 학생 여러 명은 동시에 저장할 수 있고, 관리자의 시작·종료·확정은 진행 중인 저장이 끝난 뒤 반영된다.
func LockState(ctx context.Context, tx pgx.Tx) (State, error) {
	var s State
	err := tx.QueryRow(ctx, stateSQL+` FOR SHARE`).Scan(&s.Judging, &s.Voting, &s.Finalized)
	return s, err
}

// RequireJudgingOpen은 점수 입력·제출·제출 해제가 가능한 상태인지 확인한다.
func (s State) RequireJudgingOpen() error {
	switch {
	case s.Finalized:
		return httpx.Conflict("결과가 확정되어 변경할 수 없습니다.")
	case s.Judging == Ready:
		return httpx.Conflict("심사가 아직 시작되지 않았습니다.")
	case s.Judging == Closed:
		return httpx.Conflict("심사가 종료되었습니다.")
	}
	return nil
}

func (s State) RequireNotFinalized() error {
	if s.Finalized {
		return httpx.Conflict("결과가 확정되어 변경할 수 없습니다. 확정을 해제한 뒤 다시 시도하세요.")
	}
	return nil
}

// Transition은 관리자가 버튼으로 바꾸는 운영 상태 하나다.
// WHERE 조건이 맞지 않으면(이미 시작됨 등) 아무 행도 바뀌지 않고 FailMsg를 돌려준다.
type Transition struct {
	Action  string
	sql     string
	failMsg string
}

var (
	// 시작은 시작 전이거나 종료된 상태(잘못 종료한 경우 다시 시작)에서 가능하다. 결과가 확정되면 다시 열 수 없다.
	JudgingOpen = Transition{"judging.open",
		`UPDATE system_state SET judging_status = 'open', judging_opened_at = now(), judging_closed_at = NULL
		 WHERE judging_status <> 'open' AND NOT results_finalized`,
		"이미 진행 중이거나, 결과가 확정되어 심사를 시작할 수 없습니다."}
	JudgingClose = Transition{"judging.close",
		`UPDATE system_state SET judging_status = 'closed', judging_closed_at = now()
		 WHERE judging_status = 'open'`,
		"진행 중인 심사만 종료할 수 있습니다."}
	VotingOpen = Transition{"voting.open",
		`UPDATE system_state SET voting_status = 'open', voting_opened_at = now(), voting_closed_at = NULL
		 WHERE voting_status <> 'open'`,
		"이미 진행 중인 투표입니다."}
	VotingClose = Transition{"voting.close",
		`UPDATE system_state SET voting_status = 'closed', voting_closed_at = now()
		 WHERE voting_status = 'open'`,
		"진행 중인 투표만 종료할 수 있습니다."}
	ResultsFinalize = Transition{"results.finalize",
		`UPDATE system_state SET results_finalized = true, results_finalized_at = now()
		 WHERE NOT results_finalized AND judging_status = 'closed'`,
		"심사를 종료한 뒤에만 결과를 확정할 수 있습니다."}
	ResultsUnfinalize = Transition{"results.unfinalize",
		`UPDATE system_state SET results_finalized = false, results_finalized_at = NULL
		 WHERE results_finalized`,
		"확정된 결과가 없습니다."}
)

func (t Transition) Apply(ctx context.Context, tx pgx.Tx) error {
	tag, err := tx.Exec(ctx, t.sql)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return httpx.Conflict(t.failMsg)
	}
	return nil
}
