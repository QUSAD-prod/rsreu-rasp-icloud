import { useCallback, useEffect, useMemo, useState } from 'react'
import { AnimatePresence, motion } from 'framer-motion'
import { api, exportUrl, fmtDate, fmtGroup, toast } from '../lib/api'
import { Badge, Button, Card, Empty, Field, Icon, Input, Select, Spinner, Toggle } from '../components/ui'

const PAGE = 50
const WD = ['Пн', 'Вт', 'Ср', 'Чт', 'Пт', 'Сб', 'Вс']
const iso = (d) => `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`
const monthTitle = (d) => {
  const s = d.toLocaleDateString('ru-RU', { month: 'long', year: 'numeric' })
  return s.charAt(0).toUpperCase() + s.slice(1)
}

export default function Archive() {
  const [f, setF] = useState({ q: '', kind: '', removed: false, faculty: '', group: '' })
  const [month, setMonth] = useState(() => { const d = new Date(); return new Date(d.getFullYear(), d.getMonth(), 1) })
  const [days, setDays] = useState({})
  const [total, setTotal] = useState(0)
  const [busy, setBusy] = useState(false)
  const [faculties, setFaculties] = useState([])
  const [groups, setGroups] = useState([])
  const [drawer, setDrawer] = useState(null) // iso date
  const [dPage, setDPage] = useState(0)
  const [dData, setDData] = useState({ items: [], total: 0 })

  useEffect(() => {
    api('/api/catalog').then((d) => setFaculties(d.faculties || [])).catch(() => {})
  }, [])

  const pickFaculty = async (fac) => {
    setF((p) => ({ ...p, faculty: fac, group: '' }))
    setGroups([])
    if (!fac) return
    try { setGroups((await api('/api/catalog?faculty=' + fac)).groups || []) }
    catch (e) { toast(e.message, 'bad') }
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

  const load = useCallback(async () => {
    if (!ready) { setDays({}); setTotal(0); return }
    setBusy(true)
    try {
      const d = await api('/api/calendar?' + new URLSearchParams(params()))
      const map = {}
      for (const day of d.days || []) map[day.date] = day
      setDays(map); setTotal(d.total)
    } catch (e) { toast(e.message, 'bad') } finally { setBusy(false) }
  }, [params, ready])

  useEffect(() => { const t = setTimeout(load, 250); return () => clearTimeout(t) }, [load])

  const loadDrawer = useCallback(async () => {
    if (!drawer) return
    try {
      setDData(await api('/api/events?' + new URLSearchParams({
        ...params(), from: drawer, to: drawer, limit: PAGE, offset: dPage * PAGE,
      })))
    } catch (e) { toast(e.message, 'bad') }
  }, [drawer, dPage, params])

  useEffect(() => { loadDrawer() }, [loadDrawer])

  const openDay = (date) => { setDrawer(date); setDPage(0) }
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

  const today = iso(new Date())

  return (
    <div className="space-y-5">
      <Card>
        <div className="mb-4 flex flex-wrap items-end justify-between gap-3">
          <div>
            <h1 className="text-2xl font-semibold tracking-tight text-white">Архив расписания</h1>
            <p className="mt-1 text-sm text-slate-400">
              {ready
                ? `${total} записей в диапазоне — единая БД, хранится навсегда`
                : 'Выберите факультет и группу — календарь загружается только после выбора'}
            </p>
          </div>
          {ready ? (
            <a className="btn-ghost" href={exportUrl({ q: f.q, kind: f.kind, faculty: f.faculty, group: f.group, removed: f.removed ? '1' : '' })}>
              <Icon name="download" /> CSV по фильтру
            </a>
          ) : (
            <span className="btn-ghost cursor-not-allowed opacity-40"><Icon name="download" /> CSV по фильтру</span>
          )}
        </div>

        <div className="grid gap-3 sm:grid-cols-2 xl:grid-cols-5">
          <Field label="Факультет">
            <Select value={f.faculty} onChange={(e) => pickFaculty(e.target.value)}>
              <option value="">— выберите —</option>
              {faculties.map((s) => <option key={s.value} value={s.value}>{s.label}</option>)}
            </Select>
          </Field>
          <Field label="Группа">
            <Select value={f.group} disabled={!f.faculty} onChange={(e) => set('group')(e.target.value)}>
              <option value="">— выберите —</option>
              {groups.map((g) => <option key={g.value} value={g.value}>{g.label}</option>)}
            </Select>
          </Field>
          <Field label="Поиск">
            <Input placeholder="предмет, преподаватель, аудитория" value={f.q} onChange={(e) => set('q')(e.target.value)} />
          </Field>
          <Field label="Тип занятия">
            <Select value={f.kind} onChange={(e) => set('kind')(e.target.value)}>
              <option value="">все</option>
              {['Лек', 'Лаб', 'Упр', 'Конс', 'Экз', 'Зач'].map((k) => <option key={k}>{k}</option>)}
            </Select>
          </Field>
          <div className="flex items-end pb-2">
            <Toggle checked={f.removed} onChange={set('removed')} label="снятые пары" />
          </div>
        </div>
      </Card>

      {!ready ? (
        <Card><Empty>Выберите факультет и группу, чтобы увидеть календарь</Empty></Card>
      ) : (
      <Card className="!p-4 sm:!p-5">
        <div className="mb-4 flex flex-wrap items-center justify-between gap-3">
          <div className="flex items-center gap-2">
            <Button className="!px-3" onClick={() => shift(-1)}>←</Button>
            <h2 className="min-w-44 text-center text-lg font-semibold tracking-tight text-white">{monthTitle(month)}</h2>
            <Button className="!px-3" onClick={() => shift(1)}>→</Button>
            <Button onClick={() => { const d = new Date(); setMonth(new Date(d.getFullYear(), d.getMonth(), 1)) }}>Сегодня</Button>
          </div>
          {busy && <Spinner />}
        </div>

        <div className="grid grid-cols-7 gap-1.5">
          {WD.map((w) => <div key={w} className="pb-1 text-center text-xs font-semibold uppercase tracking-wider text-slate-400">{w}</div>)}
          {cells.map((date, i) => {
            if (!date) return <div key={'x' + i} className="min-h-24 rounded-xl bg-white/[.02]" />
            const day = days[date]
            const isToday = date === today
            return (
              <button key={date} onClick={() => day && openDay(date)}
                className={`min-h-24 rounded-xl border p-1.5 text-left align-top transition ${
                  isToday ? 'border-accent/60 bg-accent/10' : 'border-white/10 bg-white/[.04] hover:bg-white/[.09]'
                } ${day ? '' : 'opacity-60'}`}>
                <div className="mb-1 flex items-center justify-between gap-1">
                  <span className={`text-xs font-semibold ${isToday ? 'text-accent' : 'text-slate-300'}`}>{+date.slice(8)}</span>
                  {day && <span className="rounded-full bg-white/10 px-1.5 text-[10px] text-slate-300">{day.total}</span>}
                </div>
                <div className="space-y-0.5">
                  {(day?.items || []).map((e) => (
                    <div key={e.id} className="truncate rounded-md bg-white/[.07] px-1 py-0.5 text-[10px] leading-tight text-slate-200">
                      <span className="text-slate-400">{e.start}</span> {e.subject}
                      <span className="text-slate-500"> · {fmtGroup(e)}</span>
                    </div>
                  ))}
                  {day && day.total > day.items.length && (
                    <div className="px-1 text-[10px] text-accent">+{day.total - day.items.length} ещё…</div>
                  )}
                </div>
              </button>
            )
          })}
        </div>
        {!busy && total === 0 && <Empty>В этом месяце записей нет</Empty>}
      </Card>
      )}

      <AnimatePresence>
        {drawer && (
          <>
            <motion.div initial={{ opacity: 0 }} animate={{ opacity: 1 }} exit={{ opacity: 0 }}
              className="fixed inset-0 z-40 bg-black/50" onClick={() => setDrawer(null)} />
            <motion.aside initial={{ x: '100%' }} animate={{ x: 0 }} exit={{ x: '100%' }}
              transition={{ type: 'spring', damping: 30, stiffness: 300 }}
              className="glass fixed right-0 top-0 z-50 flex h-full w-full max-w-md flex-col p-5">
              <div className="mb-4 flex items-center justify-between gap-3">
                <div>
                  <h2 className="text-lg font-semibold text-white">{fmtDate(drawer)}</h2>
                  <p className="text-xs text-slate-400">{dData.total} записей за день</p>
                </div>
                <Button className="!px-3" onClick={() => setDrawer(null)}><Icon name="x" /></Button>
              </div>
              <div className="flex-1 space-y-2 overflow-auto">
                {dData.items.length === 0 ? <Empty>Пусто</Empty> : dData.items.map((e) => (
                  <div key={e.id} className="glass-soft p-3">
                    <div className="flex items-center gap-2 text-sm">
                      <span className="font-semibold text-white">{e.start}–{e.end}</span>
                      {e.kind && <Badge tone="info">{e.kind}</Badge>}
                      {!e.active && <Badge tone="bad">снято</Badge>}
                      <span className="ml-auto shrink-0 whitespace-nowrap text-xs text-slate-400">{fmtGroup(e)}</span>
                    </div>
                    <div className="mt-1 text-sm font-medium text-white">{e.subject}</div>
                    <div className="mt-0.5 text-xs text-slate-400">
                      {[e.subgroup && `п.г. ${e.subgroup}`, e.teacher, e.room].filter(Boolean).join(' · ')}
                    </div>
                  </div>
                ))}
              </div>
              <div className="mt-3 flex items-center justify-between gap-3 border-t border-white/10 pt-3">
                <Button disabled={dPage === 0} onClick={() => setDPage((p) => p - 1)}>←</Button>
                <span className="text-xs text-slate-400">стр. {dPage + 1} из {Math.max(1, Math.ceil(dData.total / PAGE))}</span>
                <Button disabled={(dPage + 1) * PAGE >= dData.total} onClick={() => setDPage((p) => p + 1)}>→</Button>
              </div>
            </motion.aside>
          </>
        )}
      </AnimatePresence>
    </div>
  )
}
