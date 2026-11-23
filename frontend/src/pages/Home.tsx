import { Link } from 'react-router'

import emblem from '../assets/emblem.webp'

export function Home() {
  return (
    <div className="home">
      <img src={emblem} alt="명지전문대학" className="home__emblem" width="200" height="200" />
      <div className="page home__inner">
        <header className="home__hero">
          <p className="home__eyebrow">산학AI융합지원센터</p>
          <p className="home__year">2026년</p>
          <h1>캡스톤디자인 경진대회</h1>
        </header>

        <nav className="home__choices">
          <Link to="/login" className="choice">
            <strong>학생 심사단</strong>
            <span>학번으로 로그인해 작품 점수를 입력합니다.</span>
          </Link>
          <Link to="/vote" className="choice">
            <strong>온라인 투표</strong>
            <span>학부별로 마음에 드는 작품 1·2·3위를 고릅니다.</span>
          </Link>
        </nav>
        <Link to="/vote/check" className="home__check">내 투표 확인 ›</Link>
      </div>
    </div>
  )
}
