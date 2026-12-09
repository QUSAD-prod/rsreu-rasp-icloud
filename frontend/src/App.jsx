import { useEffect, useState } from 'react'
import { BrowserRouter, Navigate, Route, Routes } from 'react-router-dom'
import { basename } from './lib/config'
import { api } from './lib/api'
import Layout from './components/Layout'
import { Spinner } from './components/ui'
import Login from './pages/Login'
import Register from './pages/Register'
import Dashboard from './pages/Dashboard'
import Archive from './pages/Archive'
import Settings from './pages/Settings'
import Runs from './pages/Runs'
import Subscriptions from './pages/Subscriptions'

export default function App() {
  const [auth, setAuth] = useState(null)

  const check = () => api('/api/session').then((d) => setAuth(d.authenticated)).catch(() => setAuth(false))
  useEffect(() => { check() }, [])

  if (auth === null) {
    return <div className="grid min-h-screen place-items-center"><Spinner className="h-7 w-7" /></div>
  }

  return (
    <BrowserRouter basename={basename}>
      <Routes>
        <Route path="/join" element={<Register />} />
        <Route path="/login" element={auth ? <Navigate to="/" replace /> : <Login onSuccess={check} />} />
        <Route path="/*" element={auth ? (
          <Layout>
            <Routes>
              <Route path="/" element={<Dashboard />} />
              <Route path="/archive" element={<Archive />} />
              <Route path="/subscriptions" element={<Subscriptions />} />
              <Route path="/settings" element={<Settings />} />
              <Route path="/runs" element={<Runs />} />
              <Route path="*" element={<Navigate to="/" replace />} />
            </Routes>
          </Layout>
        ) : <Navigate to="/join" replace />} />
      </Routes>
    </BrowserRouter>
  )
}