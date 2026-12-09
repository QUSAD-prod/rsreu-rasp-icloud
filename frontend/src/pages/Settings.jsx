import { useEffect, useState } from 'react'
import { api, toast } from '../lib/api'
import { Badge, Button, Card, Empty, Field, Icon, Input, Select, Title, Toggle } from '../components/ui'

const policies = [
  { v: 'keep_last', t: 'Ничего не менять', d: 'Сайт недоступен → календарь и архив остаются как были. Рекомендуется.' },
  { v: 'partial', t: 'Обновить частично', d: 'Записать недели, которые удалось получить, остальные не трогать.' },
  { v: 'warn', t: 'Предупредить в календаре', d: 'Как partial + событие «⚠️ расписание не обновлено».' },
]

export default function Settings() {
  const [s, setS] = useState(null)
  const [busy, setBusy] = useState(false)
  const [newTime, setNewTime] = useState('12:00')

  useEffect(() => { api('/api/settings').then(setS).catch((e) => toast(e.message, 'bad')) }, [])
  const set = (k, v) => setS((p) => ({ ...p, [k]: v }))

  const save = async () => {
    setBusy(true)
    try {
      const out = await api('/api/settings', { method: 'PUT', body: s })
      setS(out); toast('Настройки сохранены, планировщик перезапущен')
    } catch (e) { toast(e.message, 'bad') } finally { setBusy(false) }
  }

  const rotate = async () => {
    if (!confirm('Старая ссылка подписки перестанет работать. Продолжить?')) return
    const r = await api('/api/feed/token', { method: 'POST', body: {} })
    set('feed_token', r.token); toast('Токен обновлён — переподпишитесь в Apple Calendar', 'warn')
  }

  if (!s) return <Card><Empty>Загрузка…</Empty></Card>

  return (
    <div className="space-y-5">
      <Card className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h1 className="text-2xl font-semibold tracking-tight text-white">Настройки</h1>
          <p className="mt-1 text-sm text-slate-400">Изменения применяются сразу, без перезапуска контейнера</p>
        </div>
        <Button variant="primary" onClick={save} disabled={busy}>{busy ? 'Сохраняю…' : 'Сохранить'}</Button>
      </Card>

      <div className="grid gap-5 xl:grid-cols-2">
        <Card delay={.04}>
          <Title sub="Что парсим на rasp.rsreu.ru">Источник</Title>
          <div className="grid gap-4 sm:grid-cols-2">
            <Field label="Факультет"><Input value={s.faculty} onChange={(e) => set('faculty', e.target.value)} /></Field>
            <Field label="Группа"><Input value={s.group} onChange={(e) => set('group', e.target.value)} /></Field>
          </div>
          <div className="mt-4">
            <Field label="Название календаря"><Input value={s.calendar_name} onChange={(e) => set('calendar_name', e.target.value)} /></Field>
          </div>
          <div className="mt-4"><Toggle checked={s.enabled} onChange={(v) => set('enabled', v)} label="автоматические проверки включены" /></div>
        </Card>

        <Card delay={.07}>
          <Title sub="Когда ходить на сайт">Расписание проверок</Title>
          <Field label="Режим">
            <Select value={s.schedule_mode} onChange={(e) => set('schedule_mode', e.target.value)}>
              <option value="times">Точные времена</option>
              <option value="per_day">N раз в день равномерно</option>
            </Select>
          </Field>

          {s.schedule_mode === 'times' ? (
            <div className="mt-4">
              <span className="label">Времена проверок</span>
              <div className="flex flex-wrap gap-2">
                {s.times.map((t) => (
                  <span key={t} className="badge !py-1.5 !pl-3">
                    {t}
                    <button onClick={() => set('times', s.times.filter((x) => x !== t))} className="ml-1 text-slate-400 hover:text-rose-300">
                      <Icon name="x" className="h-3 w-3" />
                    </button>
                  </span>
                ))}
              </div>
              <div className="mt-3 flex gap-2">
                <Input type="time" value={newTime} onChange={(e) => setNewTime(e.target.value)} className="input !w-36" />
                <Button onClick={() => {
                  if (newTime && !s.times.includes(newTime)) set('times', [...s.times, newTime].sort())
                }}><Icon name="plus" /> Добавить</Button>
              </div>
            </div>
          ) : (
            <div className="mt-4 grid gap-4 sm:grid-cols-2">
              <Field label="Проверок в день" hint="1–24, равномерно от времени старта">
                <Input type="number" min="1" max="24" value={s.checks_per_day}
                  onChange={(e) => set('checks_per_day', +e.target.value)} />
              </Field>
              <Field label="Старт"><Input type="time" value={s.start_time} onChange={(e) => set('start_time', e.target.value)} /></Field>
            </div>
          )}
        </Card>

        <Card delay={.1}>
          <Title sub="Что делать, если сайт не ответил">Поведение при сбое</Title>
          <div className="space-y-2">
            {policies.map((p) => (
              <button key={p.v} onClick={() => set('failure_policy', p.v)}
                className={`w-full rounded-2xl border p-4 text-left transition ${
                  s.failure_policy === p.v ? 'border-accent/60 bg-accent/15 shadow-glow' : 'border-white/10 bg-white/[.05] hover:bg-white/10'}`}>
                <div className="flex items-center gap-2 text-sm font-semibold text-white">
                  {p.t} {s.failure_policy === p.v && <Badge tone="info">выбрано</Badge>}
                </div>
                <div className="mt-1 text-xs text-slate-400">{p.d}</div>
              </button>
            ))}
          </div>
        </Card>

        <Card delay={.13}>
          <Title sub="Окно календаря, сеть, архив">Тонкая настройка</Title>
          <div className="grid gap-4 sm:grid-cols-2">
            <Field label="Дней назад в календаре"><Input type="number" min="0" max="365" value={s.window_back} onChange={(e) => set('window_back', +e.target.value)} /></Field>
            <Field label="Дней вперёд в календаре"><Input type="number" min="1" max="365" value={s.window_forward} onChange={(e) => set('window_forward', +e.target.value)} /></Field>
            <Field label="Таймаут запроса, с"><Input type="number" min="5" max="120" value={s.request_timeout_sec} onChange={(e) => set('request_timeout_sec', +e.target.value)} /></Field>
            <Field label="Ретраев на неделю"><Input type="number" min="0" max="6" value={s.retries} onChange={(e) => set('retries', +e.target.value)} /></Field>
            <Field label="Пауза между неделями, мс" hint="вежливость к серверу вуза"><Input type="number" min="0" max="10000" value={s.week_delay_ms} onChange={(e) => set('week_delay_ms', +e.target.value)} /></Field>
            <Field label="Напоминание, мин" hint="0 = без VALARM"><Input type="number" min="0" max="240" value={s.alarm_minutes} onChange={(e) => set('alarm_minutes', +e.target.value)} /></Field>
            <Field label="Хранить архив, дней" hint="0 = навсегда"><Input type="number" min="0" value={s.archive_retention_days} onChange={(e) => set('archive_retention_days', +e.target.value)} /></Field>
            <Field label="Бэкапов хранить" hint="ежедневный бэкап БД в 03:30, 1–90"><Input type="number" min="1" max="90" value={s.backup_keep} onChange={(e) => set('backup_keep', +e.target.value)} /></Field>
          </div>
        </Card>
      </div>

      <Card delay={.16}>
        <Title sub="Ссылка знаешь только ты — по ней календарь читается без пароля">Токен подписки</Title>
        <div className="glass-soft flex flex-wrap items-center gap-3 p-3">
          <code className="min-w-0 flex-1 truncate text-xs text-slate-300">{s.feed_token}</code>
          <Button variant="danger" onClick={rotate}>Сгенерировать новый</Button>
        </div>
      </Card>
    </div>
  )
}