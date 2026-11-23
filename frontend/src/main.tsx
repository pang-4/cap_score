import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import { BrowserRouter, Navigate, Route, Routes } from 'react-router'

import './styles.css'
import { AuthProvider, Guard } from './lib/auth'
import { AdminLayout } from './pages/admin/AdminLayout'
import { Operations } from './pages/admin/Operations'
import { Results } from './pages/admin/Results'
import { Roster } from './pages/admin/Roster'
import { Voting } from './pages/admin/Voting'
import { AdminLogin } from './pages/AdminLogin'
import { Home } from './pages/Home'
import { Judge } from './pages/Judge'
import { Login } from './pages/Login'
import { Vote } from './pages/Vote'
import { VoteCheck } from './pages/VoteCheck'

createRoot(document.getElementById('root')!).render(
  <StrictMode>
    <BrowserRouter>
      <AuthProvider>
        <Routes>
          <Route path="/" element={<Home />} />
          <Route path="/login" element={<Login />} />
          <Route path="/vote" element={<Vote />} />
          <Route path="/vote/check" element={<VoteCheck />} />
          <Route path="/judge" element={<Guard role="student"><Judge /></Guard>} />
          <Route path="/admin/login" element={<AdminLogin />} />
          <Route path="/admin" element={<Guard role="admin"><AdminLayout /></Guard>}>
            <Route index element={<Navigate to="roster" replace />} />
            <Route path="roster" element={<Roster />} />
            <Route path="operations" element={<Operations />} />
            <Route path="results" element={<Results />} />
            <Route path="voting" element={<Voting />} />
          </Route>
          <Route path="*" element={<Navigate to="/" replace />} />
        </Routes>
      </AuthProvider>
    </BrowserRouter>
  </StrictMode>,
)
