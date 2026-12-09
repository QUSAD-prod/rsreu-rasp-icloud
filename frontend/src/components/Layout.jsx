import { useEffect, useState } from 'react'
import { NavLink, useNavigate } from 'react-router-dom'
import { AnimatePresence, motion } from 'framer-motion'
import { api, toast } from '../lib/api'
import { Icon, cx } from './ui'

const nav = [
  { to: '/', label: 'Обзор', icon: 'pulse', end: true },
  { to: '/subscriptions', label: 'Подписки', icon: 'link' },
  { to: '/archive', label: 'Архив', icon: 'archive' },
  { to: '/settings', label: 'Настройки', icon: 'settings' },
  { to: '/runs', label: 'Прогоны', icon: 'calendar' },
]

export default function Layout({ children }) {
  const navigate = useNavigate()
  const [toasts, setToasts] = useState([])

  useEffect(() => {
    const onToast = (e) => {
      const t = { id: Math.random(), ...e.detail }
      setToasts((p) => [...p, t])
      setTimeout(() => setToasts((p) => p.filter((x) => x.id !== t.id)), 3500)
    }
    window.addEventListener('app:toast', onToast)
    return () => window.removeEventListener('app:toast', onToast)
  }, [])

  const logout = async () => {
    await api('/api/logout', { method: 'POST', body: {} })
    navigate('/login')
  }

  return (
    <>
      <div className="bg-stage"><div className="blob b1" /><div className="blob b2" /><div className="blob b3" /></div>
      <div className="noise" />

      <div className="mx-auto flex min-h-screen w-full max-w-[1400px] gap-6 p-4 sm:p-6 lg:p-8">
        <aside className="glass sticky top-8 hidden h-[calc(100vh-4rem)] w-64 shrink-0 flex-col p-5 lg:flex">
          <div className="mb-8 flex items-center gap-3">
            <div className="grid h-11 w-11 place-items-center rounded-2xl bg-gradient-to-br from-accent to-accent-soft text-lg shadow-glow">📅</div>
            <div>
              <div className="text-sm font-semibold leading-tight text-white">РГРТУ</div>
              <div className="text-xs text-slate-400">расписание → Apple</div>
            </div>
          </div>
          <nav className="flex flex-col gap-1.5">
            {nav.map((n) => (
              <NavLink key={n.to} to={n.to} end={n.end}
                className={({ isActive }) => cx(
                  'flex items-center gap-3 rounded-2xl px-3.5 py-2.5 text-sm transition',
                  isActive ? 'bg-white/15 text-white shadow-glow' : 'text-slate-300 hover:bg-white/10')}>
                <Icon name={n.icon} /> {n.label}
              </NavLink>
            ))}
          </nav>
          <button onClick={logout} className="btn-ghost mt-auto w-full"><Icon name="logout" /> Выйти</button>
        </aside>

        <main className="min-w-0 flex-1">
          <div className="glass mb-5 flex items-center gap-2 overflow-x-auto p-2 lg:hidden">
            {nav.map((n) => (
              <NavLink key={n.to} to={n.to} end={n.end}
                className={({ isActive }) => cx('whitespace-nowrap rounded-xl px-3 py-2 text-sm',
                  isActive ? 'bg-white/15 text-white' : 'text-slate-300')}>
                {n.label}
              </NavLink>
            ))}
            <button onClick={logout} className="ml-auto rounded-xl px-3 py-2 text-sm text-slate-300">Выйти</button>
          </div>
          {children}
        </main>
      </div>

      <div className="pointer-events-none fixed bottom-5 left-1/2 z-50 flex w-full max-w-sm -translate-x-1/2 flex-col gap-2 px-4">
        <AnimatePresence>
          {toasts.map((t) => (
            <motion.div key={t.id}
              initial={{ opacity: 0, y: 20, scale: .96 }} animate={{ opacity: 1, y: 0, scale: 1 }}
              exit={{ opacity: 0, scale: .96 }}
              className={cx('glass px-4 py-3 text-sm',
                t.kind === 'bad' ? 'text-rose-200' : t.kind === 'warn' ? 'text-amber-200' : 'text-emerald-200')}>
              {t.message}
            </motion.div>
          ))}
        </AnimatePresence>
      </div>
    </>
  )
}