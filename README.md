# rsreu-schedule

Расписание РГРТУ (rasp.rsreu.ru) → Apple Calendar. Сервис парсит расписание групп,
хранит архив в SQLite и отдаёт персональные `.ics`-фиды по webcal-ссылкам.
Студент выбирает свою группу на странице `/join` без пароля и подписывается
одним кликом; расписание обновляется само.

## Возможности

- **Регистрация без пароля** (`/join`): факультет → номер группы → webcal-ссылка.
  Одна ссылка на группу — повторный выбор возвращает существующую.
- **Каталог групп** тянется с rasp.rsreu.ru и кэшируется в БД на 24 часа.
- **Синхронизация** всех зарегистрированных групп по расписанию: точные времена
  (`times`) или N равномерных проверок в день (`per_day`). Окно −30/+30 дней.
- **Устойчивость к сбоям сайта**: политики `keep_last` (ничего не менять),
  `partial` (обновить доступные недели), `warn` (+ событие-предупреждение в календаре).
- **Архив навсегда**: снятые пары сохраняются (soft-delete), изменения получают
  `SEQUENCE` — Apple обновляет событие, а не плодит дубли. Поиск, фильтры, CSV.
- **Админ-панель** под `ADMIN_PASSWORD`: подписки, прогоны, настройки, ротация токена.
- **Бэкапы на сервере**: ежедневно в 03:30 `VACUUM INTO` в `data/backups/`,
  хранится последние N (по умолчанию 7, настраивается 1–90).
- Детерминированные UID и ETag/304 для фидов, rate-limit публичных эндпоинтов.

## Стек

Go 1.24 (без CGO: `modernc.org/sqlite`, goquery, robfig/cron) + React 18 / Vite 5 /
Tailwind 3 / framer-motion. Один контейнер: Go раздаёт собранный фронтенд и API.

## Быстрый старт (локально)

```bash
# бэкенд
cd backend
ADMIN_PASSWORD=dev go run ./cmd/server
# фронтенд (в другом терминале)
cd frontend
npm install
npm run dev   # http://localhost:5173, /api и /feed проксируются на :8080
```

Студенческая страница: `http://localhost:5173/join`, админка: `/login`.

## Деплой на VPS (Docker Compose)

Нужны: Docker с compose-плагином и внешняя сеть reverse-proxy (Traefik или nginx).

```bash
git clone <ваш-репозиторий> rsreu-schedule && cd rsreu-schedule
cp .env.example .env
nano .env                      # см. таблицу ниже
docker network create proxy    # если ещё не создана
docker compose up -d --build
docker compose logs -f schedule
```

Проверка: `curl http://127.0.0.1:8090/healthz` → `{"ok":true}`.

### Ключевые переменные `.env`

| Переменная | Назначение |
|---|---|
| `ADMIN_PASSWORD` | **обязательно** — пароль админ-панели |
| `PUBLIC_BASE_URL` | публичный адрес с префиксом, напр. `https://example.com/schedule` |
| `APP_BASE_PATH` | префикс пути (`/schedule`); приложение обслуживает его само |
| `DOMAIN` | домен для Traefik-роутера |
| `TRAEFIK_ENABLE` | `true` — включить Traefik-labels |
| `TRAEFIK_ENTRYPOINTS` / `TRAEFIK_CERTRESOLVER` | `websecure` / `letsencrypt` |
| `PROXY_NETWORK` | внешняя docker-сеть прокси (по умолчанию `proxy`) |
| `BIND_ADDRESS` / `HOST_PORT` | loopback-публикация `127.0.0.1:8090` |
| `FACULTY` / `GROUP` | группа админ-панели по умолчанию (id с сайта, напр. `4` / `882`) |
| `FEED_TOKEN` | токен фида админ-группы; пусто → сгенерируется |
| `RUN_ON_START` | синк через 20 с после старта (`true`) |
| `TZ` | таймзона (`Europe/Moscow`) |
| `DATA_PATH` | каталог данных на хосте (`./data`) |
| `APP_UID` / `APP_GID` | владелец файлов данных (1000) |
| `MEM_LIMIT` / `CPU_LIMIT` | лимиты контейнера (256M / 0.75) |

Остальные настройки (времена проверок, окно, политика сбоев, напоминания VALARM,
retention архива, число бэкапов) меняются в админ-панели без перезапуска.

### Важно про префикс

Приложение **само** обслуживает `APP_BASE_PATH` и инжектит `<base href>` в
index.html — **stripPrefix-middleware на Traefik НЕ нужен**. Роутер:
`Host(DOMAIN) && PathPrefix(/schedule)`, порт сервиса 8080.

### Вариант с nginx вместо Traefik

```nginx
location /schedule/ {
    proxy_pass http://127.0.0.1:8090;   # URI передаётся как есть, с префиксом
    proxy_set_header Host $host;
    proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
    proxy_set_header X-Forwarded-Proto $scheme;
}
```

`TRAEFIK_ENABLE=false` в `.env`.

## Подписка для студентов

1. Открыть `https://<домен>/schedule/join`.
2. Выбрать факультет и номер группы → «Получить календарь».
3. «Добавить в Apple Calendar» (webcal) или скопировать `.ics`-ссылку.

Первые пары появляются через ~30 секунд (догоняющий синк новой группы).
Дальше календарь обновляется средствами Apple по `REFRESH-INTERVAL` (1 час).

## Данные и бэкапы

```
data/
  schedule.db          # SQLite: события всех групп, прогоны, подписки, настройки
  feeds/<f>-<g>.ics    # фиды групп
  backups/             # ежедневные бэкапы + pre-migrate перед миграциями
```

- Автобэкап: 03:30 ежедневно, ротация — последние `backup_keep` файлов.
- Ручной: `docker compose exec schedule /app/server backup [путь]`.
- Восстановление: остановить контейнер, заменить `data/schedule.db` файлом
  бэкапа (удалив `-wal`/`-shm`), запустить.
- Миграции схемы идемпотентны и делают пре-бэкап автоматически.

## CLI-подкоманды

```bash
/app/server healthcheck   # используется healthcheck контейнера
/app/server backup [dst]  # VACUUM INTO
/app/server sync          # разовый прогон всех подписок
/app/server version
```

## Тесты

```bash
cd backend && go test ./...   # изоляция групп, миграции, парсер и каталог на
                              # реальных HTML-фикстурах, ротация бэкапов
cd frontend && npm run build
```

## Структура

```
backend/cmd/server/         # вход, подкоманды
backend/internal/config/    # env
backend/internal/model/     # настройки, события, UID
backend/internal/store/     # SQLite, миграции, подписки
backend/internal/rsreu/     # HTTP-клиент, парсер недели, каталог групп
backend/internal/ical/      # RFC5545-генератор
backend/internal/syncer/    # планировщик, прогоны, фиды, бэкапы
backend/internal/web/       # API, сессии, фиды, SPA
frontend/src/pages/         # Join/Register, Login, Dashboard, Subscriptions,
                            # Archive, Settings, Runs
```

## Лицензии

Проект — [MIT](LICENSE). Все зависимости — permissive:

- Go (в бинаре): MIT (`robfig/cron`, `go-humanize`, `go-isatty`, `go-strftime`),
  BSD-2/BSD-3 (`goquery`, `cascadia`, `x/net`, `x/sys`, `modernc.org/*`, `uuid`,
  `bigfft`). SQLite внутри `modernc.org/sqlite` — public domain.
- Фронтенд-рантайм: MIT (`react`, `react-dom`, `react-router-dom`, `framer-motion`).
- Сборка: MIT/ISC/Apache-2.0/0BSD (Vite, Tailwind, PostCSS и пр.),
  CC-BY-4.0 — только данные caniuse-lite (не код).

Copyleft-зависимостей (GPL/AGPL) нет.
