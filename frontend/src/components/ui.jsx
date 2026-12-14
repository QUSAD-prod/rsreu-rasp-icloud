import { motion } from 'framer-motion'

const cx = (...a) => a.filter(Boolean).join(' ')

export const Card = ({ className = '', delay = 0, children, ...rest }) => (
  <motion.div
    initial={{ opacity: 0, y: 6 }} animate={{ opacity: 1, y: 0 }}
    transition={{ duration: .25, delay: delay / 2, ease: [.22, 1, .36, 1] }}
    className={cx('panel', className)} {...rest}
  >{children}</motion.div>
)

export const PageTitle = ({ title, sub, children, status }) => (
  <div className="page-title">
    <div className="min-w-0">
      <div className="flex flex-wrap items-center gap-x-4 gap-y-2">
        <h1>{title}</h1>
        {status}
      </div>
      {sub && <p>{sub}</p>}
    </div>
    {children && <div className="title-actions">{children}</div>}
  </div>
)

export const Title = ({ children, sub }) => (
  <div className="block-title">
    <h2>{children}</h2>
    {sub && <p>{sub}</p>}
  </div>
)

export const Button = ({ variant = 'ghost', className = '', ...p }) => (
  <button className={cx('btn-' + variant, className)} {...p} />
)

export const Field = ({ label, hint, children }) => (
  <label className="block min-w-0">
    <span className="label">{label}</span>
    {children}
    {hint && <span className="field-note">{hint}</span>}
  </label>
)

export const Input = (p) => <input {...p} className={cx('input', p.className)} />
export const Select = (p) => <select {...p} className={cx('input', p.className)} />

export const Toggle = ({ checked, onChange, label }) => (
  <button type="button" role="switch" aria-checked={checked} onClick={() => onChange(!checked)} className="switch">
    <span aria-hidden="true" />
    {label}
  </button>
)

export const Badge = ({ tone = 'slate', children }) => (
  <span className="badge" data-tone={tone}>{children}</span>
)

export const Spinner = ({ className = '' }) => (
  <span role="status" aria-label="Загрузка" className={cx('spinner', className)} />
)

export const Stat = ({ label, value, hint, delay = 0 }) => (
  <Card delay={delay} className="stat">
    <div className="stat-label">{label}</div>
    <div className="stat-number">{value}</div>
    {hint && <div className="field-note">{hint}</div>}
  </Card>
)

export const Empty = ({ children }) => (
  <div className="empty" role="status">{children}</div>
)

export const Icon = ({ name, className = 'h-4 w-4' }) => {
  const paths = {
    out: 'M6 18 18 6M6 6h12v12',
    arrow: 'M4 12h16m-7-7 7 7-7 7',
    sun: 'M12 2v2m0 16v2M2 12h2m16 0h2M4.93 4.93l1.42 1.42m11.3 11.3 1.42 1.42m0-14.14-1.42 1.42M6.35 17.65l-1.42 1.42M12 7.5a4.5 4.5 0 1 1 0 9 4.5 4.5 0 1 1 0-9',
    moon: 'M21 13A9 9 0 0 1 11 3a9 9 0 1 0 10 10Z',
    check: 'm4 12 5 5L20 6',
    refresh: 'M4 4v5h5M20 20v-5h-5M20 9A8 8 0 0 0 6 5.3L4 7m0 8a8 8 0 0 0 14 3.7l2-1.7',
    copy: 'M9 9h10v10H9zM5 15V5h10',
    download: 'M12 3v12m0 0 4-4m-4 4-4-4M4 21h16',
    calendar: 'M7 3v3m10-3v3M4 8h16M5 6h14a1 1 0 0 1 1 1v12a1 1 0 0 1-1 1H5a1 1 0 0 1-1-1V7a1 1 0 0 1 1-1z',
    archive: 'M3 7h18M5 7v12h14V7M9 11h6',
    settings: 'M12 15a3 3 0 1 0 0-6 3 3 0 0 0 0 6zM19.4 15a7.9 7.9 0 0 0 .1-3l1.6-1-2-3.4-1.9.6a8 8 0 0 0-2.6-1.5L14 4h-4l-.6 2.7a8 8 0 0 0-2.6 1.5l-1.9-.6-2 3.4 1.6 1a7.9 7.9 0 0 0 0 3l-1.6 1 2 3.4 1.9-.6a8 8 0 0 0 2.6 1.5L10 20h4l.6-2.7a8 8 0 0 0 2.6-1.5l1.9.6 2-3.4-1.7-1z',
    pulse: 'M3 12h4l2-6 3 12 2-6h7',
    logout: 'M15 12H4m0 0 3-3m-3 3 3 3M14 4h5v16h-5',
    plus: 'M12 5v14M5 12h14',
    x: 'M6 6l12 12M18 6 6 18',
    link: 'M10 13a5 5 0 0 0 7.5.5l3-3a5 5 0 0 0-7-7l-1.7 1.7M14 11a5 5 0 0 0-7.5-.5l-3 3a5 5 0 0 0 7 7l1.7-1.7',
  }
  return (
    <svg aria-hidden="true" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.7"
      strokeLinecap="round" strokeLinejoin="round" className={className}>
      <path d={paths[name] || ''} />
    </svg>
  )
}
