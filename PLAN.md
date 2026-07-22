# Telegram-бот для мониторинга сервера — план реализации

> Спека для Claude Code. Цель — реализовать бота полностью по этому документу.
> Язык кода и идентификаторов — английский. Комментарии в коде — на усмотрение, лучше английские.

---

## 1. Цель и обзор

Лёгкий Telegram-бот, который крутится **на самом сервере** и даёт владельцу:

- **Мониторинг ресурсов**: CPU, RAM/swap, диски по точкам монтирования, load average, uptime, сеть, температура (если доступна).
- **Управление Docker**: список контейнеров, статусы, потребление ресурсов, start/stop/restart, логи.
- **Выполнение команд**: запуск произвольных shell-команд с возвратом stdout/stderr (только для админов).
- **Алертинг**: фоновый мониторинг порогов (CPU/RAM/диск/load) и состояния контейнеров с пушами в Telegram.
- **Контроль доступа**: работа только с whitelisted user ID; для команд — отдельный флаг и аудит.

Приоритеты: **минимальный футпринт** (RAM/CPU/размер бинаря), один статический бинарь без рантайма, простой деплой через systemd либо Docker.

---

## 2. Выбор стека и обоснование

**Язык: Go (1.23+).**

Почему не Python: интерпретатор + зависимости тяжелее по RAM и деплою; для агента, который сам сидит на наблюдаемом сервере, важен минимальный оверхед. Go даёт один статический бинарь ~10–25 МБ, базовое потребление ~15–30 МБ RAM, нативную конкуррентность (фоновый алертинг + обработка апдейтов в одном процессе без воркеров) и кросс-компиляцию под любой arch (x86_64/arm64 — пригодится для VPS, мини-ПК, Raspberry).

Почему не Rust: ещё легче, но дольше писать; Go — золотая середина «лёгкий + быстро реализуемый».

### Зависимости (минимальный набор)

| Назначение | Пакет | Заметка |
|---|---|---|
| Telegram | `github.com/mymmrac/telego` | Идиоматичный, активно поддерживается |
| Системные метрики | `github.com/shirou/gopsutil/v4` | CPU/mem/disk/net/load/host/sensors |
| Docker | **самописный клиент поверх unix-сокета** (см. ниже) | Чтобы не тянуть тяжёлый `docker/docker/client` |
| Конфиг | `github.com/caarlos0/env/v11` | Парсинг env, лёгкий; **без viper** |
| Логи | stdlib `log/slog` | Без внешних зависимостей |
| Планировщик | stdlib `time.Ticker` | Без внешнего cron |

**Решение по Docker.** Официальный SDK `github.com/docker/docker/client` тянет за собой весь moby-дерево зависимостей и раздувает бинарь. Нам нужно всего несколько эндпоинтов стабильного Docker Engine API, поэтому **по умолчанию делаем тонкий HTTP-клиент поверх `/var/run/docker.sock`** (zero heavy deps, бинарь остаётся маленьким).

```go
// internal/docker/client.go — суть транспорта
httpClient := &http.Client{
    Timeout: 10 * time.Second,
    Transport: &http.Transport{
        DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
            return (&net.Dialer{}).DialContext(ctx, "unix", socketPath) // /var/run/docker.sock
        },
    },
}
// Запросы вида: GET http://unix/v1.43/containers/json?all=1
```

Нужные эндпоинты Engine API:
- `GET /containers/json?all=1` — список
- `GET /containers/{id}/json` — inspect (статус, health)
- `GET /containers/{id}/stats?stream=false` — разовый снимок stats (CPU%, mem)
- `POST /containers/{id}/start` `/stop` `/restart`
- `GET /containers/{id}/logs?stdout=1&stderr=1&tail=N` — логи (формат с 8-байтовым заголовком на кадр, **нужно демультиплексировать**)

> Альтернатива: если важнее скорость разработки, чем размер бинаря — взять `docker/docker/client`. Но по умолчанию идём тонким клиентом.

---

## 3. Архитектура

Один процесс, несколько горутин:

```
                ┌─────────────────────────────────────────┐
                │                 main                      │
                │  config → logger → graceful shutdown      │
                └───────────────┬───────────────────────────┘
                                │
          ┌─────────────────────┼─────────────────────────┐
          │                     │                          │
   ┌──────▼──────┐      ┌───────▼────────┐        ┌────────▼────────┐
   │  Bot/Router │      │  Alert engine  │        │  Collectors     │
   │  (telego)   │      │  (time.Ticker) │        │  system, docker │
   │  + auth mw  │      │  thresholds +  │◄───────►│  executor       │
   │  + keyboards│      │  cooldown      │        │                 │
   └──────┬──────┘      └───────┬────────┘        └─────────────────┘
          │                     │
          └──────────┬──────────┘
                     │ telego.SendMessage / EditMessage
              ┌──────▼──────┐
              │  Telegram   │
              └─────────────┘
```

- **Bot/Router** — принимает апдейты (long polling), маршрутизирует команды и callback-кнопки, прогоняет через auth middleware.
- **Collectors** — `system` (gopsutil) и `docker` (тонкий клиент); чистые функции, отдают структуры с метриками; переиспользуются и ботом, и движком алертов.
- **Executor** — запуск команд через `os/exec` с контекстом-таймаутом, лимитом вывода, аудит-логом.
- **Alert engine** — тикер опрашивает коллекторы, сравнивает с порогами, шлёт алерты с cooldown’ом и уведомлением о восстановлении.

---

## 4. Структура проекта

```
servmon-bot/
├── cmd/
│   └── servmon/
│       └── main.go              # bootstrap, DI, signal handling
├── internal/
│   ├── config/
│   │   └── config.go            # env-конфиг + валидация
│   ├── bot/
│   │   ├── bot.go               # инициализация telego, long polling loop
│   │   ├── router.go            # регистрация хэндлеров команд/callback
│   │   ├── middleware.go        # auth (allowlist), recover, audit
│   │   ├── keyboards.go         # inline-клавиатуры
│   │   ├── format.go            # рендер дашбордов, прогресс-бары, escape
│   │   └── handlers/
│   │       ├── status.go        # /status /cpu /mem /disk /net /top /uptime
│   │       ├── docker.go        # /docker + callback actions
│   │       └── exec.go          # /exec
│   ├── system/
│   │   └── collector.go         # gopsutil обёртки → метрики
│   ├── docker/
│   │   ├── client.go            # HTTP-over-socket клиент
│   │   ├── types.go             # структуры ответов Engine API
│   │   └── logs.go              # демультиплексирование stream-логов
│   ├── executor/
│   │   └── executor.go          # запуск команд: timeout, лимиты, allowlist
│   └── alerts/
│       ├── engine.go            # тикер, оценка порогов, cooldown
│       └── rules.go             # описание правил/порогов
├── deploy/
│   ├── Dockerfile
│   ├── docker-compose.yml
│   └── servmon.service          # systemd unit
├── .env.example
├── go.mod
├── go.sum
├── Makefile                     # build, run, lint, test, cross-compile
└── README.md
```

---

## 5. Конфигурация

Всё через env (12-factor). `.env.example` обязателен. Парсинг — `caarlos0/env/v11`.

| Переменная | Тип | Default | Описание |
|---|---|---|---|
| `BOT_TOKEN` | string | — | **Обязательно.** Токен бота |
| `ADMIN_IDS` | []int64 | — | **Обязательно.** ID админов (через запятую) |
| `ALERT_CHAT_ID` | int64 | первый из `ADMIN_IDS` | Куда слать алерты |
| `POLL_INTERVAL` | duration | `60s` | Период опроса для алертов |
| `CPU_THRESHOLD` | float | `90` | Порог CPU %, выше → алерт |
| `MEM_THRESHOLD` | float | `90` | Порог RAM % |
| `DISK_THRESHOLD` | float | `90` | Порог заполнения диска % (на каждую точку) |
| `LOAD_THRESHOLD` | float | `0` (выкл) | Порог load average (1m); 0 = не проверять |
| `ALERT_COOLDOWN` | duration | `15m` | Анти-спам: не повторять алерт по тому же поводу |
| `WATCH_CONTAINERS` | []string | все | Имена контейнеров для алертов о падении (пусто = все) |
| `EXEC_ENABLED` | bool | `false` | Глобальный выключатель `/exec` |
| `EXEC_TIMEOUT` | duration | `30s` | Таймаут команды |
| `EXEC_SHELL` | string | `/bin/sh` | Шелл для `-c` |
| `EXEC_ALLOWLIST` | []string | пусто | Если задан — разрешены только эти команды (по первому токену) |
| `EXEC_MAX_OUTPUT` | int | `8000` | Лимит символов вывода до отправки файлом |
| `DOCKER_ENABLED` | bool | `true` | Включить Docker-функции |
| `DOCKER_SOCKET` | string | `/var/run/docker.sock` | Путь к сокету |
| `DOCKER_API_VERSION` | string | `v1.43` | Версия Engine API |
| `HOST_PROC` | string | пусто | Для запуска в контейнере: `/host/proc` |
| `HOST_SYS` | string | пусто | Для запуска в контейнере: `/host/sys` |
| `LOG_LEVEL` | string | `info` | `debug`/`info`/`warn`/`error` |

Валидация при старте: `BOT_TOKEN` и `ADMIN_IDS` не пустые; если `EXEC_ENABLED=true` — предупредить в лог о рисках; если задан `HOST_PROC` — выставить env для gopsutil (`HOST_PROC`/`HOST_SYS`).

---

## 6. Функциональность

### 6.1 Мониторинг системы (`internal/system`)

Коллектор отдаёт структуру, бот рендерит. Метрики через gopsutil:

- **CPU**: суммарная загрузка % (`cpu.Percent` с интервалом ~500ms), кол-во ядер, по желанию — per-core.
- **Память**: total/used/available/percent (`mem.VirtualMemory`), swap (`mem.SwapMemory`).
- **Диски**: по каждой реальной точке монтирования (`disk.Partitions(false)` → `disk.Usage`), фильтровать псевдо-ФС (tmpfs, overlay, devtmpfs и т.п.).
- **Load average**: 1/5/15m (`load.Avg`).
- **Uptime / boot time / host info**: `host.Info` (ОС, kernel, hostname, uptime).
- **Сеть**: `net.IOCounters` — bytes/packets sent/recv; для скорости считать дельту между двумя замерами.
- **Температура** (опционально, may be empty): `host.SensorsTemperatures`.
- **Top процессы**: `process.Processes` → сортировать по CPU% или RSS, top-N.

### 6.2 Docker (`internal/docker`)

Через тонкий клиент (раздел 2). Возможности:
- Список контейнеров: имя, image, статус, uptime, health.
- Stats разово: CPU%, mem usage/limit, по желанию net/block I/O. **CPU% считать вручную** по дельтам `cpu_stats` vs `precpu_stats` (формула из Docker API).
- Действия: start / stop / restart (с подтверждением для stop/restart).
- Логи: tail N строк, с демультиплексированием stdout/stderr-кадров.

### 6.3 Выполнение команд (`internal/executor`)

```
/exec <command...>
```
- Доступно **только админам** и только при `EXEC_ENABLED=true`.
- Запуск: `exec.CommandContext(ctx, EXEC_SHELL, "-c", cmd)` с таймаутом `EXEC_TIMEOUT`.
- Если задан `EXEC_ALLOWLIST` — проверять первый токен команды против списка, иначе отказ.
- Собирать stdout+stderr; код возврата показывать.
- **Лимит вывода**: если > `EXEC_MAX_OUTPUT` символов — обрезать в сообщении и приложить полный вывод файлом (`SendDocument`). Сообщения Telegram ограничены 4096 символами — учитывать всегда, длинное резать/слать файлом.
- Вывод оборачивать в `<pre>`-блок (HTML parse mode) с экранированием.
- **Аудит**: каждый запуск логировать `slog` с user ID, командой, кодом возврата, длительностью.

### 6.4 Алертинг (`internal/alerts`)

- Горутина с `time.Ticker(POLL_INTERVAL)`.
- На каждом тике собрать метрики и проверить правила:
  - CPU% > `CPU_THRESHOLD`
  - MEM% > `MEM_THRESHOLD`
  - любой диск% > `DISK_THRESHOLD`
  - load1 > `LOAD_THRESHOLD` (если > 0)
  - контейнер из `WATCH_CONTAINERS` (или любой) перешёл в exited/dead
- **Состояние + cooldown**: хранить in-memory статус каждого правила (active/ok) и время последнего алерта; не повторять чаще `ALERT_COOLDOWN`. При возврате в норму — слать «recovered ✅».
- Алерты идут в `ALERT_CHAT_ID`.
- Состояние держать в памяти (持久ность не требуется); при рестарте — чистый старт.

### 6.5 Контроль доступа (`internal/bot/middleware.go`)

- Middleware на каждый апдейт: извлечь user ID, проверить в `ADMIN_IDS`; если нет — игнор (или короткий «access denied», без раскрытия функционала).
- `recover()`-middleware: ловить панику в хэндлере, логировать, не ронять процесс.
- Audit-middleware: логировать входящие команды от админов.

---

## 7. Команды и UX

Parse mode — **HTML** (проще экранировать, чем MarkdownV2). Везде — аккуратный escape пользовательского/системного текста.

| Команда | Действие |
|---|---|
| `/start`, `/help` | Приветствие + список команд + главное меню (inline) |
| `/status` | Дашборд: CPU, RAM, swap, диски, load, uptime, hostname. Кнопка «🔄 Обновить» (edit message) |
| `/cpu` | Детально CPU (+ per-core опционально) |
| `/mem` | Память и swap |
| `/disk` | Все точки монтирования с прогресс-барами |
| `/net` | Сетевые счётчики / скорость |
| `/top` | Top-N процессов по CPU/RAM (переключатель кнопкой) |
| `/uptime` | Uptime, boot time, инфо о хосте |
| `/docker` | Список контейнеров; у каждого inline-кнопки: ▶️ start / ⏹ stop / 🔄 restart / 📊 stats / 📜 logs |
| `/logs <name> [lines]` | Логи контейнера (по умолчанию 50 строк) |
| `/exec <cmd>` | Выполнить команду (если включено и админ) |
| `/alerts` | Текущие пороги и состояние правил |

**UX-детали:**
- Прогресс-бары текстом: `[████████░░] 80%` + цветовой индикатор 🟢/🟡/🔴 по порогам.
- Дашборды — через **edit message** по кнопке «Обновить», чтобы не плодить сообщения.
- Длинные списки контейнеров и логи — пагинация callback-кнопками.
- Деструктивные действия (stop/restart контейнера, опасные команды) — шаг подтверждения inline-кнопкой.
- Главное меню в `/start` — навигация по разделам кнопками.

Пример хэндлера (telego, иллюстративно):

```go
func (h *Handlers) Status(ctx *th.Context, msg telego.Message) error {
    snap, err := h.sys.Collect(ctx) // system.Collector
    if err != nil {
        return reply(ctx, msg.Chat.ID, "⚠️ Не удалось собрать метрики")
    }
    text := h.fmt.RenderDashboard(snap)
    _, err = ctx.Bot().SendMessage(ctx, tu.Message(tu.ID(msg.Chat.ID), text).
        WithParseMode(telego.ModeHTML).
        WithReplyMarkup(refreshKeyboard("status")))
    return err
}
```

---

## 8. Безопасность

Это инструмент с потенциально полным доступом к серверу — безопасность закладываем в дизайн:

1. **Allowlist по user ID** обязателен; неизвестные игнорируются.
2. **`/exec` выключен по умолчанию** (`EXEC_ENABLED=false`); включение требует осознанного действия + предупреждение в лог.
3. **Опциональный `EXEC_ALLOWLIST`** для режима «только разрешённые команды».
4. **Таймаут и лимит вывода** на каждую команду.
5. **Аудит**: все `/exec` и админ-команды логируются (кто, что, когда, результат).
6. **Привилегии процесса**: рекомендовать запуск под **отдельным непривилегированным пользователем**; если нужны привилегированные действия — точечные правила в `sudoers` для конкретных команд, **а не запуск бота от root**. Прописать это в README.
7. **Секреты**: `BOT_TOKEN` — только через env/секрет-файл, не в репозиторий; `.env` в `.gitignore`; `.env.example` без значений.
8. **Подтверждение деструктива** (stop/restart, опасные shell-команды).
9. **Docker-сокет = root-эквивалент**: предупредить, что монтирование `docker.sock` даёт полный контроль над хостом; давать только если Docker-функции реально нужны.

---

## 9. Деплой

Два варианта. **Важная развилка по видимости хоста и `/exec`:**

- **systemd (голый бинарь) — рекомендуется**, если нужен полный обзор хоста и выполнение команд **на самом хосте**. Бинарь видит реальные `/proc`, `/sys`, реальные диски и исполняет команды в контексте хоста.
- **Docker** — проще раскатывать, но: метрики хоста требуют монтирования `/proc`,`/sys` и `HOST_PROC`/`HOST_SYS`; команды `/exec` будут выполняться **внутри контейнера**, а не на хосте; для Docker-функций нужен проброс сокета.

### 9.1 Dockerfile (multi-stage, минимальный образ)

```dockerfile
# build
FROM golang:1.23-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /servmon ./cmd/servmon

# runtime
FROM alpine:3.20
RUN apk add --no-cache ca-certificates tzdata
COPY --from=build /servmon /usr/local/bin/servmon
ENTRYPOINT ["servmon"]
```

> Если `/exec` не нужен и не используется shell — можно финальный образ собрать на `scratch`/`distroless` для ещё меньшего размера. Для `/exec` внутри контейнера нужен shell → alpine.

### 9.2 docker-compose.yml

```yaml
services:
  servmon:
    build: .
    container_name: servmon-bot
    restart: unless-stopped
    environment:
      BOT_TOKEN: ${BOT_TOKEN}
      ADMIN_IDS: ${ADMIN_IDS}
      DOCKER_ENABLED: "true"
      HOST_PROC: /host/proc
      HOST_SYS: /host/sys
      # EXEC_ENABLED: "false"  # см. оговорку: exec пойдёт внутри контейнера
    volumes:
      - /var/run/docker.sock:/var/run/docker.sock:ro
      - /proc:/host/proc:ro
      - /sys:/host/sys:ro
    # pid: host   # включить для корректного top по процессам хоста
```

### 9.3 systemd unit (`deploy/servmon.service`)

```ini
[Unit]
Description=Telegram server monitor bot
After=network-online.target docker.service
Wants=network-online.target

[Service]
Type=simple
User=servmon
Group=servmon
EnvironmentFile=/etc/servmon/servmon.env
ExecStart=/usr/local/bin/servmon
Restart=on-failure
RestartSec=5
# Усиление (опционально, ослабить под нужды /exec и sudo):
NoNewPrivileges=true
ProtectSystem=strict
ProtectHome=true
PrivateTmp=true

[Install]
WantedBy=multi-user.target
```

> Для доступа к Docker-сокету пользователя `servmon` добавить в группу `docker` (это тоже root-эквивалент — учитывать).

---

## 10. План реализации (фазы для Claude Code)

Реализовывать поэтапно, каждая фаза — рабочее состояние.

- **Фаза 0 — каркас.** `go mod init`, структура каталогов, `config` + `.env.example`, `slog`-логгер, graceful shutdown по SIGINT/SIGTERM, подключение telego, long polling, `/start` `/help`, auth + recover + audit middleware.
- **Фаза 1 — системный мониторинг.** `system.Collector` на gopsutil; хэндлеры `/status` (+кнопка обновления), `/cpu`, `/mem`, `/disk`, `/net`, `/top`, `/uptime`; `format.go` (прогресс-бары, индикаторы, HTML-escape).
- **Фаза 2 — Docker.** Тонкий клиент поверх сокета; `/docker` со списком и inline-действиями; stats (ручной расчёт CPU%); `/logs` с демультиплексированием; подтверждение для stop/restart.
- **Фаза 3 — выполнение команд.** `executor` (timeout, allowlist, лимит/файл вывода, аудит); `/exec` за флагом `EXEC_ENABLED` и admin-проверкой; подтверждение деструктива.
- **Фаза 4 — алертинг.** `alerts.engine` на тикере; правила CPU/MEM/DISK/LOAD/контейнеры; cooldown + recovered-уведомления; `/alerts`.
- **Фаза 5 — деплой и доки.** Dockerfile, docker-compose, systemd unit, Makefile (build/run/lint/test/cross-compile под arm64+amd64), README с инструкцией, оговорками по безопасности и развилкой systemd/Docker.

---

## 11. Тестирование

- **Unit:**
  - `executor`: соблюдение таймаута, обрезка вывода, отказ при пустом allowlist-нарушении, корректный код возврата.
  - `alerts`: переходы ok↔active, соблюдение cooldown, recovered-уведомления (мокнуть метрики).
  - `docker`: демультиплексирование логов, расчёт CPU% по фикстурам JSON.
  - `format`: рендер прогресс-баров и корректный HTML-escape.
- **Integration (по возможности):** мок Docker-сокета (тестовый unix-listener, отдающий фикстуры Engine API).
- **Ручной чек-лист:** запуск, проверка `/status` на реальной машине; `/docker` старт/стоп тестового контейнера; `/exec echo ok`; искусственно вызвать алерт (например, `stress`/заполнить tmpfs) и проверить пуш + recovered.
- `go vet` + `golangci-lint` в Makefile/CI.

---

## 12. Возможные расширения (не для первой версии)

- Графики метрик (рендер PNG спарклайнов и отправка картинкой).
- Webhook вместо long polling (для прод-нагрузки/нескольких инстансов).
- Мульти-хост: один бот опрашивает несколько агентов.
- Персистентность истории метрик (SQLite) для трендов.
- systemd-юниты как объект мониторинга (статусы сервисов).
- Настройка порогов прямо из чата с сохранением в файл.
- Проверка обновлений пакетов / доступного места по расписанию.

---

### Acceptance criteria (кратко)

- Один статический бинарь, запускается под непривилегированным пользователем.
- `/status`, `/docker`, `/exec` (за флагом), алертинг — работают.
- Доступ только у `ADMIN_IDS`; все админ-действия и `/exec` — в аудит-логе.
- Длинный вывод не ломает Telegram (обрезка/файл).
- Есть рабочие Dockerfile, docker-compose, systemd unit и README с оговорками по безопасности.

---

## Статус реализации (обновлено)

- Фазы 0–5 реализованы; дополнительно закрыты пагинация Docker, подтверждение `/exec`, первоначальная проверка алертов и исчезновение наблюдаемых контейнеров.
- Все расширения из раздела 12 реализованы: PNG-графики, Telegram webhook, hub/agent multi-host, SQLite-история, systemd-сервисы, сохраняемые пороги из чата и плановые проверки пакетов/свободного места.
- Multi-host работает тремя ролями одного бинарника: `standalone`, `hub`, `agent`. Деструктивные callback-действия привязаны к конкретному host ID.
- Актуальная конфигурация и схема развёртывания описаны в `README.md`, `.env.example`, `hosts.example.json` и `deploy/servmon-agent.service`.
