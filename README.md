# Spendly

Учебный проект магистратуры МФТИ по Go. Spendly предназначен для учёта личных доходов и расходов, контроля месячных бюджетов и аналитики, в том числе из Google Таблиц.

**Состояние на этапе 1.** Локальный стек запускает пять контейнеров. Gateway обслуживает GET /ping, Auth и Ledger отвечают на стандартный gRPC Health Check. PostgreSQL создаёт две изолированные базы, Redis требует пароль. Регистрация, JWT, транзакции, бюджеты, отчёты, CSV, Google Sheets, прикладные RPC и OpenAPI запланированы.

```mermaid
flowchart LR
    Client["Клиент"] -->|"HTTP 127.0.0.1:8080"| Gateway
    Gateway -. "план · gRPC" .-> Auth
    Gateway -. "план · gRPC" .-> Ledger
    Auth -. "план · SQL" .-> A[("spendly_auth")]
    Ledger -. "план · SQL" .-> L[("spendly_ledger")]
    Ledger -. "план · кеш" .-> Redis
    subgraph PostgreSQL
      A
      L
    end
```

## Стек и окружение

Go 1.27.5, net/http, Chi v5, gRPC-Go, protobuf и log/slog. Для запуска нужны Docker Desktop в режиме Linux containers, BuildKit и Compose с опцией `up --wait`. Стек проверен на Compose 2.40.3 и 5.3.1. PostgreSQL 17 и Redis 7 поставляются контейнерами. На первом запуске нужен доступ к реестру образов и Go-модулям. Локальный Go нужен для нативных проверок. GNU Make необязателен. Для Windows приведены команды PowerShell. Версии модулей закреплены в [go.mod](go.mod).

## Первый запуск в PowerShell

```powershell
Set-Location 'D:\projects\Spendly'
.\scripts\init-env.ps1
docker compose config --quiet
docker compose build
docker compose up -d --wait
docker compose ps
Invoke-RestMethod -Uri 'http://127.0.0.1:8080/ping' -Method Get
.\scripts\check-stack.ps1
```

init-env.ps1 создаёт локальный .env из .env.example и заполняет четыре независимых пароля криптографическим генератором. Повторный запуск сохраняет существующий файл. Для ручной настройки скопируйте .env.example в .env и заполните пустые поля паролей. Значения со знаком $ или пробелами задавайте по правилам dotenv Compose в одинарных кавычках. Оставьте ключи JWT пустыми до этапа 4. При смене GATEWAY_HTTP_PORT передайте новый порт в check-stack.ps1 через -GatewayPort. Список настроек сгруппирован по этапам в [.env.example](.env.example).

При успешном старте все пять сервисов имеют статус healthy. Gateway публикует только 127.0.0.1:8080. Проверка полного HTTP-ответа и обоих внутренних RPC:

```powershell
curl.exe -i http://127.0.0.1:8080/ping
docker compose exec -T auth /auth healthcheck
docker compose exec -T ledger /ledger healthcheck
```

Ожидаются HTTP 200, Content-Type: application/json, X-Request-ID и тело `{"status":"ok"}`. Обе команды gRPC печатают SERVING. check-stack.ps1 также проверяет публикацию портов, полномочия ролей, использование схемы и ответы Redis с аутентификацией и без неё.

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

## Структура

```text
services/
  gateway/      cmd/gateway, internal/{app,config,handler,middleware,router,response,client,dto}, Dockerfile
  auth/         cmd/auth, internal, migrations, Dockerfile
  ledger/       cmd/ledger, internal, migrations, Dockerfile
internal/       общие настройки, сигналы процесса, запуск gRPC
pkg/            logger и grpcutil
deployments/    первичная настройка PostgreSQL и запуск Redis
scripts/        создание .env, команды разработки, проверка работающего стека
api/            место для будущих protobuf и OpenAPI
gen/go/         место для генерируемого Go-кода
tests/          будущие integration и e2e; текущие Go-тесты лежат с кодом
google-sheets/  будущая интеграция Apps Script
examples/       будущие примеры
.github/        место для workflows
```
