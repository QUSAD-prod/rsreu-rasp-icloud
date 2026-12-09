import { motion } from 'framer-motion'

export const cx = (...a) => a.filter(Boolean).join(' ')

export const Card = ({ className = '', delay = 0, children, ...rest }) => (
  <motion.div
    initial={{ opacity: 0, y: 14 }} animate={{ opacity: 1, y: 0 }}
    transition={{ duration: .4, delay, ease: [.22, 1, .36, 1] }}
    className={cx('glass p-5 sm:p-6', className)} {...rest}
  >{children}</motion.div>
)

export const Title = ({ children, sub }) => (
  <div className="mb-5">
    <h2 className="text-lg font-semibold tracking-tight text-white">{children}</h2>
    {sub && <p className="mt-1 text-sm text-slate-400">{sub}</p>}
  </div>
)

export const Button = ({ variant = 'ghost', className = '', ...p }) => (
  <button className={cx(`btn-${variant}`, className)} {...p} />
)

export const Field = ({ label, hint, children }) => (
  <label className="block">
    <span className="label">{label}</span>
    {children}
    {hint && <span className="mt-1.5 block text-xs text-slate-500">{hint}</span>}
  </label>
)

export const Input = (p) => <input {...p} className={cx('input', p.className)} />
export const Select = (p) => <select {...p} className={cx('input', p.className)} />

export const Toggle = ({ checked, onChange, label }) => (
  <button type="button" onClick={() => onChange(!checked)}
    className="flex items-center gap-3 text-sm text-slate-200">
    <span className={cx('relative h-6 w-11 rounded-full border transition',
      checked ? 'border-accent/60 bg-accent/40' : 'border-white/15 bg-white/10')}>
      <span className={cx('absolute top-0.5 rounded-full bg-white transition-all',
        checked ? 'left-[22px]' : 'left-0.5')} style={{ height: 18, width: 18 }} />
    </span>
    {label}
  </button>
)

export const Badge = ({ tone = 'slate', children }) => {
  const tones = {
    ok: 'border-emerald-400/30 bg-emerald-400/15 text-emerald-200',
    warn: 'border-amber-400/30 bg-amber-400/15 text-amber-200',
    bad: 'border-rose-400/30 bg-rose-400/15 text-rose-200',
    info: 'border-sky-400/30 bg-sky-400/15 text-sky-200',
    slate: 'border-white/15 bg-white/10 text-slate-200',
  }
  return <span className={cx('badge whitespace-nowrap', tones[tone])}>{children}</span>
}

export const Spinner = ({ className = '' }) => (
  <span className={cx('inline-block h-4 w-4 animate-spin rounded-full border-2 border-white/30 border-t-white', className)} />
)

export const Stat = ({ label, value, hint, delay = 0 }) => (
  <Card delay={delay} className="!p-5">
    <div className="text-xs uppercase tracking-wider text-slate-400">{label}</div>
    <div className="mt-2 text-3xl font-semibold tracking-tight text-white">{value}</div>
    {hint && <div className="mt-1 text-xs text-slate-500">{hint}</div>}
  </Card>
)

export const Empty = ({ children }) => (
  <div className="py-12 text-center text-sm text-slate-400">{children}</div>
)

export const Icon = ({ name, className = 'h-4 w-4' }) => {
  const paths = {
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
    <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.7"
      strokeLinecap="round" strokeLinejoin="round" className={className}>
      <path d={paths[name] || ''} />
    </svg>
  )
}