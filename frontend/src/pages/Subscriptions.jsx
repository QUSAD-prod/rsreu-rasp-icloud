import { useCallback, useEffect, useState } from 'react'
import { api, fmtDT, toast } from '../lib/api'
import { Badge, Button, Card, Empty, Icon, PageTitle } from '../components/ui'

export default function Subscriptions() {
  const [subs, setSubs] = useState([])

  const load = useCallback(() => api('/api/subscriptions').then(setSubs).catch((e) => toast(e.message, 'bad')), [])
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
    <div className="space-y-5">
      <PageTitle title="Подписки" status={<Badge tone="info">{subs.length}</Badge>}
        sub="Для каждой группы действует одна общая ссылка на календарь.">
        <Button onClick={load}><Icon name="refresh" /> Обновить</Button>
      </PageTitle>
      <Card>
        {subs.length === 0 ? <Empty>Пока никто не зарегистрировался</Empty> : (
          <div>
            {subs.map((sub) => (
              <div key={sub.id} className="record flex flex-wrap items-center gap-3">
                <div className="min-w-28">
                  <div className="text-xl tracking-tight font-semibold">{sub.label || `(id: ${sub.group})`}</div>
                  <div className="text-xs subtle">факультет {sub.faculty} · (id: {sub.group})</div>
                </div>
                <Badge tone="slate">{sub.events} событий</Badge>
                <div className="text-sm muted">
                  создана {fmtDT(sub.created_at)}
                  {sub.last_sync_at && <> · синхронизация {fmtDT(sub.last_sync_at)}</>}
                </div>
                <div className="record-actions">
                  <Button className="!px-3" aria-label={`Скопировать ссылку группы ${sub.label || sub.group}`} onClick={() => copy(sub.url)}><Icon name="copy" /> Ссылка</Button>
                  <a className="btn-ghost !px-3" href={sub.url} aria-label={`Скачать календарь группы ${sub.label || sub.group}`}><Icon name="download" /></a>
                  <Button className="!px-3" onClick={() => rotate(sub)} aria-label={`Обновить токен группы ${sub.label || sub.group}`} title="Новый токен ссылки"><Icon name="refresh" /></Button>
                  <Button variant="danger" className="!px-3" aria-label={`Удалить подписку группы ${sub.label || sub.group}`} onClick={() => remove(sub)}><Icon name="x" /></Button>
                </div>
              </div>
            ))}
          </div>
        )}
      </Card>
    </div>
  )
}
