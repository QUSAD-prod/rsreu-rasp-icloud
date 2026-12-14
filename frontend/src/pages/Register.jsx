import { useEffect, useMemo, useState } from 'react'
import { PublicPage } from '../components/Shell'
import { api, toast } from '../lib/api'
import { Button, Card, Empty, Field, Icon, Input, Select, Spinner, Title } from '../components/ui'

export default function Register() {
  const [faculties, setFaculties] = useState([])
  const [catalogError, setCatalogError] = useState('')
  const [catalogBusy, setCatalogBusy] = useState(true)
  const [retry, setRetry] = useState(0)
  const [groupsError, setGroupsError] = useState('')
  const [groupRetry, setGroupRetry] = useState(0)
  const [faculty, setFaculty] = useState('')
  const [groups, setGroups] = useState([])
  const [loadingGroups, setLoadingGroups] = useState(false)
  const [q, setQ] = useState('')
  const [group, setGroup] = useState(null)
  const [busy, setBusy] = useState(false)
  const [result, setResult] = useState(() => {
    try { return JSON.parse(localStorage.getItem('rsreu_join')) } catch { return null }
  })

  useEffect(() => {
    const controller = new AbortController()
    setCatalogError('')
    setCatalogBusy(true)
    api('/api/catalog', { signal: controller.signal })
      .then((d) => {
        if (controller.signal.aborted) return
        setFaculties(d.faculties || [])
        if (!d.faculties?.length) setCatalogError('В каталоге пока нет факультетов.')
      })
      .catch(() => { if (!controller.signal.aborted) setCatalogError('Не удалось загрузить факультеты.') })
      .finally(() => { if (!controller.signal.aborted) setCatalogBusy(false) })
    return () => controller.abort()
  }, [retry])

  useEffect(() => {
    if (!faculty) return
    setGroupsError('')
    setLoadingGroups(true)
    const controller = new AbortController()
    api('/api/catalog?faculty=' + faculty, { signal: controller.signal })
      .then((data) => {
        if (controller.signal.aborted) return
        setGroups(data.groups || [])
        if (data.stale) toast('Показан сохранённый каталог. Сайт вуза временно недоступен.', 'warn')
      })
      .catch(() => { if (!controller.signal.aborted) setGroupsError('Не удалось загрузить группы.') })
      .finally(() => { if (!controller.signal.aborted) setLoadingGroups(false) })
    return () => controller.abort()
  }, [faculty, groupRetry])

  const pickFaculty = (value) => {
    setFaculty(value)
    setGroup(null)
    setGroups([])
    setQ('')
    setLoadingGroups(Boolean(value))
  }

  const filtered = useMemo(() => {
    const s = q.trim().toLowerCase()
    return s ? groups.filter((g) => g.label.toLowerCase().includes(s)) : groups
  }, [groups, q])

  const submit = async () => {
    if (!group || !faculty) return
    setBusy(true)
    try {
      const r = await api('/api/register', { method: 'POST', body: { faculty, group: String(group.value) } })
      setResult(r)
      try { localStorage.setItem('rsreu_join', JSON.stringify(r)) } catch { /* Ссылка доступна до закрытия страницы. */ }
      toast(r.created ? 'Группа добавлена, расписание загружается…' : 'Эта группа уже зарегистрирована — вот её ссылка')
    } catch (e) { toast(e.message, 'bad') } finally { setBusy(false) }
  }

  const copy = async (text) => {
    try { await navigator.clipboard.writeText(text); toast('Ссылка скопирована') }
    catch { toast('Не удалось скопировать', 'bad') }
  }

  const reset = () => {
    setResult(null)
    pickFaculty('')
    try { localStorage.removeItem('rsreu_join') } catch { /* Хранилище недоступно. */ }
  }

  return (
    <PublicPage>
      {!result ? (
        <Card className="join-panel">
          <Title sub="Выбери факультет, затем найди номер в списке.">Календарь группы</Title>
          <div className="space-y-4">
            <Field label="Факультет">
              <Select value={faculty} onChange={(e) => pickFaculty(e.target.value)} disabled={busy || catalogBusy}>
                <option value="">{catalogBusy ? 'Загрузка…' : 'Выбери факультет'}</option>
                {faculties.map((f) => <option key={f.value} value={f.value}>{f.label}</option>)}
              </Select>
            </Field>
            {catalogError ? (
              <div role="alert" className="inline-error">
                <p>{catalogError}</p>
                <Button onClick={() => setRetry((x) => x + 1)}><Icon name="refresh" /> Повторить</Button>
              </div>
            ) : (
              <Field label="Номер группы">
                <Input type="search" autoComplete="off" disabled={!faculty || busy}
                  placeholder="Например, 447" value={q}
                  onChange={(e) => { setQ(e.target.value); setGroup(null) }} />
              </Field>
            )}
          </div>
          {faculty && !catalogError && (
            <div className="group-grid" role="group" aria-label="Список групп">
              {loadingGroups ? <Spinner /> : groupsError ? (
                <div role="alert" className="inline-error">
                  <p>{groupsError}</p>
                  <Button onClick={() => setGroupRetry((x) => x + 1)}><Icon name="refresh" /> Повторить</Button>
                </div>
              ) : filtered.length === 0 ? <Empty>Группы не найдены</Empty> : filtered.map((g) => (
                <button key={g.value} type="button" disabled={busy} aria-pressed={group?.value === g.value}
                  onClick={() => { setGroup(g); setQ(g.label) }}>
                  {g.label}
                  {group?.value === g.value && <Icon name="check" />}
                </button>
              ))}
            </div>
          )}
          <Button variant="primary" className="submit" disabled={!group || busy} onClick={submit}>
            {busy ? 'Получаю ссылку…' : group ? 'Получить календарь группы ' + group.label : 'Получить календарь'}
            {busy ? <Spinner /> : <Icon name="arrow" className="h-5 w-5" />}
          </Button>
        </Card>
      ) : (
        <Card className="join-panel">
          <div className="flex flex-wrap items-baseline justify-between gap-2">
            <h2>Группа {result.label}</h2>
            <button type="button" className="text-link" onClick={reset}>Сменить группу</button>
          </div>
          <div className="copy-row">
            <code>{result.url}</code>
            <button type="button" className="theme-btn" aria-label="Скопировать ссылку" onClick={() => copy(result.url)}>
              <Icon name="copy" />
            </button>
          </div>
          <a className="btn-primary submit" href={result.webcal}>Добавить в Apple Calendar <Icon name="out" /></a>
          <a className="btn-ghost w-full mt-2" href={result.url}><Icon name="download" /> Скачать файл .ics</a>
          <p className="mt-4 note">Подписка обновляется автоматически. Первая загрузка может занять несколько минут. Скачанный файл не обновляется.</p>
        </Card>
      )}
    </PublicPage>
  )
}
