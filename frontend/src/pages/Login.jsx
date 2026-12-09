import { useState } from 'react'
import { Link } from 'react-router-dom'
import { motion } from 'framer-motion'
import { api } from '../lib/api'
import { Button, Input } from '../components/ui'

export default function Login({ onSuccess }) {
  const [password, setPassword] = useState('')
  const [err, setErr] = useState('')
  const [busy, setBusy] = useState(false)

  const submit = async (e) => {
    e.preventDefault(); setBusy(true); setErr('')
    try { await api('/api/login', { method: 'POST', body: { password } }); onSuccess() }
    catch (e) { setErr(e.message) } finally { setBusy(false) }
  }

  return (
    <div className="grid min-h-screen place-items-center p-6">
      <div className="bg-stage"><div className="blob b1" /><div className="blob b2" /><div className="blob b3" /></div>
      <div className="noise" />
      <motion.form onSubmit={submit}
        initial={{ opacity: 0, y: 24, scale: .97 }}
        animate={err ? { opacity: 1, y: 0, scale: 1, x: [0, -8, 8, -4, 0] } : { opacity: 1, y: 0, scale: 1 }}
        transition={{ duration: .5, ease: [.22, 1, .36, 1] }}
        className="glass w-full max-w-sm p-8">
        <div className="mb-6 grid h-14 w-14 place-items-center rounded-3xl bg-gradient-to-br from-accent to-accent-soft text-2xl shadow-glow">📅</div>
        <h1 className="text-2xl font-semibold tracking-tight text-white">Расписание РГРТУ</h1>
        <p className="mt-1 mb-6 text-sm text-slate-400">Панель синхронизации с Apple Calendar</p>
        <Input type="password" autoFocus placeholder="Пароль администратора"
          value={password} onChange={(e) => setPassword(e.target.value)} />
        {err && <p className="mt-3 text-sm text-rose-300">{err}</p>}
        <Button variant="primary" className="mt-5 w-full" disabled={busy || !password}>
          {busy ? 'Проверяю…' : 'Войти'}
        </Button>
        <p className="mt-4 text-center text-xs text-slate-500">
          Студент?{' '}
          <Link to="/join" className="text-accent hover:text-accent-soft">Получить календарь своей группы →</Link>
        </p>
      </motion.form>
    </div>
  )
}