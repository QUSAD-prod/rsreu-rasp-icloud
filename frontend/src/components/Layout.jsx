import { NavLink, useNavigate } from 'react-router-dom'
import { api, toast } from '../lib/api'
import { Icon } from './ui'
import { Header } from './Shell'

const nav = [
  { to: '/', label: 'Обзор', icon: 'pulse', end: true },
  { to: '/subscriptions', label: 'Подписки', icon: 'link' },
  { to: '/archive', label: 'Архив', icon: 'archive' },
  { to: '/settings', label: 'Настройки', icon: 'settings' },
  { to: '/runs', label: 'Журнал', icon: 'calendar' },
]

function Navigation({ mobile = false }) {
  return (
    <nav aria-label="Разделы панели" className={mobile ? 'mobile-nav' : 'site-nav'}>
      {nav.map(({to, end, label, icon}) =>
        <NavLink key={to} to={to} end={end}>
          {mobile && <Icon name={icon} className="h-5 w-5" />}
          {label}
        </NavLink>
      )}
    </nav>
  )
}

export default function Layout({ children, onLogout }) {
  const navigate = useNavigate()
  const logout = async () => {
    try {
      await api('/api/logout', { method: 'POST' })
      navigate('/login', { replace: true })
      onLogout()
    } catch (error) {
      toast(error.message, 'bad')
    }
  }

  return (
    <div className="admin-page">
      <Header admin actions={<button onClick={logout} className="btn-ghost"><Icon name="logout" /> Выйти</button>}>
        <Navigation />
      </Header>
      <main className="site-width workspace">{children}</main>
      <Navigation mobile />
    </div>
  )
}
