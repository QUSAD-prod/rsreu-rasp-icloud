import { useCallback, useEffect, useState } from 'react'
import { api, exportUrl, fmtDate, toast } from '../lib/api'
import { Badge, Button, Card, Empty, Field, Icon, Input, Select, Toggle } from '../components/ui'

const PAGE = 50

export default function Archive() {
  const [f, setF] = useState({ from: '', to: '', q: '', kind: '', removed: false, faculty: '', group: '' })
  const [page, setPage] = useState(0)
  const [data, setData] = useState({ items: [], total: 0 })
  const [busy, setBusy] = useState(false)
  const [faculties, setFaculties] = useState([])
  const [groups, setGroups] = useState([])

  useEffect(() => {
    api('/api/catalog').then((d) => setFaculties(d.faculties || [])).catch(() => {})
  }, [])

  const pickFaculty = async (fac) => {
    setPage(0)
    setF((p) => ({ ...p, faculty: fac, group: '' }))
    setGroups([])
    if (!fac) return
    try {
      const d = await api('/api/catalog?faculty=' + fac)
      setGroups(d.groups || [])
    } catch (e) { toast(e.message, 'bad') }
  }

  const params = useCallback(() => ({
    from: f.from, to: f.to, q: f.q, kind: f.kind, faculty: f.faculty, group: f.group,
    removed: f.removed ? '1' : '', limit: PAGE, offset: page * PAGE,
  }), [f, page])

  const load = useCallback(async () => {
    setBusy(true)
    try { setData(await api('/api/events?' + new URLSearchParams(params()))) }
    catch (e) { toast(e.message, 'bad') } finally { setBusy(false) }
  }, [params])

  useEffect(() => { const t = setTimeout(load, 250); return () => clearTimeout(t) }, [load])
  const set = (k) => (v) => { setPage(0); setF((p) => ({ ...p, [k]: v })) }

  return (
    <div className="space-y-5">
      <Card>
        <div className="mb-4 flex flex-wrap items-end justify-between gap-3">
          <div>
            <h1 className="text-2xl font-semibold tracking-tight text-white">Архив расписания</h1>
            <p className="mt-1 text-sm text-slate-400">
              Найдено {data.total} записей — зеркало всех факультетов и групп, хранится навсегда, включая снятые пары
            </p>
          </div>
          <a className="btn-ghost" href={exportUrl(params())}><Icon name="download" /> CSV по фильтру</a>
        </div>

        <div className="grid gap-3 sm:grid-cols-2 xl:grid-cols-6">
          <Field label="Факультет">
            <Select value={f.faculty} onChange={(e) => pickFaculty(e.target.value)}>
              <option value="">все</option>
              {faculties.map((s) => <option key={s.value} value={s.value}>{s.label}</option>)}
            </Select>
          </Field>
          <Field label="Группа">
            <Select value={f.group} disabled={!f.faculty}
              onChange={(e) => { setPage(0); setF((p) => ({ ...p, group: e.target.value })) }}>
              <option value="">{f.faculty ? 'все' : '—'}</option>
              {groups.map((g) => <option key={g.value} value={g.value}>{g.label}</option>)}
            </Select>
          </Field>
          <Field label="С даты"><Input type="date" className="input" value={f.from} onChange={(e) => set('from')(e.target.value)} /></Field>
          <Field label="По дату"><Input type="date" className="input" value={f.to} onChange={(e) => set('to')(e.target.value)} /></Field>
          <Field label="Поиск">
            <Input placeholder="предмет, преподаватель, аудитория" value={f.q} onChange={(e) => set('q')(e.target.value)} />
          </Field>
          <Field label="Тип занятия">
            <Select value={f.kind} onChange={(e) => set('kind')(e.target.value)}>
              <option value="">все</option>
              {['Лек', 'Лаб', 'Упр', 'Конс', 'Экз', 'Зач'].map((k) => <option key={k}>{k}</option>)}
            </Select>
          </Field>
        </div>
        <div className="mt-4 flex flex-wrap items-center gap-4">
          <Toggle checked={f.removed} onChange={set('removed')} label="показывать снятые/перенесённые" />
          <Button onClick={() => { setF({ from: '', to: '', q: '', kind: '', removed: true, faculty: '', group: '' }); setGroups([]); setPage(0) }}>
            Весь архив
          </Button>
        </div>
      </Card>

      <Card className="!p-0 overflow-hidden">
        <div className="max-h-[65vh] overflow-auto">
          <table className="w-full border-collapse">
            <thead>
              <tr>
                {['Дата', 'Время', 'Тип', 'Предмет', 'Преподаватель', 'Место', 'Группа', 'Статус'].map((h) => (
                  <th key={h} className="th">{h}</th>
                ))}
              </tr>
            </thead>
            <tbody>
              {data.items.map((e) => (
                <tr key={e.id} className="border-t border-white/5 transition hover:bg-white/[.06]">
                  <td className="td whitespace-nowrap">
                    <div className="text-white">{e.date}</div>
                    <div className="text-xs text-slate-500">{fmtDate(e.date)}</div>
                  </td>
                  <td className="td whitespace-nowrap">{e.start}–{e.end}</td>
                  <td className="td">{e.kind && <Badge tone="info">{e.kind}</Badge>}</td>
                  <td className="td">
                    <div className="font-medium text-white">{e.subject}</div>
                    {e.subgroup && <div className="text-xs text-slate-400">подгруппа {e.subgroup}</div>}
                  </td>
                  <td className="td">{e.teacher || '—'}</td>
                  <td className="td whitespace-nowrap">{e.room || '—'}</td>
                  <td className="td whitespace-nowrap text-xs text-slate-400">фак. {e.faculty}<br />id {e.group}</td>
                  <td className="td">
                    {e.active ? <Badge tone="ok">актуально</Badge>
                      : <Badge tone="bad">снято {e.removed_at?.slice(0, 10)}</Badge>}
                    {e.sequence > 0 && <div className="mt-1 text-xs text-slate-500">изменений: {e.sequence}</div>}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
          {!busy && data.items.length === 0 && <Empty>Ничего не найдено</Empty>}
        </div>
        <div className="flex items-center justify-between gap-3 border-t border-white/10 p-4">
          <Button disabled={page === 0} onClick={() => setPage((p) => p - 1)}>← Назад</Button>
          <span className="text-sm text-slate-400">
            стр. {page + 1} из {Math.max(1, Math.ceil(data.total / PAGE))}
          </span>
          <Button disabled={(page + 1) * PAGE >= data.total} onClick={() => setPage((p) => p + 1)}>Вперёд →</Button>
        </div>
      </Card>
    </div>
  )
}
