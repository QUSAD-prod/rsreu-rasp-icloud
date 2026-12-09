import { useCallback, useEffect, useState } from 'react'
import { Link } from 'react-router-dom'
import { api, fmtDT, toast } from '../lib/api'
import { Badge, Button, Card, Empty, Icon, Stat, Title } from '../components/ui'

export default function Dashboard() {
  const [s, setS] = useState(null)
  const [today, setToday] = useState([])

  const load = useCallback(async () => {
    try {
      const st = await api('/api/status')
      setS(st)
      const d = new Date().toISOString().slice(0, 10)
      const ev = await api(`/api/events?from=${d}&to=${d}&limit=20`)
      setToday((ev.items || []).sort((a, b) => a.start.localeCompare(b.start)))
    } catch (e) { if (e.status !== 401) toast(e.message, 'bad') }
  }, [])

  useEffect(() => { load(); const t = setInterval(load, 10000); return () => clearInterval(t) }, [load])

  const run = async () => {
    try { await api('/api/sync', { method: 'POST', body: {} }); toast('Прогон запущен'); setTimeout(load, 1500) }
    catch (e) { toast(e.message, 'warn') }
  }
  const copy = async (text, msg) => {
    try { await navigator.clipboard.writeText(text); toast(msg) } catch { toast('Не удалось скопировать', 'bad') }
  }

  if (!s) return <Card><Empty>Загрузка…</Empty></Card>

  const src = s.sync.source_state
  const tone = src === 'ok' ? 'ok' : src === 'down' ? 'bad' : 'slate'

  return (
    <div className="space-y-5">
      <Card className="flex flex-wrap items-center justify-between gap-4">
        <div>
          <div className="flex items-center gap-3">
            <h1 className="text-2xl font-semibold tracking-tight text-white">
              Группа {s.settings.group}
            </h1>
            <Badge tone={tone}>
              {src === 'ok' ? 'источник доступен' : src === 'down' ? 'источник недоступен' : 'ещё не проверялся'}
            </Badge>
            {s.sync.running && <Badge tone="info">идёт прогон…</Badge>}
          </div>
          <p className="mt-1.5 text-sm text-slate-400">
            Окно календаря: −{s.settings.window_back} / +{s.settings.window_forward} дней ·
            последний успех: {fmtDT(s.sync.last_success)} · подписок: {s.subscriptions ?? s.sync.groups ?? 0}
          </p>
        </div>
        <div className="flex gap-2">
          <Button variant="primary" onClick={run} disabled={s.sync.running}><Icon name="refresh" /> Обновить сейчас</Button>
          <Link to="/settings" className="btn-ghost"><Icon name="settings" /> Настройки</Link>
        </div>
      </Card>

      <div className="grid gap-4 sm:grid-cols-2 xl:grid-cols-4">
        <Stat label="Сегодня пар" value={s.stats.today_count} delay={.03} />
        <Stat label="В календаре" value={s.stats.window_active} hint="окно ±30 дней" delay={.06} />
        <Stat label="В архиве" value={s.stats.archive_total}
          hint={s.stats.first_date ? `${s.stats.first_date} → ${s.stats.last_date}` : 'пусто'} delay={.09} />
        <Stat label="БД" value={`${(s.stats.db_size_bytes / 1048576).toFixed(1)} МБ`}
          hint={`удалённых записей: ${s.stats.removed}`} delay={.12} />
      </div>

      <div className="grid gap-5 xl:grid-cols-[1.15fr_1fr]">
        <Card delay={.15}>
          <Title sub="Подписка обновляется средствами Apple автоматически">Календарь Apple</Title>
          <div className="glass-soft flex items-center gap-2 p-3">
            <code className="min-w-0 flex-1 truncate text-xs text-slate-300">{s.feed.url}</code>
            <button className="btn-ghost !px-3" onClick={() => copy(s.feed.url, 'Ссылка скопирована')}><Icon name="copy" /></button>
          </div>
          <div className="mt-3 flex flex-wrap gap-2">
            <a className="btn-primary" href={s.feed.webcal}><Icon name="calendar" /> Подписаться</a>
            <a className="btn-ghost" href={s.feed.url}><Icon name="download" /> .ics</a>
            <a className="btn-ghost" href={api_url_csv()}><Icon name="download" /> Архив CSV</a>
          </div>
          <p className="mt-3 text-xs text-slate-500">
            Событий в фиде: {s.sync.ics_events} · обновлён {fmtDT(s.sync.ics_updated)}
          </p>
        </Card>

        <Card delay={.18}>
          <Title sub={new Date().toLocaleDateString('ru-RU', { day: '2-digit', month: 'long', weekday: 'long' })}>
            Пары сегодня
          </Title>
          {today.length === 0 ? <Empty>Сегодня пар нет 🎉</Empty> : (
            <div className="space-y-2">
              {today.map((e) => (
                <div key={e.id} className="glass-soft glass-hover flex items-start gap-3 p-3">
                  <div className="w-14 shrink-0 text-center">
                    <div className="text-sm font-semibold text-white">{e.start}</div>
                    <div className="text-[11px] text-slate-500">{e.end}</div>
                  </div>
                  <div className="min-w-0">
                    <div className="truncate text-sm font-medium text-white">
                      {e.subject}{e.subgroup && <span className="text-slate-400"> · п.г. {e.subgroup}</span>}
                    </div>
                    <div className="mt-0.5 truncate text-xs text-slate-400">
                      {[e.kind, e.teacher, e.room].filter(Boolean).join(' · ')}
                    </div>
                  </div>
                </div>
              ))}
            </div>
          )}
        </Card>
      </div>

      <Card delay={.21}>
        <Title sub={`Следующие проверки: ${s.sync.next_runs?.map(fmtDT).join(', ') || '—'}`}>Последние прогоны</Title>
        <div className="space-y-2">
          {(s.recent || []).map((r) => (
            <div key={r.id} className="glass-soft flex flex-wrap items-center gap-3 p-3 text-sm">
              <Badge tone={r.status === 'success' ? 'ok' : r.status === 'partial' ? 'warn' : r.status === 'failed' ? 'bad' : 'info'}>
                {r.status}
              </Badge>
              <span className="text-slate-300">{fmtDT(r.started_at)}</span>
              <span className="text-slate-500">({r.trigger})</span>
              <span className="ml-auto text-xs text-slate-400">
                недель {r.weeks_ok}/{r.weeks_ok + r.weeks_failed} · +{r.added} ~{r.updated} −{r.removed}
              </span>
            </div>
          ))}
        </div>
      </Card>
    </div>
  )
}

function api_url_csv() {
  return (window.__APP_CONFIG__?.basePath || '') + '/api/export/csv'
}