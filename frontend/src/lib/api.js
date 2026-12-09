import { cfg } from './config'

export class ApiError extends Error {
  constructor(msg, status) { super(msg); this.status = status }
}

export async function api(path, { method = 'GET', body, signal } = {}) {
  const res = await fetch(cfg.basePath + path, {
    method, signal, credentials: 'include',
    headers: body ? { 'Content-Type': 'application/json' } : undefined,
    body: body ? JSON.stringify(body) : undefined,
  })
  const text = await res.text()
  const data = text ? JSON.parse(text) : null
  if (!res.ok) throw new ApiError(data?.error || `HTTP ${res.status}`, res.status)
  return data
}

export const exportUrl = (params = {}) =>
  cfg.basePath + '/api/export/csv?' + new URLSearchParams(params).toString()

export function toast(message, kind = 'ok') {
  window.dispatchEvent(new CustomEvent('app:toast', { detail: { message, kind } }))
}

export const fmtDT = (iso) => iso
  ? new Date(iso).toLocaleString('ru-RU', { day: '2-digit', month: '2-digit', hour: '2-digit', minute: '2-digit' })
  : '—'

export const fmtDate = (d) => new Date(d + 'T00:00:00').toLocaleDateString('ru-RU',
  { day: '2-digit', month: 'short', weekday: 'short' })

// реальный номер группы + внутренний id источника; объединённая пара — перечисление
export const fmtGroup = (e) => {
  if (e.groups?.length) {
    const labels = e.groups.map((g) => g.label).filter(Boolean)
    const ids = e.groups.map((g) => g.group)
    return labels.length ? `${labels.join(', ')} (id: ${ids.join(', ')})` : `(id: ${ids.join(', ')})`
  }
  return e.label ? `${e.label} (id: ${e.group})` : `(id: ${e.group})`
}