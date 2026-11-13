import { Link } from 'react-router'

export function Home() {
  return (
    <div className="page home">
      <header className="home__hero">
        <p className="home__eyebrow">작품 발표회</p>
        <h1>심사·투표</h1>
        <p className="muted">들어갈 곳을 선택하세요.</p>
      </header>

      <nav className="home__choices">
        <Link to="/login" className="choice">
          <span className="choice__icon" aria-hidden>📝</span>
          <span className="choice__text">
            <strong>학생 심사단</strong>
            <span>학번으로 로그인해서 작품 점수를 입력합니다.</span>
          </span>
          <span className="choice__arrow" aria-hidden>›</span>
        </Link>
        <Link to="/vote" className="choice">
          <span className="choice__icon" aria-hidden>🗳️</span>
          <span className="choice__text">
            <strong>온라인 투표</strong>
            <span>학부별로 마음에 드는 작품 1·2·3위를 고릅니다.</span>
          </span>
          <span className="choice__arrow" aria-hidden>›</span>
        </Link>
      </nav>
    </div>
  )
}
