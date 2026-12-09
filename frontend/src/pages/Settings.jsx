import { useEffect, useState } from 'react'
import { api, toast } from '../lib/api'
import { Button, Card, Empty, Field, Icon, Input, Title, Toggle } from '../components/ui'

export default function Settings() {
  const [s, setS] = useState(null)
  const [busy, setBusy] = useState(false)

  useEffect(() => { api('/api/settings').then(setS).catch((e) => toast(e.message, 'bad')) }, [])
  const set = (k, v) => setS((p) => ({ ...p, [k]: v }))

  const save = async () => {
    setBusy(true)
    try {
      const out = await api('/api/settings', { method: 'PUT', body: s })
      setS(out); toast('Настройки сохранены, планировщик перезапущен')
    } catch (e) { toast(e.message, 'bad') } finally { setBusy(false) }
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
          <Title sub="Единый проход по всем факультетам и группам; подписки обновляются из общего бэкапа">Зеркало источника</Title>
          <div className="mb-4"><Toggle checked={s.mirror_enabled} onChange={(v) => set('mirror_enabled', v)} label="ночной проход включён" /></div>
          <div className="grid gap-4 sm:grid-cols-2">
            <Field label="Старт прохода" hint="бэкап пуст или отстал → полный проход, иначе только новые недели">
              <Input type="time" value={s.mirror_start} onChange={(e) => set('mirror_start', e.target.value)} />
            </Field>
            <Field label="Параллельных потоков" hint="4–8; при сбое все потоки ждут 5 с и повторяют">
              <Input type="number" min="4" max="8" value={s.mirror_workers} onChange={(e) => set('mirror_workers', +e.target.value)} />
            </Field>
            <Field label="Пауза между запросами, мс" hint="на каждый поток, вежливость к серверу вуза, 100–10000">
              <Input type="number" min="100" max="10000" value={s.mirror_delay_ms} onChange={(e) => set('mirror_delay_ms', +e.target.value)} />
            </Field>
          </div>
          <p className="mt-3 text-xs text-slate-500">
            Недели не фиксированы: для каждой группы сервер сам обнаруживает доступные даты на сайте.
            Прошлые недели, уже сохранённые в бэкапе, не переспрашиваются. Прогресс и история — на «Обзоре».
          </p>
        </Card>

        <Card delay={.07}>
          <Title sub="Окно календарей подписок, сеть, архив, бэкапы">Тонкая настройка</Title>
          <div className="grid gap-4 sm:grid-cols-2">
            <Field label="Дней назад в календаре"><Input type="number" min="0" max="365" value={s.window_back} onChange={(e) => set('window_back', +e.target.value)} /></Field>
            <Field label="Дней вперёд в календаре"><Input type="number" min="1" max="365" value={s.window_forward} onChange={(e) => set('window_forward', +e.target.value)} /></Field>
            <Field label="Таймаут запроса, с"><Input type="number" min="5" max="120" value={s.request_timeout_sec} onChange={(e) => set('request_timeout_sec', +e.target.value)} /></Field>
            <Field label="Повторов при сбое запроса" hint="после каждого — пауза 5 с для всех потоков"><Input type="number" min="0" max="6" value={s.retries} onChange={(e) => set('retries', +e.target.value)} /></Field>
            <Field label="Напоминание, мин" hint="0 = без VALARM"><Input type="number" min="0" max="240" value={s.alarm_minutes} onChange={(e) => set('alarm_minutes', +e.target.value)} /></Field>
            <Field label="Хранить архив, дней" hint="0 = навсегда (включая зеркало)"><Input type="number" min="0" value={s.archive_retention_days} onChange={(e) => set('archive_retention_days', +e.target.value)} /></Field>
            <Field label="Бэкапов хранить" hint="ежедневный бэкап БД в 03:30, 1–90"><Input type="number" min="1" max="90" value={s.backup_keep} onChange={(e) => set('backup_keep', +e.target.value)} /></Field>
          </div>
        </Card>
      </div>
    </div>
  )
}
