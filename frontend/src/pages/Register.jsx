import { useEffect, useMemo, useState } from 'react'
import { Link } from 'react-router-dom'
import { motion } from 'framer-motion'
import { api, toast } from '../lib/api'
import { Button, Card, Empty, Field, Icon, Input, Select, Spinner } from '../components/ui'

export default function Register() {
  const [faculties, setFaculties] = useState([])
  const [faculty, setFaculty] = useState('')
  const [groups, setGroups] = useState([])
  const [loadingGroups, setLoadingGroups] = useState(false)
  const [q, setQ] = useState('')
  const [group, setGroup] = useState(null)
  const [busy, setBusy] = useState(false)
  const [result, setResult] = useState(() => {
    try { return JSON.parse(localStorage.getItem('rsreu_join')) } catch { return null }
  })

  useEffect(() => {
    api('/api/catalog').then((d) => setFaculties(d.faculties || [])).catch((e) => toast(e.message, 'bad'))
  }, [])

  const pickFaculty = async (f) => {
    setFaculty(f); setGroup(null); setGroups([]); setQ('')
    if (!f) return
    setLoadingGroups(true)
    try {
      const d = await api('/api/catalog?faculty=' + f)
      setGroups(d.groups || [])
      if (d.stale) toast('Каталог из кэша — сайт вуза сейчас недоступен', 'warn')
    } catch (e) { toast(e.message, 'bad') } finally { setLoadingGroups(false) }
  }

  const filtered = useMemo(() => {
    const s = q.trim().toLowerCase()
    return s ? groups.filter((g) => g.label.toLowerCase().includes(s)) : groups
  }, [groups, q])

  const submit = async () => {
    if (!group || !faculty) return
    setBusy(true)
    try {
      const r = await api('/api/register', { method: 'POST', body: { faculty, group: String(group.value) } })
      setResult(r)
      localStorage.setItem('rsreu_join', JSON.stringify(r))
      toast(r.created ? 'Группа добавлена, расписание загружается…' : 'Эта группа уже зарегистрирована — вот её ссылка')
    } catch (e) { toast(e.message, 'bad') } finally { setBusy(false) }
  }

  const copy = async (text) => {
    try { await navigator.clipboard.writeText(text); toast('Ссылка скопирована') }
    catch { toast('Не удалось скопировать', 'bad') }
  }

  const reset = () => { setResult(null); localStorage.removeItem('rsreu_join') }

  return (
    <div className="grid min-h-screen place-items-center p-6">
      <div className="bg-stage"><div className="blob b1" /><div className="blob b2" /><div className="blob b3" /></div>
      <div className="noise" />
      <motion.div initial={{ opacity: 0, y: 24 }} animate={{ opacity: 1, y: 0 }}
        transition={{ duration: .5, ease: [.22, 1, .36, 1] }}
        className="w-full max-w-lg space-y-5">
        <Card>
          <div className="mb-6 flex items-center gap-4">
            <div className="grid h-14 w-14 shrink-0 place-items-center rounded-3xl bg-gradient-to-br from-accent to-accent-soft text-2xl shadow-glow">📅</div>
            <div>
              <h1 className="text-xl font-semibold tracking-tight text-white">Расписание РГРТУ в Apple Calendar</h1>
              <p className="mt-0.5 text-sm text-slate-400">Выбери свою группу — получишь ссылку на календарь</p>
            </div>
          </div>

          <Field label="Факультет">
            <Select value={faculty} onChange={(e) => pickFaculty(e.target.value)}>
              <option value="">— выбери факультет —</option>
              {faculties.map((f) => <option key={f.value} value={f.value}>{f.label}</option>)}
            </Select>
          </Field>

          {faculty && (
            <div className="mt-4">
              <Field label="Номер группы">
                <Input placeholder="например 447" value={q} onChange={(e) => { setQ(e.target.value); setGroup(null) }} />
              </Field>
              <div className="mt-3 max-h-56 space-y-1 overflow-auto rounded-2xl border border-white/10 bg-white/[.04] p-2">
                {loadingGroups ? (
                  <div className="grid place-items-center py-8"><Spinner /></div>
                ) : filtered.length === 0 ? (
                  <Empty>Группы не найдены</Empty>
                ) : filtered.map((g) => (
                  <button key={g.value} onClick={() => { setGroup(g); setQ(g.label) }}
                    className={`w-full rounded-xl px-3 py-2 text-left text-sm transition ${
                      group?.value === g.value ? 'bg-accent/25 text-white shadow-glow' : 'text-slate-200 hover:bg-white/10'}`}>
                    {g.label}
                  </button>
                ))}
              </div>
              <Button variant="primary" className="mt-4 w-full" disabled={!group || busy} onClick={submit}>
                {busy ? 'Получаю ссылку…' : group ? `Получить календарь группы ${group.label}` : 'Выбери группу из списка'}
              </Button>
            </div>
          )}
        </Card>

        {result && (
          <Card delay={.1}>
            <div className="mb-3 flex items-center justify-between gap-3">
              <h2 className="text-lg font-semibold text-white">Группа {result.label}</h2>
              <button className="text-xs text-slate-400 hover:text-white" onClick={reset}>другая группа</button>
            </div>
            <div className="glass-soft flex items-center gap-2 p-3">
              <code className="min-w-0 flex-1 truncate text-xs text-slate-300">{result.url}</code>
              <button className="btn-ghost !px-3" onClick={() => copy(result.url)}><Icon name="copy" /></button>
            </div>
            <div className="mt-3 flex flex-wrap gap-2">
              <a className="btn-primary" href={result.webcal}><Icon name="calendar" /> Добавить в Apple Calendar</a>
              <a className="btn-ghost" href={result.url}><Icon name="download" /> .ics</a>
            </div>
            <p className="mt-3 text-xs text-slate-500">
              Подпишись один раз — расписание обновляется само. Первые пары появятся в течение пары минут.
            </p>
          </Card>
        )}

        <p className="text-center text-xs text-slate-500">
          <Link to="/login" className="hover:text-slate-300">Вход для администратора</Link>
        </p>
      </motion.div>
    </div>
  )
}
