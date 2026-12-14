import { useState } from 'react'
import { Link } from 'react-router-dom'
import { PublicPage } from '../components/Shell'
import { api } from '../lib/api'
import { Button, Field, Icon, Input, Title } from '../components/ui'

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
    <PublicPage login>
      <form className="panel join-panel" onSubmit={submit}>
        <Title sub="Панель синхронизации с Apple Calendar">Вход для администратора</Title>
        <Field label="Пароль администратора">
          <Input type="password" autoComplete="current-password" autoFocus required
            value={password} onChange={(e) => setPassword(e.target.value)} />
        </Field>
        {err && <p role="alert" className="mt-3 text-sm bad">{err}</p>}
        <Button type="submit" variant="primary" className="submit" disabled={busy || !password}>
          {busy ? 'Проверяю…' : 'Войти'} <Icon name="arrow" />
        </Button>
        <Link to="/join" className="text-link mt-4 inline-flex">Получить календарь группы</Link>
      </form>
    </PublicPage>
  )
}
