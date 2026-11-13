import { NavLink, Outlet } from 'react-router'

import { Button, Page } from '../../components/ui'
import { useAuth } from '../../lib/session'

const tabs = [
  { to: '/admin/roster', label: '명단·계정' },
  { to: '/admin/operations', label: '심사 운영' },
  { to: '/admin/results', label: '학생 심사 결과' },
  { to: '/admin/voting', label: '온라인 투표 결과' },
]

export function AdminLayout() {
  const { logout } = useAuth()
  return (
    <Page title="관리자" wide actions={<Button variant="ghost" onClick={logout}>로그아웃</Button>}>
      <nav className="tabs" aria-label="관리자 메뉴">
        {tabs.map((t) => (
          <NavLink key={t.to} to={t.to} className={({ isActive }) => (isActive ? 'tab tab--active' : 'tab')}>
            {t.label}
          </NavLink>
        ))}
      </nav>
      <Outlet />
    </Page>
  )
}
