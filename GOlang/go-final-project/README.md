# Go Services

Два Go-модуля с директивой `go 1.22.2`. HTTP принимает Gateway. Все
бизнес-маршруты `/api` вызывают Ledger по gRPC. `GET /ping` отвечает прямо
из HTTP-процесса Gateway, без вызова Ledger. Только Ledger подключается
к PostgreSQL и Redis. В локальном стенде gRPC внутри сети Compose без TLS,
порт 50051 не опубликован на хосте.

## Архитектура

```text
proto/ledger/v1/ledger.proto      общий контракт
gateway/
  main.go                       HTTP-сервер и одно соединение с Ledger
  internal/api/                 маршруты, HTTP DTO, таймауты и ошибки
  internal/ledgerclient/        преобразование моделей и вызовы gRPC
  gen/ledger/v1/                protobuf для модуля Gateway
ledger/
  cmd/ledger/                   gRPC-сервер, CLI отчёта и демонстрация
  internal/grpcserver/          gRPC-адаптер над публичным Ledger
  internal/domain/              модели и валидация
  internal/service/             правила бюджета, импорт и отчёты
  internal/repository/pg/       PostgreSQL и транзакционные блокировки
  internal/cache/redis/         JSON-кеш отчёта
  gen/ledger/v1/                protobuf для модуля Ledger
  migrations/                   миграции Goose
```

В `POST /api/transactions` Gateway переводит HTTP DTO в
`CreateTransactionRequest`. Ledger проверяет данные и бюджет под блокировкой
категории в SQL-транзакции. При успехе ID берётся из `RETURNING id` и возвращается
через protobuf. При превышении лимита Ledger отдаёт `FailedPrecondition`,
а Gateway отвечает `409 {"error":"budget exceeded"}`.

## Быстрый запуск через Compose

Установи Docker Engine, Docker Compose v2 с поддержкой `up --wait` и Goose
v3.24.1. Команда установки Goose приведена ниже в локальном запуске.
Выполни из корня:

```bash
cp .env.example .env
docker compose config -q
make migrate-up
make compose-up
docker compose ps
curl -i http://localhost:8080/ping
```

`.env.example` публикует PostgreSQL на порту **5435** хоста. При другом
свободном порте поправь `POSTGRES_HOST_PORT` в `.env`. Makefile читает
простые строки `KEY=value`. `HOST_DATABASE_URL` можно задать отдельно
для Goose на хосте. Без переопределения адрес строится из опубликованного
порта, например `localhost:5435`. Ledger внутри Compose использует
`db:5432`, а Gateway подключается к `ledger:50051`. Порт Gateway — 8080.

`make migrate-up` поднимает только PostgreSQL, ждёт `healthy` и применяет
миграции с хоста. `make compose-up` собирает и поднимает весь стенд.
Ledger проверяет соединение с БД из фабрики и объявляет готовность через
gRPC Health. Compose ждёт готовности Ledger, а Gateway дополнительно
выполняет реальный health RPC с лимитом 10 секунд перед запуском HTTP.
Готовность PostgreSQL показывает доступность сервера. Таблицы создаёт Goose
явным шагом до запуска приложений. Redis в базовом Compose отсутствует,
поэтому Ledger пишет предупреждение и строит отчёты через PostgreSQL.

```bash
make logs          # Gateway, Ledger и PostgreSQL. Ищи Ledger RPC ...: OK
make compose-down  # останавливает стенд, сохраняя том PostgreSQL
```

`make migrate-down` откатывает миграцию и удаляет её таблицы вместе с данными.
Для сборки образов отдельно:

```bash
docker build -f gateway/Dockerfile -t cashapp-gateway:local .
docker build -f ledger/Dockerfile -t cashapp-ledger:local .
```

Образы используют Go 1.24.11 на этапе сборки. Каждый Dockerfile копирует
только свой модуль. В Gateway больше нет `require` и `replace` на Ledger.
Бинарник Ledger без флага запускает демонстрацию, а Compose передаёт `-serve`.

## Генерация protobuf

Установи официальный [protoc 29.3](https://github.com/protocolbuffers/protobuf/releases/tag/v29.3).
Оставь `bin/protoc` и `include/google/protobuf/` в одном дереве распаковки.
Добавь каталог `bin` protoc в PATH и установи плагины:

```bash
go install google.golang.org/protobuf/cmd/protoc-gen-go@v1.36.5
go install google.golang.org/grpc/cmd/protoc-gen-go-grpc@v1.5.1
go_bin="$(go env GOBIN)"
export PATH="${go_bin:-$(go env GOPATH)/bin}:$PATH"
make proto
git diff --exit-code -- gateway/gen ledger/gen
```

`make proto` проверяет версии и дважды читает один `.proto` через корень
`-I proto`. `paths=source_relative` создаёт `gen/ledger/v1` в каждом модуле.
Параметр `Mledger/v1/ledger.proto=...` задаёт Go import path каждого модуля
для **обоих** плагинов. На стороне gRPC имя сервиса одинаково:
`ledger.v1.LedgerService`. Сгенерированные файлы хранятся в Git.
Протокол использует `int64` для целых рублей, а даты — строки `YYYY-MM-DD`.

## Сборка и тесты с хоста

```bash
make build  # bin/gateway и bin/ledger
make test   # go test ./... отдельно в обоих модулях
(cd gateway && go test -race ./...)
(cd ledger && go test -race ./...)
```

Тесты в `gateway/internal/api/grpc_test.go` проходят через настоящий
gRPC-клиент и управляемый сервер в памяти. Это проверяет преобразование
кодов и сводок. Реальное подключение к Ledger видно в его журнале по
`Ledger RPC /ledger.v1.LedgerService/AddTransaction: OK`.

## Локальная разработка без Compose

Вариант для локального запуска с Docker (из корня репозитория). Образ
PostgreSQL создаст базу `cashapp`, а именованный том сохранит её между
перезапусками контейнера:

```bash
docker run -d --name cashapp-postgres -p "127.0.0.1:${POSTGRES_HOST_PORT:-5432}:5432" \
  -e POSTGRES_USER=postgres -e POSTGRES_PASSWORD=postgres \
  -e POSTGRES_DB=cashapp -v cashapp-pg-data:/var/lib/postgresql/data postgres:16
docker run -d --name cashapp-redis -p 127.0.0.1:6379:6379 redis:7
docker exec cashapp-postgres pg_isready -U postgres -d cashapp
docker exec cashapp-redis redis-cli PING
```

Если PostgreSQL уже установлен, создай пустую базу командой
`createdb -h localhost -U postgres cashapp`. Для уже созданных Docker-контейнеров
достаточно `docker start cashapp-postgres cashapp-redis`.

| Переменная | Локальное значение по умолчанию |
| --- | --- |
| `DATABASE_URL` | При заданном значении имеет приоритет над всеми `DB_*` |
| `DB_HOST`, `DB_PORT` | `localhost`, `5432` |
| `DB_USER`, `DB_PASS`, `DB_NAME` | `postgres`, `postgres`, `cashapp` |
| `REDIS_ADDR`, `REDIS_DB` | `localhost:6379`, `0` |
| `REDIS_PASSWORD` | Пустое значение |

Из `DB_*` Ledger строит URL с `sslmode=disable` для локального подключения.
Для другого окружения укажи подходящую строку в `DATABASE_URL`. Не добавляй
реальные пароли в README или Git. Если одна база Redis обслуживает несколько
окружений, используй отдельные `REDIS_DB` или экземпляры для их кешей.

Установи Goose, совместимый с Go 1.22.2, и примени миграцию из корня:

```bash
go install -tags='no_clickhouse no_mssql no_mysql no_sqlite3 no_vertica no_ydb no_turso' github.com/pressly/goose/v3/cmd/goose@v3.24.1
export PATH="$(go env GOPATH)/bin:$PATH"
export DATABASE_URL="postgres://postgres:postgres@localhost:${POSTGRES_HOST_PORT:-5432}/cashapp?sslmode=disable"
goose -dir ./ledger/migrations postgres "$DATABASE_URL" up
```

Команда отката из корня (удаляет обе таблицы **со всеми данными**):

```bash
goose -dir ./ledger/migrations postgres "$DATABASE_URL" down
```

## Запуск процессов на хосте

После миграции открой два терминала из корня репозитория. В первом запусти
`(cd ledger && go run ./cmd/ledger -serve)` с заданным ранее
`DATABASE_URL`. Во втором запусти
`(cd gateway && LEDGER_ADDR=localhost:50051 go run .)`. Другие настройки
Ledger: `LEDGER_PORT` по умолчанию `50051`; `REDIS_ADDR`, `REDIS_DB` и
`REDIS_PASSWORD` задаются только в процессе Ledger. Gateway не использует
настройки БД. Для программы CLI с флагами `-from` и `-to` параметры БД и
Redis нужны в её собственном терминале.

## HTTP API

```bash
base=http://localhost:8080
category="grpc-check-$(date +%s)"
day=2025-09-10

curl -i "$base/ping"
curl -i "$base/api/budgets" -H 'Content-Type: application/json' \
  -d "{\"category\":\"$category\",\"limit\":500}"
curl -i "$base/api/budgets"
curl -i "$base/api/transactions" -H 'Content-Type: application/json' \
  -d "{\"amount\":300,\"category\":\"$category\",\"date\":\"$day\"}"
curl -i "$base/api/transactions"
curl -i "$base/api/transactions/bulk?workers=1" -H 'Content-Type: application/json' \
  -d "[{\"amount\":150,\"category\":\"$category\",\"date\":\"$day\"},
       {\"amount\":51,\"category\":\"$category\",\"date\":\"$day\"}]"
curl -i "$base/api/reports/summary?from=$day&to=$day"
```

Ожидаются `201` для одиночных POST, `200` для GET, пакет со сводкой
`accepted:1, rejected:1` и сумма 450 руб. для новой категории в отчёте.

| Метод и путь | Успешный ответ |
| --- | --- |
| `GET /ping` | `200`, строка `"pong"` |
| `POST /api/budgets` | `201`, сохранённый бюджет. Существующая категория обновляется |
| `GET /api/budgets` | `200`, массив бюджетов по названию категории |
| `POST /api/transactions` | `201`, транзакция с присвоенным ID |
| `GET /api/transactions` | `200`, массив транзакций по убыванию даты и ID |
| `POST /api/transactions/bulk?workers=4` | `200`, сводка пакетного импорта |
| `GET /api/reports/summary?from=YYYY-MM-DD&to=YYYY-MM-DD` | `200`, объект с суммами по категориям |

Пустой список возвращается как `[]`. Сумма и лимит — положительные целые
числа **в рублях**. Значение `450` означает 450 рублей. Дата — календарная
дата в формате `YYYY-MM-DD`. Категории сравниваются с учётом регистра,
`description` можно опустить. Бюджет применяется ко всем транзакциям
категории, независимо от даты.

Ответы имеют заголовок `Content-Type: application/json; charset=utf-8`.
Ошибки возвращаются как объект с полем `error`. Коды ошибок: `400` при
некорректном вводе, `409` при превышении бюджета, `404` для неизвестного
пути, `405` с заголовком `Allow` для неподдерживаемого метода, `500`
при неожиданной ошибке, `504` при истечении дедлайна. Размер JSON-запроса ограничен 1 МиБ.

### Пример на пустой базе

Установи бюджет 500 рублей и проверь список бюджетов:

```bash
curl -i http://localhost:8080/api/budgets \
  -H 'Content-Type: application/json' \
  -d '{"category":"еда","limit":500}'
curl -i http://localhost:8080/api/budgets
```

Добавь транзакцию на 450 рублей и проверь список. POST вернёт `201` и фактический ID PostgreSQL:

```bash
curl -i http://localhost:8080/api/transactions \
  -H 'Content-Type: application/json' \
  -d '{"amount":450,"category":"еда","description":"Обед","date":"2026-12-07"}'
curl -i http://localhost:8080/api/transactions
```

Теперь попробуй добавить ещё 51 рубль. Итог 501 превышает лимит 500,
поэтому POST вернёт `409` с телом `{"error":"budget exceeded"}`.
В следующем GET должна остаться только запись на 450 рублей:

```bash
curl -i http://localhost:8080/api/transactions \
  -H 'Content-Type: application/json' \
  -d '{"amount":51,"category":"еда","date":"2026-12-07"}'
curl -i http://localhost:8080/api/transactions
```

### Пакетный импорт транзакций

`POST /api/transactions/bulk` принимает один JSON-массив. Каждый объект имеет
тот же формат, что у одиночного POST. Суммы в целых рублях, даты в формате
`YYYY-MM-DD`. `workers` задаёт от 1 до 10 воркеров на пакет, по умолчанию 4.
Неверный параметр, синтаксис, форма JSON или тип поля дают `400` до начала
записи. Корректный по форме объект с невалидными полями даёт отказ только для
этого элемента.

Пример на свежей категории. Один воркер выбран для воспроизводимого порядка:

```bash
base=http://localhost:8080
category="bulk-test-$(date +%s)"
curl -i "$base/api/budgets" -H 'Content-Type: application/json' \
  -d "{\"category\":\"$category\",\"limit\":500}"

curl -i "$base/api/transactions/bulk?workers=1" -H 'Content-Type: application/json' \
  -d "[{\"amount\":450,\"category\":\"$category\",\"date\":\"2025-09-10\"},
       {\"amount\":51,\"category\":\"$category\",\"date\":\"2025-09-10\"},
       {\"amount\":0,\"category\":\"$category\",\"date\":\"2025-09-10\"}]"
curl -i "$base/api/transactions"
```

Ответ `200 OK`:

```json
{
  "accepted": 1,
  "rejected": 2,
  "errors": [
    {"index": 1, "error": "budget exceeded"},
    {"index": 2, "error": "сумма транзакции должна быть больше нуля"}
  ]
}
```

Индексы отсчитываются от нуля по исходному массиву. Ошибки сортируются по
индексу, даже если воркеры завершились в другом порядке. При двух или более
воркерах порядок записи не задан: из двух трат по 300 руб. при лимите 500
пройдёт ровно одна. В PostgreSQL обе используют общую блокировку категории.
Даже когда отклонены все элементы, обычный итог пакета — `200`. Для `[]`
сводка содержит нулевые счётчики и `"errors":[]`.

Пакет допускает частичный успех. Каждая запись фиксируется отдельно, а отказ
одного элемента не откатывает другие. Таймаут действует на весь запрос. Если Ledger успевает подтвердить и передать
результаты, ответ `504` включает частичную сводку, например:

```json
{"error":"request timeout","accepted":1,"rejected":0,"errors":[]}
```

Gateway резервирует четверть оставшегося времени RPC, максимум 100 мс.
Ledger завершает обработку раньше транспортного дедлайна и отправляет
сводку с `timed_out: true` в protobuf-ответе. Gateway преобразует её в
HTTP `504`. Если жёсткий дедлайн Gateway истёк до доставки ответа,
счётчики неизвестны, и тело содержит только `{"error":"request timeout"}`.
Гарантированная сверка при разрыве связи потребовала бы ID импорта и
отдельного API его состояния.

Не начатые операции и операции без подтверждённого исхода в счётчики не входят.
Если PostgreSQL мог выполнить COMMIT, но подтверждение потеряно, результат
не считается отклонённым. Без дедлайна такая ошибка даёт нейтральный `500`.
При отключении клиента ответ может не дойти. Перед повтором сверь записи через
`GET /api/transactions`: пакет не идемпотентен, повтор запроса может создать
дубликаты. Для сверки несколько трат с одинаковыми полями можно заранее
различить по полю `description`.

### Проверка сохранения

После сценария с `category="grpc-check-..."` сверяй ID и строки в той же
оболочке, где задана переменная `category`:

```bash
docker compose exec -T db psql -U postgres -d cashapp -v category="$category" <<'SQL'
SELECT category, limit_amount FROM budgets WHERE category = :'category';
SELECT id, amount, description, date FROM expenses WHERE category = :'category' ORDER BY id;
SQL
```

Ожидаются лимит `500.00` и расходы `300.00` и `150.00`. Первая запись
должна иметь ID из одиночного HTTP POST. Выполни
`docker compose restart ledger gateway` и дождись готовности. Повтори оба
GET: данные переживают перезапуск процессов.

## Демонстрация Ledger

Из корня репозитория в отдельном терминале:

```bash
cd ledger
go run ./cmd/ledger
```

Демонстрация без флагов оставлена учебным примером в памяти. Она читает
`ledger/budgets.json` относительно папки запуска и не меняет таблицы Gateway.

### Отчёт Ledger и Redis

Обязательные параметры `from` и `to` — календарные даты в формате
`YYYY-MM-DD`. Обе входят в диапазон. Суммы — целые рубли, пустой период
возвращает `{}`. Например, после записи расходов на 450 и 200 руб. в двух
категориях:

```bash
curl -i 'http://localhost:8080/api/reports/summary?from=2025-09-10&to=2025-09-11'
```

```json
{"еда":450,"транспорт":200}
```

CLI по-прежнему вызывает `GetReportSummary` и печатает массив записей.
Gateway вызывает RPC `GetReportSummary`. Сервер Ledger использует
`GetReportTotals`, который преобразует тот же отчёт в объект.
Оба используют ключ `report:summary:<from>:<to>` и прежний JSON в Redis.

Из корня репозитория после примера HTTP:

```bash
docker exec cashapp-redis redis-cli DEL 'report:summary:2026-12-07:2026-12-07'
(cd ledger && go build -o /tmp/cashapp-report ./cmd/ledger)
/tmp/cashapp-report -from 2026-12-07 -to 2026-12-07
docker exec cashapp-redis redis-cli TTL 'report:summary:2026-12-07:2026-12-07'
/tmp/cashapp-report -from 2026-12-07 -to 2026-12-07
```

Запусти два вызова подряд в пределах 30 секунд. Первый пишет в лог
`cache miss`, второй — `cache hit`. Для проверки сбоя выполни
`docker stop cashapp-redis` и повтори команду отчёта. В логе будет ошибка
кеша, но результат придёт из PostgreSQL. Затем верни Redis командой
`docker start cashapp-redis`. Если задан другой `REDIS_DB`, добавь
`-n номер` в команды `redis-cli`.

JSON кешируется на 30 секунд, поэтому новая трата может появиться в отчёте
с задержкой до истечения TTL. `GET /api/transactions` обращается к PostgreSQL
без этого кеша.

Денежные колонки имеют тип `NUMERIC(14,2)`. API записывает только целые
рубли и отклоняет дробный ввод, а чтение значения с ненулевой дробной частью
из БД возвращает ошибку, чтобы не потерять копейки при преобразовании в `int`.
Максимальная сумма одной записи и лимита — 999 999 999 999 руб.

## Таймауты запросов

Сначала подними Ledger по инструкции выше. Для отдельного процесса Gateway
можно задать `REQUEST_TIMEOUT` в его терминале. Compose читает значение из
`.env`, изменения применяются через `make compose-up`.

Для `/api` таймаут по умолчанию равен `2s`. `REQUEST_TIMEOUT` принимает
положительную длительность Go, например `50ms`. Неверное значение останавливает
запуск Gateway до подключения к Ledger. `/ping` не оборачивается в этот middleware.

Middleware передаёт дочерний контекст обработчику. Контекст не останавливает
игнорирующий его код и сам не отправляет HTTP-ответ. Когда операция вернулась,
обработчик проверяет дедлайн и при доступном соединении отвечает
`504 {"error":"request timeout"}`. Если клиент отключился, отмена идёт вниз
до SQL и Redis, а доставка ответа не гарантируется. Если запись уже успела
зафиксироваться к моменту истечения дедлайна, `504` не означает, что она откатилась.

На промахе Ledger читает категории, запускает по горутине на категорию и
разрешает до четырёх одновременных запросов сумм на весь экземпляр сервиса
при пуле из десяти соединений. Сервис отменяет соседние запросы при ошибке
и ждёт всех через `WaitGroup`. Heartbeat пишет сообщение раз в 400 мс и
останавливается до возврата отчёта.

### Воспроизведение 504 на отдельной тестовой БД

Используй пустую тестовую БД, к которой больше никто не подключён, и отдельный
Redis или его отдельную логическую БД. Примени миграции, запусти Gateway с
обычным таймаутом и создай две транзакции через `POST /api/transactions`:
`еда` на 450 руб. с датой `2025-09-10` и `транспорт` на 200 руб. с датой
`2025-09-11`. Останови Gateway. Выполни через `psql "$DATABASE_URL"`:

```sql
ALTER TABLE expenses RENAME TO expenses_real;
CREATE FUNCTION report_delay(n numeric) RETURNS numeric
LANGUAGE plpgsql STABLE AS $$
BEGIN
    PERFORM pg_sleep(1);
    RETURN n;
END;
$$;
CREATE VIEW expenses AS
SELECT id, report_delay(amount) AS amount, category, description, date
FROM expenses_real;
```

Представление задерживает чтение суммы, а запрос списка категорий остаётся
быстрым. С этой временной схемой выполняй только чтение. В отдельном терминале
из корня запусти `(cd gateway && REQUEST_TIMEOUT=50ms go run .)`. Из второго
терминала выполни:

```bash
docker exec cashapp-redis redis-cli DEL 'report:summary:2025-09-10:2025-09-11'
curl -i 'http://localhost:8080/api/reports/summary?from=2025-09-10&to=2025-09-11'
docker exec cashapp-redis redis-cli EXISTS 'report:summary:2025-09-10:2025-09-11'
```

Если настроен `REDIS_DB`, укажи ту же БД в `redis-cli -n`. Ожидаются
`504`, `EXISTS = 0` и сообщения Ledger `report workers stopped` и
`report heartbeat stopped`. В логах PostgreSQL ищи
`canceling statement due to user request`. После проверки останови Gateway
и восстанови схему в той же тестовой БД:

```sql
DROP VIEW expenses;
ALTER TABLE expenses_real RENAME TO expenses;
DROP FUNCTION report_delay(numeric);
```

Верни нормальный запуск `(cd gateway && REQUEST_TIMEOUT=2s go run .)` и
повтори curl. Ожидается `200`.

## Тесты

Сценарии Ledger находятся в `ledger/ledger_test.go`, проверка точного чтения
сумм — в `ledger/internal/repository/pg/repository_test.go`, а HTTP-тесты —
в `gateway/internal/api/handlers_test.go`. HTTP-тесты используют заглушки клиента и gRPC-сервера.
Чтобы проверить блокировку БД, на свежей базе задай лимит 500 для отдельной
категории и отправь одновременно два POST по 300 руб. Ожидаются один `201`
и один `409`. GET должен вернуть одну запись для этой категории.

Из корня репозитория:

```bash
(cd ledger && go test ./...)
(cd gateway && go test ./...)
(cd ledger && go test -race ./...)
(cd gateway && go test -race ./...)
```

Для `-race` на Linux нужны CGO и C-компилятор.

## Проверки задания 12

На Go 1.22.2 прошли сборка, тесты и проверки с `-race` в обоих модулях.
Повторный `make proto` не изменил сгенерированный код. Отдельно проверена
сборка обоих статических бинарников на Go 1.24.11, как в Dockerfile.
На живой PostgreSQL 16.8, с двумя процессами на хосте, проверены все
маршруты, включая `400`, `409` и `504` с подтверждённой сводкой. В журнале
Ledger видны фактические RPC. Сценарии `500` и жёсткого дедлайна без сводки
проверены через управляемый gRPC-сервер.

`docker compose config -q` прошёл с `.env.example`. Docker Engine в проверочной
среде недоступен через сокет, поэтому сборку Docker-образов, запуск контейнеров
и их healthcheck нужно повторить на хосте по инструкции Compose выше.

## Покрытие тестами

Из корня репозитория запусти команды отдельно для каждого модуля:

```bash
(
  cd ledger
  go test ./... -cover -coverprofile=cover.out
  go tool cover -func=cover.out
  go tool cover -html=cover.out -o cover.html
)
(
  cd gateway
  go test ./... -cover -coverprofile=cover.out
  go tool cover -func=cover.out
  go tool cover -html=cover.out -o cover.html
)
```

Исторический замер шестого задания **до добавления SQL и Redis** из строки
`total` каждого профиля на Go 1.22.2:

| Модуль | Исходное покрытие | После дополнения тестов |
| --- | ---: | ---: |
| Ledger | 66,4% | 68,2% |
| Gateway | 83,5% | 84,6% |

Ledger включает доменный пакет и демонстрационную команду `cmd/ledger`.
Gateway включает пакет запуска сервера и `internal/api`. Стандартный профиль
Gateway не учитывает покрытие импортированного Ledger, хотя обработчики
выполняют его код. Указанные проценты — доли покрытых операторов внутри
соответствующих профилей. Пакеты запуска входят в итог, но их функции
`main` в этих тестах не вызываются.

Открой `ledger/cover.html` или `gateway/cover.html` в браузере и выбери файл
в верхнем списке. `cover.out` и `cover.html` создаются локально и
игнорируются Git.
