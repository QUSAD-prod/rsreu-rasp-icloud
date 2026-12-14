import { useCallback, useEffect, useState } from 'react'
import { api, fmtDT, fmtGroup, toast } from '../lib/api'
import { Badge, Button, Card, Empty, PageTitle, Icon, Toggle } from '../components/ui'

const tone = (s) => s === 'success' ? 'ok' : s === 'partial' ? 'warn' : s === 'failed' ? 'bad' : 'info'

export default function Runs() {
  const [runs, setRuns] = useState([])
  const [auto, setAuto] = useState(true)

  const load = useCallback(() => api('/api/runs?limit=300').then(setRuns).catch((e) => toast(e.message, 'bad')), [])
  useEffect(() => { load() }, [load])
  useEffect(() => { if (!auto) return; const t = setInterval(load, 5000); return () => clearInterval(t) }, [auto, load])

  return (
    <div className="space-y-5">
      <PageTitle title="Журнал" sub="Последние 300 операций: загрузка расписания, регистрация групп и обновление подписок.">
        <Toggle checked={auto} onChange={setAuto} label="Автообновление" />
        <Button onClick={load}><Icon name="refresh" /> Обновить</Button>
      </PageTitle>
      <Card>
        {runs.length === 0 ? <Empty>Пока пусто</Empty> : (
          <div>
            {runs.map((r) => (
              <div key={r.id} className="record">
                <div className="flex flex-wrap items-center gap-3 text-sm">
                  <Badge tone={tone(r.status)}>{r.status}</Badge>
                  {r.group && <Badge tone="slate">{fmtGroup(r)}</Badge>}
                  <span>{fmtDT(r.started_at)}</span>
                  <span className="subtle">→ {fmtDT(r.finished_at)}</span>
                  <span className="badge">{r.trigger}</span>
                  <span className="ml-auto text-xs muted">
                    недель {r.weeks_ok}/{r.weeks_ok + r.weeks_failed} · +{r.added} ~{r.updated} −{r.removed}
                  </span>
                </div>
                {r.message && <p className="mt-2 text-xs muted">{r.message}</p>}
              </div>
            ))}
          </div>
        )}
      </Card>
    </div>
  )
}
