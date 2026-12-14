import { useCallback, useEffect, useState } from 'react'
import { Link } from 'react-router-dom'
import { api, fmtDT, fmtGroup, toast } from '../lib/api'
import { Badge, Button, Card, Empty, Field, Icon, Input, Stat, Title, PageTitle } from '../components/ui'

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

  const load = useCallback(() => api('/api/status').then(setS).catch((e) => {
    if (e.status !== 401) toast(e.message, 'bad')
  }), [])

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
  const tone = src === 'ok' ? 'ok' : src === 'down' ? 'bad' : src === 'partial' ? 'warn' : 'slate'
  const m = s.mirror || {}
  const done = (m.groups_done || 0) + (m.groups_failed || 0)
  const pct = m.groups_total ? Math.round(done / m.groups_total * 100) : 0

  return (
    <div className="space-y-5">
      <PageTitle title="Обзор"
        sub={`Последняя успешная синхронизация: ${fmtDT(s.sync.last_success)} · Подписок: ${s.subscriptions ?? 0}`}
        status={<>
          <Badge tone={tone}>
            {src === 'ok' ? 'Источник доступен' : src === 'down' ? 'Обновление не удалось' : src === 'partial' ? 'Обновлено частично' : 'Нет проверки'}
          </Badge>
          {s.sync.running && <Badge tone="info">Синхронизация…</Badge>}
          {m.running && <Badge tone="info">Обновление зеркала…</Badge>}
        </>}>
        <Button variant="primary" onClick={run} disabled={s.sync.running}><Icon name="refresh" /> Обновить подписки</Button>
        <Link to="/join" className="btn-ghost"><Icon name="calendar" /> Мой календарь</Link>
        <Link to="/settings" className="btn-ghost"><Icon name="settings" /> Настройки</Link>
      </PageTitle>

      {(s.sync.mirror_retry_at || s.sync.feed_error || (!m.running && (m.message || m.interrupted))) && (
        <Card role="status" className="space-y-2">
          {(!m.running && (m.message || m.interrupted || s.sync.mirror_retry_at)) && (
            <p className="text-sm">
              <Badge tone="warn">Расписание</Badge>{' '}
              {m.message || 'Не все группы удалось обновить.'}{' '}
              {s.sync.mirror_retry_at && <>Автоповтор: {fmtDT(s.sync.mirror_retry_at)}.</>}
            </p>
          )}
          {s.sync.feed_error && (
            <p className="text-sm">
              <Badge tone="warn">Календари</Badge>{' '}
              {s.sync.feed_error}.{' '}
              {s.sync.feed_retry_at && <>Автоповтор: {fmtDT(s.sync.feed_retry_at)}.</>}
            </p>
          )}
        </Card>
      )}

      <div className="metrics">
        <Stat label="Пар сегодня" hint="Все группы" value={s.stats.today_count} delay={.03} />
        <Stat label="Пар в календарях" value={s.stats.window_active} hint={`Окно −${s.settings.window_back} / +${s.settings.window_forward} дней`} delay={.06} />
        <Stat label="Записей в архиве" value={s.stats.archive_total}
          hint={s.stats.first_date ? `${s.stats.first_date} → ${s.stats.last_date}` : 'Пусто'} delay={.09} />
        <Stat label="Размер базы" value={`${(s.stats.db_size_bytes / 1048576).toFixed(1)} МБ`}
          hint={`Удалено записей: ${s.stats.removed}`} delay={.12} />
      </div>

      <Card delay={.15}>
        <div className="mb-4">
          <Title sub="По всем факультетам и группам сохраняются только изменения.">Зеркало источника</Title>
        </div>
        <div className="mirror-controls">
          <Button variant="primary" onClick={() => mirror({ mode: 'full' }, 'Запрос всех данных с источника запущен')} disabled={m.running}>
            <Icon name="refresh" /> Загрузить всё
          </Button>
          <Button onClick={() => mirror({ mode: 'current' }, 'Обновление текущей и будущих недель запущено')} disabled={m.running}>
            <Icon name="refresh" /> С текущей недели
          </Button>
          <div className="period">
            <Field label="Период с"><Input type="date" value={period.from} onChange={(e) => setPeriod((p) => ({ ...p, from: e.target.value }))} /></Field>
            <Field label="По"><Input type="date" value={period.to} onChange={(e) => setPeriod((p) => ({ ...p, to: e.target.value }))} /></Field>
            <Button onClick={() => mirror({ mode: 'range', from: period.from, to: period.to }, 'Обновление выбранного периода запущено')}
              disabled={m.running || !period.from || !period.to || period.from > period.to}>
              Обновить период
            </Button>
          </div>
        </div>
        {m.running ? (
          <div>
            <div className="mb-2 flex flex-wrap items-center gap-3 text-sm muted">
              <Badge tone={m.mode === 'full' ? 'warn' : 'info'}>{modeLabel(m)}</Badge>
              <span>{done} / {m.groups_total} групп</span>
              <span>недель {m.weeks_ok} (сбоев {m.weeks_failed})</span>
              <span>+{m.added} ~{m.updated} −{m.removed}</span>
              <span className="text-xs subtle">потоков {m.workers || '—'}</span>
              <span className="ml-auto text-xs subtle">осталось ≈ {eta(m.eta_sec)}</span>
            </div>
            <div className="h-2 overflow-hidden rounded-full progress-track">
              <div className="h-full rounded-full bg-gradient-to-r from-accent to-accent-soft transition-all" style={{ width: pct + '%' }} />
            </div>
            <p className="mt-2 text-xs subtle">сейчас: {m.current || '—'}</p>
          </div>
        ) : (
          <div className="flex flex-wrap items-center gap-3 text-sm muted">
            {m.finished_at ? (
              <>
                <Badge tone={m.interrupted || m.groups_failed || m.weeks_failed || m.faculties_failed ? 'warn' : 'ok'}>
                  {m.interrupted ? 'прерван' : m.groups_failed || m.weeks_failed || m.faculties_failed ? 'с ошибками' : 'завершён'}
                </Badge>
                {m.mode && <Badge tone={m.mode === 'full' ? 'warn' : 'info'}>{modeLabel(m)}</Badge>}
                <span>{m.groups_done}/{m.groups_total} групп · недель {m.weeks_ok} (сбоев {m.weeks_failed || 0}) · +{m.added} ~{m.updated} −{m.removed}</span>
                <span className="text-xs subtle">проход {fmtDT(m.started_at)} → {fmtDT(m.finished_at)}</span>
              </>
            ) : <Empty>Проходов ещё не было — первый начнётся в {s.settings.mirror_start}</Empty>}
          </div>
        )}
      </Card>

      <Card delay={.21}>
        <Title sub={`Следующий проход зеркала: ${s.sync.next_runs?.map(fmtDT).join(', ') || '—'}`}>Последние операции</Title>
        <div>
          {(s.recent || []).length === 0 ? <Empty>Пока пусто</Empty> : (s.recent || []).map((r) => (
            <div key={r.id} className="record flex flex-wrap items-center gap-3 text-sm">
              <Badge tone={r.status === 'success' ? 'ok' : r.status === 'partial' ? 'warn' : r.status === 'failed' ? 'bad' : 'info'}>
                {r.status}
              </Badge>
              {r.group && <Badge tone="slate">{fmtGroup(r)}</Badge>}
              <span className="muted">{fmtDT(r.started_at)}</span>
              <span className="subtle">({r.trigger})</span>
              <span className="ml-auto text-xs subtle">
                недель {r.weeks_ok}/{r.weeks_ok + r.weeks_failed} · +{r.added} ~{r.updated} −{r.removed}
              </span>
            </div>
          ))}
        </div>
      </Card>
    </div>
  )
}
