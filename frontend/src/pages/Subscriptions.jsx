import { useCallback, useEffect, useState } from 'react'
import { api, fmtDT, toast } from '../lib/api'
import { Badge, Button, Card, Empty, Icon, Title } from '../components/ui'

export default function Subscriptions() {
  const [subs, setSubs] = useState([])

  const load = useCallback(async () => {
    try { setSubs(await api('/api/subscriptions')) } catch (e) { toast(e.message, 'bad') }
  }, [])
  useEffect(() => { load() }, [load])

  const copy = async (text) => {
    try { await navigator.clipboard.writeText(text); toast('Ссылка скопирована') }
    catch { toast('Не удалось скопировать', 'bad') }
  }

  const rotate = async (sub) => {
    if (!confirm(`Старая ссылка группы ${sub.label || sub.group} перестанет работать. Продолжить?`)) return
    try {
      await api(`/api/subscriptions/${sub.id}/token`, { method: 'POST', body: {} })
      toast('Токен обновлён — студентам нужна новая ссылка', 'warn')
      load()
    } catch (e) { toast(e.message, 'bad') }
  }

  const remove = async (sub) => {
    if (!confirm(`Удалить подписку группы ${sub.label || sub.group}? Ссылка перестанет работать, события останутся в архиве.`)) return
    try {
      await api('/api/subscriptions/' + sub.id, { method: 'DELETE' })
      toast('Подписка удалена')
      load()
    } catch (e) { toast(e.message, 'bad') }
  }

  return (
    <Card>
      <div className="mb-4 flex flex-wrap items-center justify-between gap-3">
        <Title sub="Одна ссылка на группу — студенты получают её на странице /join">Подписки ({subs.length})</Title>
        <Button onClick={load}><Icon name="refresh" /> Обновить</Button>
      </div>
      {subs.length === 0 ? <Empty>Пока никто не зарегистрировался</Empty> : (
        <div className="space-y-2">
          {subs.map((sub) => (
            <div key={sub.id} className="glass-soft flex flex-wrap items-center gap-3 p-4">
              <div className="min-w-28">
                <div className="text-sm font-semibold text-white">{sub.label || `(id: ${sub.group})`}</div>
                <div className="text-xs text-slate-500">факультет {sub.faculty} · (id: {sub.group})</div>
              </div>
              <Badge tone="slate">{sub.events} событий</Badge>
              <div className="text-xs text-slate-400">
                создана {fmtDT(sub.created_at)}
                {sub.last_sync_at && <> · синк {fmtDT(sub.last_sync_at)}</>}
              </div>
              <div className="ml-auto flex gap-2">
                <Button className="!px-3" onClick={() => copy(sub.url)}><Icon name="copy" /> Ссылка</Button>
                <a className="btn-ghost !px-3" href={sub.url}><Icon name="download" /></a>
                <Button className="!px-3" onClick={() => rotate(sub)} title="Новый токен ссылки"><Icon name="refresh" /></Button>
                <Button variant="danger" className="!px-3" onClick={() => remove(sub)}><Icon name="x" /></Button>
              </div>
            </div>
          ))}
        </div>
      )}
    </Card>
  )
}
