import { useCallback, useEffect, useState } from 'react'
import { api, fmtDT, fmtGroup, toast } from '../lib/api'
import { Badge, Button, Card, Empty, Title, Toggle } from '../components/ui'

const tone = (s) => s === 'success' ? 'ok' : s === 'partial' ? 'warn' : s === 'failed' ? 'bad' : 'info'

export default function Runs() {
  const [runs, setRuns] = useState([])
  const [auto, setAuto] = useState(true)

  const load = useCallback(() => api('/api/runs?limit=100').then(setRuns).catch((e) => toast(e.message, 'bad')), [])
  useEffect(() => { load() }, [load])
  useEffect(() => { if (!auto) return; const t = setInterval(load, 5000); return () => clearInterval(t) }, [auto, load])

  return (
    <Card>
      <div className="mb-4 flex flex-wrap items-center justify-between gap-3">
        <Title sub="Проходы зеркала по группам, регистрации и пересборки фидов (последние 300)">Прогоны</Title>
        <div className="flex items-center gap-3">
          <Toggle checked={auto} onChange={setAuto} label="автообновление" />
          <Button onClick={load}>Обновить</Button>
        </div>
      </div>
      {runs.length === 0 ? <Empty>Пока пусто</Empty> : (
        <div className="space-y-2">
          {runs.map((r) => (
            <div key={r.id} className="glass-soft p-4">
              <div className="flex flex-wrap items-center gap-3 text-sm">
                <Badge tone={tone(r.status)}>{r.status}</Badge>
                {r.group && <Badge tone="slate">{fmtGroup(r)}</Badge>}
                <span className="text-white">{fmtDT(r.started_at)}</span>
                <span className="text-slate-500">→ {fmtDT(r.finished_at)}</span>
                <span className="badge">{r.trigger}</span>
                <span className="ml-auto text-xs text-slate-400">
                  недель {r.weeks_ok}/{r.weeks_ok + r.weeks_failed} · +{r.added} ~{r.updated} −{r.removed}
                </span>
              </div>
              {r.message && <p className="mt-2 text-xs text-slate-400">{r.message}</p>}
            </div>
          ))}
        </div>
      )}
    </Card>
  )
}