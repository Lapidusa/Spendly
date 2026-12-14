# Spendly

Учебный проект магистратуры МФТИ по Go. Spendly предназначен для учёта личных доходов и расходов, контроля месячных бюджетов и аналитики, в том числе из Google Таблиц.

**Этап 4.** Gateway принимает регистрацию и вход через Auth по gRPC, проверяет JWT и возвращает UUID пользователя через `GET /api/auth/me`. Работают `GET /ping` и `GET /ready`. Семь финансовых RPC Ledger пока возвращают `Unimplemented`. Их HTTP-маршруты появятся на следующих этапах.

```mermaid
flowchart LR
    Client["Клиент"] -->|"HTTP 127.0.0.1:8080"| Gateway
    Gateway -->|gRPC| Auth
    Gateway -->|gRPC| Ledger
    Auth -->|pgxpool| A[("spendly_auth")]
    Ledger -->|pgxpool| L[("spendly_ledger")]
    Ledger -. "план · кеш" .-> Redis
    subgraph PostgreSQL
      A
      L
    end
```

## Стек и окружение

Go 1.27.5, net/http, Chi v5, gRPC-Go, protobuf, log/slog, pgx/v5 и Goose v3. Для запуска нужны Docker Desktop в режиме Linux containers, BuildKit и Compose с опцией `up --wait`. Этап 4 проверен с установленным Compose 5.3.1. PostgreSQL 17 и Redis 7 поставляются контейнерами. На первом запуске нужен доступ к реестру образов и Go-модулям. Локальный Go нужен для нативных проверок. GNU Make необязателен. Для Windows приведены команды PowerShell. Версии модулей закреплены в [go.mod](go.mod).

## Первый запуск в PowerShell

```powershell
# Выполните в корне checkout Spendly.
.\scripts\init-env.ps1
docker compose config --quiet
docker compose build
docker compose up -d --wait
docker compose ps -a
Invoke-RestMethod -Uri 'http://127.0.0.1:8080/ping' -Method Get
.\scripts\check-stack.ps1
```

Запустите `scripts/init-env.ps1` и при обновлении с этапа 3. Скрипт использует локальный Go или одноразовый контейнер Go. При первом запуске он создаёт .env из .env.example, четыре случайных пароля и пару RSA 2048 бит. В существующем файле он сохраняет настройки, комментарии и пароли, заполняет пустые поля ключей и проверяет пару. Повторный запуск сохраняет ключи. Если есть только приватный ключ, скрипт восстанавливает публичный. При наличии только публичного, повреждении или несовпадении ключей инициализация завершается ошибкой до записи файла.

Формат обоих значений — Base64 от PEM. JWT_PRIVATE_KEY_BASE64 содержит PKCS#8 и передаётся только Auth, JWT_PUBLIC_KEY_BASE64 содержит PKIX и передаётся только Gateway. Храните локальный .env вне Git. При смене GATEWAY_HTTP_PORT передайте порт в check-stack.ps1 через -GatewayPort. Все параметры собраны в [.env.example](.env.example).

При успешном старте пять постоянных сервисов имеют статус healthy, а auth-migrate и ledger-migrate завершаются с кодом 0. Gateway публикует только 127.0.0.1:8080. Проверка полного HTTP-ответа и обоих внутренних RPC:

```powershell
curl.exe -i http://127.0.0.1:8080/ping
curl.exe -i http://127.0.0.1:8080/ready
docker compose exec -T gateway /gateway check-rpc
docker compose exec -T auth /auth healthcheck
docker compose exec -T ledger /ledger healthcheck
```

`/ping` возвращает HTTP 200 и `{"status":"ok"}`. `/ready` возвращает HTTP 200 и `{"status":"ready"}` при готовности обеих служб либо 503 с кодом `SERVICE_UNAVAILABLE`. Оба ответа содержат `X-Request-ID`. Команда `check-rpc` вызывает Register и Login с пустыми полями и ожидает `InvalidArgument`, а от ListTransactions ожидает `Unimplemented`. Она проверяет структурированные причины ошибок без записи данных. Команды `healthcheck` печатают SERVING. check-stack.ps1 также проверяет публикацию портов, полномочия ролей, использование схемы и ответы Redis с аутентификацией и без неё.

## Регистрация, вход и проверка JWT

В обоих примерах используйте новый адрес для каждого запуска. Регистрация возвращает HTTP 201 с полями `id` и `email`. Вход возвращает 200 с `access_token`, `token_type` и `expires_in`, а также заголовок `Cache-Control: no-store`. Ответ `GET /api/auth/me` содержит только `user_id` из проверенного токена. При успехе он совпадает с `id` регистрации. Для этого запроса Gateway проверяет подпись локально и не загружает профиль из БД.

### PowerShell

```powershell
$base = 'http://127.0.0.1:8080/api/auth'
$email = Read-Host 'Email'
$secret = Read-Host 'Пароль' -AsSecureString
$password = [Net.NetworkCredential]::new('', $secret).Password
$body = [Text.Encoding]::UTF8.GetBytes((@{email=$email; password=$password} | ConvertTo-Json -Compress))
$created = Invoke-RestMethod -Method Post -Uri "$base/register" -ContentType 'application/json' -Body $body
$login = Invoke-RestMethod -Method Post -Uri "$base/login" -ContentType 'application/json' -Body $body
$headers = @{ Authorization = "Bearer $($login.access_token)" }
$me = Invoke-RestMethod -Method Get -Uri "$base/me" -Headers $headers
$created.id -eq $me.user_id
```

### cURL в PowerShell 7

Пример передаёт JSON и заголовок через стандартный ввод. Новый адрес нужен и при запуске после предыдущего примера.

```powershell
$base = 'http://127.0.0.1:8080/api/auth'
$email = Read-Host 'Email'
$secret = Read-Host 'Пароль' -AsSecureString
$password = [Net.NetworkCredential]::new('', $secret).Password
$body = @{email=$email; password=$password} | ConvertTo-Json -Compress
$created = $body | curl.exe -fsS -H 'Content-Type: application/json' --data-binary '@-' "$base/register" | ConvertFrom-Json
$login = $body | curl.exe -fsS -H 'Content-Type: application/json' --data-binary '@-' "$base/login" | ConvertFrom-Json
$me = "Authorization: Bearer $($login.access_token)" | curl.exe -fsS -H '@-' "$base/me" | ConvertFrom-Json
$created.id -eq $me.user_id
```

Ожидаемый результат обоих примеров — `True`. Повторная регистрация того же email вернёт 409. Отсутствующий, неверный или просроченный токен даёт 401 и `WWW-Authenticate: Bearer`.

Сервер принимает один объект JSON до 16 КиБ с полями email и password. Для регистрации требуется 8–72 байта UTF-8 по действующему HTTP-контракту. Пробелы пароля значимы. Auth применяет bcrypt с `BCRYPT_COST` от 10 до 14, по умолчанию 12. При сравнении адресов используются удаление пробелов по краям и приведение к нижнему регистру в PostgreSQL. Неверный пароль и неизвестный адрес дают одинаковый 401 `INVALID_CREDENTIALS`.

Auth подписывает RS256 с `JWT_ISSUER`, `JWT_AUDIENCE` и `JWT_ACCESS_TTL` (по умолчанию 15 минут, 900 секунд). TTL задаётся положительным целым числом секунд в формате Go duration, например `15m`. Gateway проверяет подпись, issuer, audience, обязательные iat, exp и sub, а также nbf при наличии. Допуск расхождения часов равен нулю. UUID берётся из sub. Входящий X-User-ID игнорируется. Проверка JWT в Gateway не удостоверяет личность внутреннего gRPC-клиента. Сеть rpc предназначена для доверенных локальных служб.

## PostgreSQL и миграции

Compose запускает два одноразовых задания Goose. Каждое ожидает готовности PostgreSQL, подключается к своей БД и применяет встроенные SQL-файлы. Соответствующее приложение стартует после успешного задания. Рабочие роли имеют доступ к своим таблицам и используют отдельные пулы. История Goose находится в закрытой схеме spendly_meta каждой базы. Изменения кода и встроенных миграций требуют пересборки образов.

В PowerShell из корня проекта:

```powershell
docker compose build
.\scripts\dev.ps1 migrate-status
.\scripts\dev.ps1 migrate-up
docker compose run --rm ledger-migrate migrate up-to 3
```

Команды одного сервиса — migrate-auth-up и migrate-ledger-up. Для **явного отката на один шаг** предусмотрены migrate-auth-down и migrate-ledger-down. Down удаляет таблицу соответствующей миграции вместе с её данными. Для репетиции используйте изолированный тестовый стенд. Перед откатом базы с ценными данными сохраните резервную копию и остановите потребителей этой схемы. Следующий обычный запуск Compose снова применит Up. Каждое задание сериализует миграции средствами Goose и PostgreSQL.

Параметры пула задаются через DB_MAX_CONNS, DB_MIN_CONNS, DB_MAX_CONN_LIFETIME, DB_MAX_CONN_IDLE_TIME, DB_HEALTH_CHECK_PERIOD и DB_CONNECT_TIMEOUT. Для прежнего .env действуют значения по умолчанию. Параметры соединения с конкретной базой Compose передаёт только её службе. Роль администратора используется одноразовыми заданиями для DDL.

## Логи, перезапуск и остановка

```powershell
docker compose logs --tail=50 gateway auth ledger
docker compose logs -f --tail=100
docker compose restart
docker compose up -d --wait
.\scripts\check-stack.ps1
docker compose down
```

Ctrl+C завершает просмотр логов. Обычная остановка сохраняет тома pgdata и redisdata. При следующем up PostgreSQL открывает прежний кластер. Скрипт deployments/postgres/init выполняется только для пустого каталога данных. Изменять роли, пароли и схемы существующей БД следует явным SQL или миграцией с согласованным обновлением .env. Вызов config без --quiet может показать секреты.

## Разработка и тесты

```powershell
go version
go mod tidy
go mod verify
go fmt ./...
go vet ./...
go build ./...
go test ./...
go test '-coverprofile=cover.out' ./...
go tool cover '-func=cover.out'
go tool cover '-html=cover.out' '-o=coverage.html'
.\scripts\dev.ps1 test-race
```

При наличии CGO и подходящего C-компилятора команда race запускается локально. Для Windows без компилятора скрипт запускает go test -race в одноразовом Linux-контейнере с версией Go из go.mod. Файлы покрытия генерируются локально и исключены из Git.

| Действие | GNU Make | PowerShell без Make |
|---|---|---|
| Список команд | make help | .\scripts\dev.ps1 help |
| Сборка и запуск | make build, make up | docker compose build, затем docker compose up -d --wait |
| Остановка и перезапуск | make down, make restart | .\scripts\dev.ps1 down или restart |
| Состояние и логи | make ps, make logs | .\scripts\dev.ps1 ps или logs |
| Тесты, race, покрытие | make test, make test-race, make cover | .\scripts\dev.ps1 test, test-race или cover |
| Анализ, форматирование, модули | make lint, make vet, make fmt, make tidy | .\scripts\dev.ps1 lint, vet, fmt или tidy |

lint выполняет go vet. В командах со скриптом выбирайте одну задачу за вызов.

### Контракты gRPC

Исходники находятся в `api/proto/{auth,ledger}/v1`, сгенерированный Go-код — в `gen/go`. Docker собирает приложения с готовыми bindings. Для изменения контракта выполните из корня проекта следующее.

```powershell
.\scripts\dev.ps1 proto
.\scripts\dev.ps1 proto-lint
.\scripts\dev.ps1 proto-check
```

Одноимённые цели доступны в Make. Одноразовый образ использует Buf 1.76.0, protoc-gen-go 1.36.12 и protoc-gen-go-grpc 1.6.2. Проверка сравнивает набор файлов и их содержимое с новой генерацией. В v1 добавляйте совместимые поля, при удалении резервируйте имена и номера. Несовместимое изменение требует новой версии пакета.

В локальной сети Compose Gateway подключается к Auth и Ledger по plaintext gRPC. Имена и порты берутся из `AUTH_GRPC_ADDR` и `LEDGER_GRPC_ADDR`. Обычные вызовы ограничены `GRPC_REQUEST_TIMEOUT`, CSV-потоки — `GRPC_STREAM_TIMEOUT`. Оба сервиса проверяют БД с интервалом `GRPC_HEALTH_INTERVAL` и таймаутом `GRPC_HEALTH_TIMEOUT`. Вне доверенной сети потребуются TLS и аутентификация межсервисного клиента.

### Интеграционные тесты на PostgreSQL 17

```powershell
.\scripts\dev.ps1 test-integration
.\scripts\dev.ps1 test-integration-race
```

Аналоги в Make — `make test-integration` и `make test-integration-race`. Для миграций доступны одноимённые цели Make. Тестовый сценарий через Go и Docker создаёт отдельный Compose-проект со случайным именем, собственными паролями и томом. Проверяет Up/Down/Up, репозитории и границы пользователей, повторяет конкурентные тесты, записывает синтетический набор, проверяет все девять RPC на собранных бинарниках, проходит регистрацию, конкурентный повтор, вход и /me для двух пользователей, проверяет прежний JWT после перезапуска Auth и Gateway, останавливает по очереди тестовые Auth, Ledger и PostgreSQL, дожидается восстановления readiness и сравнивает полные строки после запуска базы. В конце очищает ресурсы своего запуска. Основное окружение может продолжать работу.

## Структура

```text
services/
  gateway/      cmd/gateway, internal/{app,config,handler,middleware,router,response,client,dto}, Dockerfile
  auth/         cmd/auth, internal, migrations, Dockerfile
  ledger/       cmd/ledger, internal, migrations, Dockerfile
internal/       настройки пулов, Goose, управление транзакциями и жизненный цикл процессов
pkg/            logger и grpcutil
deployments/    первичная настройка PostgreSQL и запуск Redis
scripts/        создание .env, команды разработки, проверка работающего стека
api/proto/      контракты auth/v1 и ledger/v1, настройки Buf
gen/go/         готовые сообщения protobuf и gRPC bindings
tools/proto/    зафиксированный генератор и проверка воспроизводимости
tools/initenv/  подготовка локального .env и проверка пары ключей
tests/          интеграционный стенд, миграции и проверка рестарта; тесты репозиториев лежат рядом с кодом
google-sheets/  будущая интеграция Apps Script
examples/       будущие примеры
.github/        место для workflows
```
