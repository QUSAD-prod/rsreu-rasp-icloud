# rsreu-schedule

Расписание РГРТУ (rasp.rsreu.ru) → Apple Calendar. Сервис парсит расписание групп,
хранит архив в SQLite и отдаёт персональные `.ics`-фиды по webcal-ссылкам.
Студент выбирает свою группу на странице `/join` без пароля и подписывается
одним кликом; расписание обновляется само.

## Возможности

- **Регистрация без пароля** (`/join`): факультет → номер группы → webcal-ссылка.
  Одна ссылка на группу — повторный выбор возвращает существующую.
- **Каталог групп** тянется с rasp.rsreu.ru и кэшируется в БД на 24 часа.
- **Единая БД всего расписания**: одна SQLite-база всех факультетов и групп,
  без отдельных бэкап-файлов. Запись обновляется, только если свежие данные
  отличаются от сохранённых (хэш пары), исчезнувшие пары снимаются soft-delete.
- **Зеркало источника — единственный парсер**: nightly проход по всем факультетам
  и группам в 1–25 параллельных потоков (по умолчанию 6). Если БД пуста или
  отстала — сходу полный проход (все доступные даты; недели обнаруживаются на
  сайте, не фиксированы). Если БД свежая — инкрементальный: текущая и будущие
  недели + непокрытые пробелы; прошлые недели, уже сохранённые в БД, не
  переспрашиваются. При сбое запроса все потоки останавливаются на 5 секунд
  и повторяют.
- **Ручные проходы** на «Обзоре»: «Запросить всё с источника» (все недели
  заново), «Текущая + будущие недели», выборочное обновление периода (from/to).
- **Подписки обновляются из общей БД**: отдельных прогонов по каждой
  подписке нет. Новая подписка на покрытую группу получает фид сразу из БД;
  на непокрытую — одиночный проход группы. Кнопка «Обновить подписки»
  пересобирает фиды из БД без запросов к источнику. Окно −30/+30 дней.
- **Архив навсегда**: снятые пары сохраняются (soft-delete), изменения получают
  `SEQUENCE` — Apple обновляет событие, а не плодит дубли. Поиск, фильтры, CSV.
  Календарь архива загружается только после выбора факультета и группы.
  Прогресс, ETA и история проходов зеркала — на «Обзоре».
- **Админ-панель** под `ADMIN_PASSWORD`: подписки (ротация/удаление ссылок),
  настройки зеркала. Своего календаря у админа нет — он подписывается через
  `/join` как все.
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

Один контейнер, ничего доустанавливать не нужно. На VPS уже работает Caddy
портфолио (`QUSAD.prod-development`, standalone-режим: `deploy/caddy/Caddyfile`,
сеть `qusad-portfolio_default`, порты 80/443). Расписание подключается к этой
сети и получает поддомен `schedule.qusad-prod.com` — блок уже добавлен в
Caddyfile портфолио. Пошаговая инструкция — в DEPLOY.md того репозитория.

Нужна только A-запись `schedule.qusad-prod.com` на IP сервера.

```bash
git clone <ваш-репозиторий> /opt/rsreu-rasp-icloud && cd /opt/rsreu-rasp-icloud
cp .env.example .env
nano .env                      # ADMIN_PASSWORD обязательно; остальное уже настроено
mkdir -p data && chown 1000:1000 data   # контейнер работает под APP_UID:APP_GID
docker compose up -d --build
docker compose logs -f schedule
# перечитать Caddyfile портфолио без простоя:
cd /opt/QUSAD.prod-development && docker compose exec caddy caddy reload --config /etc/caddy/Caddyfile
```

Проверка: `curl http://127.0.0.1:8090/healthz` → `{"ok":true}`,
снаружи `https://schedule.qusad-prod.com/join`.

Если на VPS вместо standalone поднят общий стек `edge` (`deploy/edge`) —
поставьте `PROXY_NETWORK=edge` и обновите Caddyfile edge (блок там тоже есть).

Без reverse-proxy вообще: `BIND_ADDRESS=0.0.0.0`, `PUBLIC_BASE_URL=http://<IP>:8090`,
`TRAEFIK_ENABLE=false` (без HTTPS); внешнюю сеть создать вручную.

### Ключевые переменные `.env`

| Переменная | Назначение |
|---|---|
| `ADMIN_PASSWORD` | **обязательно** — пароль админ-панели |
| `PUBLIC_BASE_URL` | публичный адрес, напр. `https://schedule.qusad-prod.com` (с префиксом, если он есть) |
| `APP_BASE_PATH` | префикс пути; `/` на поддомене, `/schedule` при деплое подпутём |
| `DOMAIN` | домен (для Traefik-labels, если включены) |
| `TRAEFIK_ENABLE` | `false` за Caddy; `true` — включить Traefik-labels |
| `TRAEFIK_ENTRYPOINTS` / `TRAEFIK_CERTRESOLVER` | `websecure` / `letsencrypt` |
| `PROXY_NETWORK` | внешняя docker-сеть прокси (по умолчанию `qusad-portfolio_default`; `edge` — если поднят общий стек) |
| `BIND_ADDRESS` / `HOST_PORT` | loopback-публикация `127.0.0.1:8090` |
| `RUN_ON_START` | через 20 с после старта: полный проход зеркала, если БД пуста/отстала, иначе пересборка фидов из БД (`true`) |
| `TZ` | таймзона (`Europe/Moscow`) |
| `DATA_PATH` | каталог данных на хосте (`./data`) |
| `APP_UID` / `APP_GID` | владелец файлов данных (1000) |
| `MEM_LIMIT` / `CPU_LIMIT` | лимиты контейнера (256M / 0.75) |

Остальные настройки (окно календарей, напоминания VALARM, retention архива,
старт/пауза/потоки зеркала) меняются в админ-панели без перезапуска.

Зеркало: полный проход ≈ (число групп × их недели) запросов; инкрементальный —
только текущая и будущие недели плюс пробелы покрытия, в разы меньше. Старт по
умолчанию 01:00, 1–25 потоков (по умолчанию 6), пауза между запросами на поток.
При сбое запроса все потоки ждут 5 секунд и повторяют (HTTP 4xx не повторяется).
`archive_retention_days > 0` удалит и зеркало — для полного архива держите 0.

### Важно про префикс

Приложение **само** обслуживает `APP_BASE_PATH` и инжектит `<base href>` в
index.html — **stripPrefix на прокси НЕ нужен** (ни `handle_path` у Caddy,
ни middleware у Traefik). На поддомене `APP_BASE_PATH=/`; при деплое подпутём
приложение получает запросы с префиксом как есть. Порт сервиса 8080.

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

1. Открыть `https://schedule.qusad-prod.com/join` (или `https://<домен>/<префикс>/join`).
2. Выбрать факультет и номер группы → «Получить календарь».
3. «Добавить в Apple Calendar» (webcal) или скопировать `.ics`-ссылку.

Первые пары появляются через ~30 секунд (догоняющий синк новой группы).
Дальше календарь обновляется средствами Apple по `REFRESH-INTERVAL` (1 час).

## Данные

```
data/
  schedule.db          # единая SQLite-БД: события всех групп, прогоны, подписки, настройки
  feeds/<f>-<g>.ics    # фиды групп
```

- Одна БД на всё расписание; резервные копии — обычная копия файла
  `data/schedule.db` (остановив контейнер или через `sqlite3 .backup`).
- Восстановление: остановить контейнер, заменить `data/schedule.db` копией
  (удалив `-wal`/`-shm`), запустить.
- Миграции схемы идемпотентны.

## CLI-подкоманды

```bash
/app/server healthcheck   # используется healthcheck контейнера
/app/server sync          # пересборка фидов всех подписок из БД (без источника)
/app/server mirror [f..]  # проход зеркала (без аргументов — все факультеты; режим full/incremental выбирается по БД)
/app/server version
```

## Тесты

```bash
cd backend && go test ./...   # изоляция групп, миграции, парсер и каталог на
                              # реальных HTML-фикстурах, режимы прохода зеркала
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
backend/internal/syncer/    # планировщик, прогоны, фиды, зеркало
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
