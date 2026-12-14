import { lazy, Suspense, useEffect, useState } from 'react'
import { BrowserRouter, Navigate, Route, Routes } from 'react-router-dom'
import { basename } from './lib/config'
import { api } from './lib/api'
import Layout from './components/Layout'
import { Toasts } from './components/Toasts'
import { Spinner } from './components/ui'
const Login = lazy(() => import('./pages/Login'))
import Register from './pages/Register'
const Dashboard = lazy(() => import('./pages/Dashboard'))
const Archive = lazy(() => import('./pages/Archive'))
const Settings = lazy(() => import('./pages/Settings'))
const Runs = lazy(() => import('./pages/Runs'))
const Subscriptions = lazy(() => import('./pages/Subscriptions'))

export default function App() {
  const [auth, setAuth] = useState(null)

  useEffect(() => {
    const controller = new AbortController()
    api('/api/session', { signal: controller.signal })
      .then((d) => setAuth(d.authenticated))
      .catch(() => { if (!controller.signal.aborted) setAuth(false) })
    const expire = () => setAuth(false)
    window.addEventListener('app:session-expired', expire)
    return () => {
      controller.abort()
      window.removeEventListener('app:session-expired', expire)
    }
  }, [])

  if (auth === null) {
    return <div className="grid min-h-screen place-items-center"><Spinner className="h-7 w-7" /></div>
  }

  return (
    <BrowserRouter basename={basename}>
      <Toasts />
      <Suspense fallback={<div className="grid min-h-48 place-items-center"><Spinner /></div>}>
        <Routes>
          <Route path="/join" element={<Register />} />
          <Route path="/login" element={auth ? <Navigate to="/" replace /> : <Login onSuccess={() => setAuth(true)} />} />
          <Route path="/*" element={auth ? (
            <Layout onLogout={() => setAuth(false)}>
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
      </Suspense>
    </BrowserRouter>
  )
}