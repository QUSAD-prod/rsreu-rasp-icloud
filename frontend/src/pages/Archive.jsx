import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { AnimatePresence, motion } from 'framer-motion'
import { api, exportUrl, fmtDate, fmtGroup, toast } from '../lib/api'
import { cfg } from '../lib/config'
import { Badge, Button, Card, Empty, Field, Icon, Input, PageTitle, Select, Spinner, Toggle } from '../components/ui'

const PAGE = 50
const WD = ['Пн', 'Вт', 'Ср', 'Чт', 'Пт', 'Сб', 'Вс']
const iso = (d) => `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`
const scheduleToday = () => {
  const parts = new Intl.DateTimeFormat('en-CA', {
    timeZone: cfg.timezone, year: 'numeric', month: '2-digit', day: '2-digit',
  }).formatToParts(new Date())
  const { year, month, day } = Object.fromEntries(parts.map(({ type, value }) => [type, value]))
  return new Date(Number(year), Number(month) - 1, Number(day))
}
const currentMonth = () => {
  const today = scheduleToday()
  return new Date(today.getFullYear(), today.getMonth(), 1)
}
const monthTitle = (d) => {
  const s = d.toLocaleDateString('ru-RU', { month: 'long', year: 'numeric' })
  return s.charAt(0).toUpperCase() + s.slice(1)
}

export default function Archive() {
  const [f, setF] = useState({ q: '', kind: '', removed: false, faculty: '', group: '' })
  const [month, setMonth] = useState(currentMonth)
  const [days, setDays] = useState({})
  const [total, setTotal] = useState(0)
  const [busy, setBusy] = useState(false)
  const [faculties, setFaculties] = useState([])
  const [groups, setGroups] = useState([])
  const agendaRef = useRef(null)
  const dayRef = useRef(null)
  const [drawer, setDrawer] = useState(null) // iso date
  const [dPage, setDPage] = useState(0)
  const [dData, setDData] = useState({ items: [], total: 0 })

  useEffect(() => {
    api('/api/catalog').then((d) => setFaculties(d.faculties || [])).catch((error) => toast(error.message, 'bad'))
  }, [])

  useEffect(() => {
    if (!f.faculty) return
    const controller = new AbortController()
    api('/api/catalog?faculty=' + f.faculty, { signal: controller.signal })
      .then((data) => setGroups(data.groups || []))
      .catch((error) => { if (!controller.signal.aborted) toast(error.message, 'bad') })
    return () => controller.abort()
  }, [f.faculty])

  const pickFaculty = (faculty) => {
    setF((filters) => ({ ...filters, faculty, group: '' }))
    setGroups([])
  }

  const range = useMemo(() => {
    const from = iso(month)
    const to = iso(new Date(month.getFullYear(), month.getMonth() + 1, 0))
    return { from, to }
  }, [month])

  const params = useCallback(() => ({
    ...range, q: f.q, kind: f.kind, faculty: f.faculty, group: f.group,
    removed: f.removed ? '1' : '',
  }), [range, f])

  // данные не запрашиваются, пока не выбраны факультет и группа
  const ready = Boolean(f.faculty && f.group)

  const [calendarError, setCalendarError] = useState('')
  const [dayBusy, setDayBusy] = useState(false)
  const [dayError, setDayError] = useState('')

  useEffect(() => {
    setDays({})
    setTotal(0)
    setCalendarError('')
    setBusy(ready)
    if (!ready) return

    const controller = new AbortController()
    const { signal } = controller
    const timer = setTimeout(async () => {
      try {
        const data = await api('/api/calendar?' + new URLSearchParams(params()), { signal })
        if (signal.aborted) return
        setDays(Object.fromEntries((data.days || []).map((day) => [day.date, day])))
        setTotal(data.total)
      } catch (error) {
        if (!signal.aborted) setCalendarError(error.message)
      } finally {
        if (!signal.aborted) setBusy(false)
      }
    }, 250)
    return () => { clearTimeout(timer); controller.abort() }
  }, [params, ready])

  useEffect(() => {
    if (!drawer || !ready) return
    const controller = new AbortController()
    const { signal } = controller
    setDayBusy(true)
    setDayError('')
    api('/api/events?' + new URLSearchParams({
      ...params(), from: drawer, to: drawer, limit: PAGE, offset: dPage * PAGE,
    }), { signal })
      .then((data) => { if (!signal.aborted) setDData({ ...data, items: data.items || [] }) })
      .catch((error) => { if (!signal.aborted) setDayError(error.message) })
      .finally(() => { if (!signal.aborted) setDayBusy(false) })
    return () => controller.abort()
  }, [drawer, dPage, params, ready])

  useEffect(() => {
    if (!drawer) return
    const scroll = document.body.style.overflow
    document.body.style.overflow = 'hidden'
    const handleKey = (event) => {
      if (event.key === 'Escape') setDrawer(null)
      if (event.key !== 'Tab') return
      const buttons = agendaRef.current?.querySelectorAll('button:enabled')
      if (!buttons?.length) return
      const first = buttons[0], last = buttons[buttons.length - 1]
      if (event.shiftKey && document.activeElement === first) {
        event.preventDefault()
        last.focus()
      } else if (!event.shiftKey && document.activeElement === last) {
        event.preventDefault()
        first.focus()
      }
    }
    const opener = dayRef.current
    window.addEventListener('keydown', handleKey)
    return () => {
      document.body.style.overflow = scroll
      window.removeEventListener('keydown', handleKey)
      opener?.focus({ preventScroll: true })
    }
  }, [drawer])

  const openDay = (date, button) => {
    dayRef.current = button
    setDData({ items: [], total: 0 })
    setDayBusy(true)
    setDrawer(date)
    setDPage(0)
  }
  const set = (k) => (v) => setF((p) => ({ ...p, [k]: v }))
  const shift = (n) => setMonth((m) => new Date(m.getFullYear(), m.getMonth() + n, 1))

  const cells = useMemo(() => {
    const first = new Date(month)
    const lead = (first.getDay() + 6) % 7
    const count = new Date(month.getFullYear(), month.getMonth() + 1, 0).getDate()
    const out = Array(lead).fill(null)
    for (let d = 1; d <= count; d++) out.push(iso(new Date(month.getFullYear(), month.getMonth(), d)))
    while (out.length % 7) out.push(null)
    return out
  }, [month])

  const today = iso(scheduleToday())

  return (
    <div className="space-y-5">
      <PageTitle title="Архив"
        sub={!ready ? 'Выбери факультет и группу, чтобы увидеть расписание.' :
          busy ? 'Загрузка расписания…' : calendarError ? 'Не удалось загрузить месяц' : `Записей за месяц: ${total}`}>
        {ready ? (
          <a className="btn-ghost" href={exportUrl(params())}><Icon name="download" /> CSV за месяц</a>
        ) : (
          <Button disabled><Icon name="download" /> CSV за месяц</Button>
        )}
      </PageTitle>
      <Card className="filters">
        <Field label="Факультет">
          <Select value={f.faculty} onChange={(e) => pickFaculty(e.target.value)}>
            <option value="">Выбери из списка</option>
            {faculties.map((s) => <option key={s.value} value={s.value}>{s.label}</option>)}
          </Select>
        </Field>
        <Field label="Группа">
          <Select value={f.group} disabled={!f.faculty} onChange={(e) => set('group')(e.target.value)}>
            <option value="">Выбери из списка</option>
            {groups.map((g) => <option key={g.value} value={g.value}>{g.label}</option>)}
          </Select>
        </Field>
        <Field label="Поиск">
          <Input type="search" placeholder="Предмет, преподаватель, аудитория" value={f.q} onChange={(e) => set('q')(e.target.value)} />
        </Field>
        <Field label="Тип занятия">
          <Select value={f.kind} onChange={(e) => set('kind')(e.target.value)}>
            <option value="">Все</option>
            {['Лек', 'Лаб', 'Упр', 'Конс', 'Экз', 'Зач'].map((k) => <option key={k}>{k}</option>)}
          </Select>
        </Field>
        <Toggle checked={f.removed} onChange={set('removed')} label="Снятые пары" />
      </Card>

      {ready && (
        <Card className="calendar-panel">
          <div className="month-toolbar">
            <div className="month-switch">
              <Button aria-label="Предыдущий месяц" onClick={() => shift(-1)}><Icon name="arrow" className="rotate-180" /></Button>
              <h2 aria-live="polite">{monthTitle(month)}</h2>
              <Button aria-label="Следующий месяц" onClick={() => shift(1)}><Icon name="arrow" /></Button>
            </div>
            {busy && <Spinner />}
            <Button onClick={() => setMonth(currentMonth())}>Сегодня</Button>
          </div>

          <div className="calendar" aria-busy={busy}>
            {WD.map((w) => <div key={w} className="weekday">{w}</div>)}
            {cells.map((date, i) => {
              if (!date) return <div key={'x' + i} aria-hidden="true" />
              const day = days[date]
              const items = day?.items || []
              return (
                <button key={date} className="day" disabled={!day} aria-current={date === today ? 'date' : undefined}
                  aria-label={day ? `${fmtDate(date)} · занятий: ${day.total}` : fmtDate(date)}
                  aria-haspopup={day ? 'dialog' : undefined} onClick={(event) => openDay(date, event.currentTarget)}>
                  <span className="day-header">
                    {+date.slice(8)}
                    {day && <span className="day-count">{day.total}</span>}
                  </span>
                  {day && (
                    <span className="day-content">
                      {items.map((e) => (
                        <span key={e.id} className="day-event">
                          <time>{e.start}</time> {e.subject}
                          <span className="subtle"> · {fmtGroup(e)}</span>
                        </span>
                      ))}
                      {day.total > items.length && <span className="text-accent">Ещё {day.total - items.length}</span>}
                    </span>
                  )}
                </button>
              )
            })}
          </div>
          {calendarError && <p role="alert" className="pt-4 text-sm bad">{calendarError}</p>}
          {!busy && !calendarError && total === 0 && <Empty>В этом месяце записей нет</Empty>}
        </Card>
      )}

      <AnimatePresence>
        {drawer && (
          <>
            <motion.div initial={{ opacity: 0 }} animate={{ opacity: 1 }} exit={{ opacity: 0 }}
              className="fixed inset-0 z-40 bg-black/50" onClick={() => setDrawer(null)} />
            <motion.aside initial={{ x: '100%' }} animate={{ x: 0 }} exit={{ x: '100%' }}
              transition={{ type: 'spring', damping: 30, stiffness: 300 }}
              ref={agendaRef} role="dialog" aria-modal="true" aria-labelledby="agenda-heading"
              className="agenda fixed right-0 top-0 z-50 flex h-full w-full max-w-md flex-col">
              <div className="mb-4 flex items-center justify-between gap-3">
                <div>
                  <h2 id="agenda-heading">{fmtDate(drawer)}</h2>
                  <p className="text-xs muted">{dayBusy ? 'Загрузка…' : `Занятий за день: ${dData.total}`}</p>
                </div>
                <Button className="!px-3" aria-label="Закрыть расписание дня" autoFocus onClick={() => setDrawer(null)}><Icon name="x" /></Button>
              </div>
              <div className="flex-1 space-y-2 overflow-auto">
                {dayBusy ? <Empty>Загрузка…</Empty> : dayError ? <p role="alert" className="text-sm bad">{dayError}</p> : dData.items.length === 0 ? <Empty>Пусто</Empty> : dData.items.map((e) => (
                  <div key={e.id} className="agenda-event">
                    <div className="flex flex-wrap items-center gap-2 text-sm">
                      <span className="agenda-time">{e.start}–{e.end}</span>
                      {e.kind && <Badge tone="info">{e.kind}</Badge>}
                      {!e.active && <Badge tone="bad">снято</Badge>}
                      <span className="min-w-0 break-words text-xs muted">{fmtGroup(e)}</span>
                    </div>
                    <div className="mt-2 text-base font-medium">{e.subject}</div>
                    <div className="mt-1 text-sm muted">
                      {[e.subgroup && `п.г. ${e.subgroup}`, e.teacher, e.room].filter(Boolean).join(' · ')}
                    </div>
                  </div>
                ))}
              </div>
              <div className="mt-3 flex items-center justify-between gap-3 agenda-pager pt-3">
                <Button disabled={dayBusy || dPage === 0} aria-label="Предыдущая страница" onClick={() => setDPage((p) => p - 1)}>←</Button>
                <span className="text-xs muted">стр. {dPage + 1} из {Math.max(1, Math.ceil(dData.total / PAGE))}</span>
                <Button disabled={dayBusy || (dPage + 1) * PAGE >= dData.total} aria-label="Следующая страница" onClick={() => setDPage((p) => p + 1)}>→</Button>
              </div>
            </motion.aside>
          </>
        )}
      </AnimatePresence>
    </div>
  )
}
