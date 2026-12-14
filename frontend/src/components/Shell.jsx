import { useState } from 'react'
import { Link } from 'react-router-dom'
import { Icon } from './ui'

function ThemeButton() {
  const [light, setLight] = useState(() => document.documentElement.dataset.theme === 'light')
  const label = light ? 'Включить тёмную тему' : 'Включить светлую тему'
  const toggle = () => {
    const next = light ? 'dark' : 'light'
    document.documentElement.dataset.theme = next
    document.querySelector('meta[name="theme-color"]').content = light ? '#030305' : '#f3f6ff'
    try { localStorage.setItem('rsreu_theme', next) } catch { /* Работает и без хранилища. */ }
    setLight(!light)
  }
  return <button className="theme-btn" type="button" aria-label={label} title={label} onClick={toggle}>
    <Icon name={light ? 'moon' : 'sun'} className="h-5 w-5" />
  </button>
}

export function Header({ children, actions, admin = false }) {
  return (
    <header className="masthead">
      <div className="site-width masthead-inner">
        <Link to={admin ? '/' : '/join'} className="wordmark" aria-label="QUSAD.prod — Расписание РГРТУ">
          QUSAD<span>.prod</span>
        </Link>
        {children}
        <div className="masthead-actions">
          {actions}
          <ThemeButton />
        </div>
      </div>
    </header>
  )
}

export function PublicPage({ login = false, children }) {
  return (
    <div className="public-page">
      <Header actions={
        <Link to={login ? '/join' : '/login'} className="public-link">
          {login ? 'Календарь группы' : 'Вход'} <Icon name="out" />
        </Link>
      } />
      <main className="site-width public-main">
        <div className="public-copy">
          <div className="eyebrow"><Icon name="calendar" /> РГРТУ <span aria-hidden="true">/</span> {login ? 'Управление' : 'Apple Calendar'}</div>
          <h1>Расписание<br /><span>радика.</span></h1>
          <p>{login ? 'Подписки, синхронизация и архив занятий в одной панели.' : 'Добавь пары в свой календарь. Если в расписании что-то изменится, подписка обновится сама.'}</p>
        </div>
        <div className="public-card">{children}</div>
      </main>
      <footer className="site-width public-footer">
        <span>Расписание РГРТУ</span>
        <a href="https://qusad-prod.com/" target="_blank" rel="noreferrer">QUSAD.prod <Icon name="out" /></a>
      </footer>
    </div>
  )
}
