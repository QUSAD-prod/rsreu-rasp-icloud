import { useCallback, useEffect, useState } from 'react'
import { Link } from 'react-router-dom'
import { api, fmtDT, fmtGroup, toast } from '../lib/api'
import { Badge, Button, Card, Empty, Field, Icon, Input, Stat, Title } from '../components/ui'

const eta = (sec) => {
  if (!sec) return '—'
  const h = Math.floor(sec / 3600), m = Math.round((sec % 3600) / 60)
  return h > 0 ? `${h} ч ${m} мин` : `${m} мин`
}

const MODE_LABEL = { full: 'полный', incremental: 'новые недели', current: 'текущая + будущие', range: 'период' }
const modeLabel = (m) => (MODE_LABEL[m.mode] || m.mode || '') + (m.mode === 'range' && m.from ? ` ${m.from} → ${m.to}` : '')

export default function Dashboard() {
  const [s, setS] = useState(null)
  const [period, setPeriod] = useState({ from: '', to: '' })

  const load = useCallback(async () => {
    try { setS(await api('/api/status')) }
    catch (e) { if (e.status !== 401) toast(e.message, 'bad') }
  }, [])

  useEffect(() => { load(); const t = setInterval(load, 10000); return () => clearInterval(t) }, [load])

  const run = async () => {
    try { await api('/api/sync', { method: 'POST', body: {} }); toast('Пересборка подписок из БД запущена'); setTimeout(load, 1500) }
    catch (e) { toast(e.message, 'warn') }
  }
  const mirror = async (body, msg) => {
    try { await api('/api/mirror', { method: 'POST', body }); toast(msg); setTimeout(load, 1500) }
    catch (e) { toast(e.message, 'warn') }
  }

  if (!s) return <Card><Empty>Загрузка…</Empty></Card>

  const src = s.sync.source_state
  const tone = src === 'ok' ? 'ok' : src === 'down' ? 'bad' : 'slate'
  const m = s.mirror || {}
  const done = (m.groups_done || 0) + (m.groups_failed || 0)
  const pct = m.groups_total ? Math.round(done / m.groups_total * 100) : 0

  return (
    <div className="space-y-5">
      <Card className="flex flex-wrap items-center justify-between gap-4">
        <div>
          <div className="flex items-center gap-3">
            <h1 className="text-2xl font-semibold tracking-tight text-white">Расписание РГРТУ</h1>
            <Badge tone={tone}>
              {src === 'ok' ? 'источник доступен' : src === 'down' ? 'источник недоступен' : 'ещё не проверялся'}
            </Badge>
            {s.sync.running && <Badge tone="info">идёт прогон…</Badge>}
            {m.running && <Badge tone="info">зеркало…</Badge>}
          </div>
          <p className="mt-1.5 text-sm text-slate-400">
            Окно календарей: −{s.settings.window_back} / +{s.settings.window_forward} дней ·
            последний успех: {fmtDT(s.sync.last_success)} · подписок: {s.subscriptions ?? 0}
          </p>
        </div>
        <div className="flex flex-wrap gap-2">
          <Button variant="primary" onClick={run} disabled={s.sync.running}><Icon name="refresh" /> Обновить подписки</Button>
          <Link to="/join" className="btn-ghost"><Icon name="calendar" /> Мой календарь</Link>
          <Link to="/settings" className="btn-ghost"><Icon name="settings" /> Настройки</Link>
        </div>
      </Card>

      <div className="grid gap-4 sm:grid-cols-2 xl:grid-cols-4">
        <Stat label="Сегодня пар (все группы)" value={s.stats.today_count} delay={.03} />
        <Stat label="В календарях подписок" value={s.stats.window_active} hint={`окно ±${s.settings.window_forward} дней`} delay={.06} />
        <Stat label="В архиве-зеркале" value={s.stats.archive_total}
          hint={s.stats.first_date ? `${s.stats.first_date} → ${s.stats.last_date}` : 'пусто'} delay={.09} />
        <Stat label="БД" value={`${(s.stats.db_size_bytes / 1048576).toFixed(1)} МБ`}
          hint={`удалённых записей: ${s.stats.removed}`} delay={.12} />
      </div>

      <Card delay={.15}>
        <div className="mb-4">
          <Title sub="Все факультеты и группы; единая БД обновляется, только если свежие данные отличаются от сохранённых">Зеркало источника</Title>
        </div>
        <div className="mb-4 flex flex-wrap items-end gap-2">
          <Button variant="primary" onClick={() => mirror({ mode: 'full' }, 'Запрос всех данных с источника запущен')} disabled={m.running}>
            <Icon name="refresh" /> Запросить всё с источника
          </Button>
          <Button onClick={() => mirror({ mode: 'current' }, 'Обновление текущей и будущих недель запущено')} disabled={m.running}>
            <Icon name="refresh" /> Текущая + будущие недели
          </Button>
          <div className="flex flex-wrap items-end gap-2">
            <Field label="Период с"><Input type="date" value={period.from} onChange={(e) => setPeriod((p) => ({ ...p, from: e.target.value }))} /></Field>
            <Field label="по"><Input type="date" value={period.to} onChange={(e) => setPeriod((p) => ({ ...p, to: e.target.value }))} /></Field>
            <Button onClick={() => mirror({ mode: 'range', from: period.from, to: period.to }, 'Обновление выбранного периода запущено')}
              disabled={m.running || !period.from || !period.to}>
              Обновить период
            </Button>
          </div>
        </div>
        {m.running ? (
          <div>
            <div className="mb-2 flex flex-wrap items-center gap-3 text-sm text-slate-300">
              <Badge tone={m.mode === 'full' ? 'warn' : 'info'}>{modeLabel(m)}</Badge>
              <span className="text-white">{done} / {m.groups_total} групп</span>
              <span>недель {m.weeks_ok} (сбоев {m.weeks_failed})</span>
              <span>+{m.added} ~{m.updated} −{m.removed}</span>
              <span className="text-xs text-slate-400">потоков {m.workers || '—'}</span>
              <span className="ml-auto text-xs text-slate-400">осталось ≈ {eta(m.eta_sec)}</span>
            </div>
            <div className="h-2 overflow-hidden rounded-full bg-white/10">
              <div className="h-full rounded-full bg-gradient-to-r from-accent to-accent-soft transition-all" style={{ width: pct + '%' }} />
            </div>
            <p className="mt-2 text-xs text-slate-400">сейчас: {m.current || '—'}</p>
          </div>
        ) : (
          <div className="flex flex-wrap items-center gap-3 text-sm text-slate-300">
            {m.finished_at ? (
              <>
                <Badge tone={m.groups_failed ? 'warn' : 'ok'}>{m.interrupted ? 'прерван' : 'завершён'}</Badge>
                {m.mode && <Badge tone={m.mode === 'full' ? 'warn' : 'info'}>{modeLabel(m)}</Badge>}
                <span>{m.groups_done}/{m.groups_total} групп · недель {m.weeks_ok} · +{m.added} ~{m.updated} −{m.removed}</span>
                <span className="text-xs text-slate-500">проход {fmtDT(m.started_at)} → {fmtDT(m.finished_at)}</span>
              </>
            ) : <Empty>Проходов ещё не было — первый начнётся в {s.settings.mirror_start}</Empty>}
          </div>
        )}
      </Card>

      <Card delay={.21}>
        <Title sub={`Следующий проход зеркала: ${s.sync.next_runs?.map(fmtDT).join(', ') || '—'}`}>Последние операции</Title>
        <div className="space-y-2">
          {(s.recent || []).length === 0 ? <Empty>Пока пусто</Empty> : (s.recent || []).map((r) => (
            <div key={r.id} className="glass-soft flex flex-wrap items-center gap-3 p-3 text-sm">
              <Badge tone={r.status === 'success' ? 'ok' : r.status === 'partial' ? 'warn' : r.status === 'failed' ? 'bad' : 'info'}>
                {r.status}
              </Badge>
              {r.group && <Badge tone="slate">{fmtGroup(r)}</Badge>}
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
