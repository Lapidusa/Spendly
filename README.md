# Spendly — система аналитики личных трат

Автор — Диана Николаева

Единый проект магистратуры МФТИ по дисциплинам **«Программирование на Go»** и **«Нереляционные базы данных»**.

**[Проверка Redis за несколько минут](docs/redis-exam.md)** · четыре критерия, команды запуска и ожидаемые результаты

На запущенном стенде выполните `.\scripts\demo-redis.ps1` в PowerShell 7. Скрипт создаёт нового учебного пользователя, один бюджет и один расход. В таблице видны значения из HTTP, события Redis в Ledger и обращения к PostgreSQL.

**Этап 8.2.** Gateway принимает регистрацию и вход через Auth, локально проверяет JWT и вызывает Ledger по gRPC. Через HTTP можно устанавливать месячные лимиты, создавать расходы и доходы, запрашивать бюджеты и страницы операций. Работают `GET /ping`, `GET /ready` и `GET /api/auth/me`. Защищённый `GET /api/reports/summary` возвращает сводку за период. Ledger кеширует в Redis сводки за период и списки бюджетов за месяц. Через потоковые RPC Ledger доступны загрузка CSV с проверкой каждой записи и выгрузка операций за период.

```mermaid
flowchart LR
    Client["Клиент"] -->|"HTTP 127.0.0.1:8080"| Gateway
    Gateway -->|gRPC| Auth
    Gateway -->|gRPC| Ledger
    Auth -->|pgxpool| A[("spendly_auth")]
    Ledger -->|pgxpool| L[("spendly_ledger")]
    Ledger -->|"Cache Aside"| Redis
    subgraph PostgreSQL
      A
      L
    end
```

## Стек и окружение

Go 1.27.5, net/http, Chi v5, gRPC-Go, protobuf, log/slog, pgx/v5, go-redis/v9 и Goose v3. Для запуска нужны Docker Desktop в режиме Linux containers, BuildKit и Compose с опцией `up --wait`. Демонстрация Redis проверена в PowerShell 7.6.9 с Compose 5.3.1. PostgreSQL 17 и Redis 7 поставляются контейнерами. На первом запуске нужен доступ к реестру образов и Go-модулям. Локальный Go нужен для нативных проверок. GNU Make необязателен. Для Windows приведены команды PowerShell. Версии модулей закреплены в [go.mod](go.mod).

## Первый запуск в PowerShell

```powershell
# Выполните в корне checkout Spendly.
.\scripts\init-env.ps1
docker compose config --quiet
docker compose up -d --build --wait
docker compose ps -a
.\scripts\check-stack.ps1
# Демонстрация Redis создаёт учебные записи в текущем проекте.
.\scripts\demo-redis.ps1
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

`/ping` возвращает HTTP 200 и `{"status":"ok"}`. `/ready` возвращает HTTP 200 и `{"status":"ready"}` при готовности обеих служб либо 503 с кодом `SERVICE_UNAVAILABLE`. Оба ответа содержат `X-Request-ID`. Команда `check-rpc` вызывает Register и Login с пустыми полями и ожидает `InvalidArgument`, проверяет `Unauthenticated` без владельца на семи методах Ledger, включая оба потока CSV. Она проверяет структурированные причины ошибок без записи данных. Команды `healthcheck` печатают SERVING. check-stack.ps1 также проверяет публикацию портов, полномочия ролей, использование схемы и ответы Redis с аутентификацией и без неё.

## Регистрация, вход и проверка JWT

В обоих примерах используйте новый адрес для каждого запуска. Регистрация возвращает HTTP 201 с полями `id` и `email`. Вход возвращает 200 с `access_token`, `token_type` и `expires_in`, а также заголовок `Cache-Control: no-store`. Метод `GET /api/auth/me` не принимает параметры запроса и тело. Его ответ содержит только `user_id` из проверенного токена. При успехе он совпадает с `id` регистрации. Для этого запроса Gateway проверяет подпись локально и не загружает профиль из БД.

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

Сервер принимает один объект JSON до 16 КиБ с полями email и password. Для регистрации требуется 8–72 байта UTF-8 по действующему HTTP-контракту. Пробелы пароля значимы. Auth применяет bcrypt с `BCRYPT_COST` от 10 до 14, по умолчанию 12. При сравнении адресов используются удаление пробелов по краям и приведение к нижнему регистру в PostgreSQL. При регистрации email после удаления внешних пробелов должен занимать до 254 байт UTF-8 и до, и после приведения к нижнему регистру. Для входа допускаются адреса до 254 символов, чтобы ранее сохранённые Unicode-адреса оставались доступны. Неверный пароль и неизвестный адрес дают одинаковый 401 `INVALID_CREDENTIALS`.

Auth подписывает RS256 с `JWT_ISSUER`, `JWT_AUDIENCE` и `JWT_ACCESS_TTL` (по умолчанию 15 минут, 900 секунд). TTL задаётся положительным целым числом секунд в формате Go duration, например `15m`. Gateway проверяет подпись, issuer, audience, обязательные iat, exp и sub, а также nbf при наличии. Допуск расхождения часов равен нулю. UUID берётся из sub. Входящий X-User-ID игнорируется. Проверка JWT в Gateway не удостоверяет личность внутреннего gRPC-клиента. Сеть rpc предназначена для доверенных локальных служб.

## Месячный бюджет и операции

Пройдите один из примеров входа выше с новым пользователем, затем в том же окне выполните общую подготовку и **один** вариант запросов ниже. Нужен PowerShell 7.3 или новее. Используйте тестовый стенд, примеры меняют данные. Лимит в 1000 ₽ равен 100000 копеек. После покупок на 700 и 300 ₽ свободных денег в категории не останется.

| Метод | Параметры | Ответ |
|---|---|---|
| POST `/api/budgets` | `category_name`, `month` (YYYY-MM), `limit_minor` | 201 при создании, 200 при обновлении. UUID и `created_at` сохраняются. Повтор того же лимита не меняет запись и версию |
| GET `/api/budgets` | Обязательный `month` | 200 и `items` |
| POST `/api/transactions` | `category_name`, `kind`, `occurred_on` (YYYY-MM-DD), `amount_minor`, опционально строка `description` до 1000 символов | 201 и `replayed: false`, при повторе 200 с прежним UUID и `replayed: true` |
| GET `/api/transactions` | Опционально `from`, `to` включительно, `category_id`, `limit` (1–100, по умолчанию 50), `cursor` | 200 и `items` по убыванию даты и UUID. Передайте `next_cursor` как `cursor` с теми же фильтрами. В конце `next_cursor` равен `null` |

Для POST нужен один объект JSON до 16 КиБ. Повторяющиеся поля, некорректный UTF-8 и непарные суррогаты в Unicode-последовательностях дают 400. Суммы задаются положительными целыми числами int64. Только `expense` расходует месячный лимит. `income` не меняет остаток. Дата операции определяет месяц. Без лимита расход разрешён. Первый лимит и последующее снижение ниже суммы расходов дают 409 `LIMIT_BELOW_SPENT`. Пустые списки содержат `items: []`. Все четыре метода требуют Bearer JWT, владелец определяется по `sub`.

Для `GET /api/budgets` Gateway собирает весь месяц за один HTTP-запрос. Внутренние вызовы ListBudgets используют страницы до 1000 записей и общий срок `GRPC_REQUEST_TIMEOUT`. Если между страницами изменилась версия финансовых данных владельца, Gateway вернёт 409 `CONFLICT`. Повторите GET, чтобы получить согласованный список.

Заголовок `Idempotency-Key` для покупки необязателен. Передайте один ненулевой UUID в канонической записи с маленькими буквами. После потери ответа используйте тот же ключ. У одного владельца сравниваются вид, сумма, день, категория и описание. В названии категории убираются крайние пробелы, группы пробельных символов заменяются одним пробелом, применяется NFC и сравнение без учёта регистра. Длина очищенного имени от 1 до 100 символов. Сохраняется первое написание. Описание сравнивается точно, отсутствие отличается от пустой строки. Изменение данных с тем же ключом даёт 409 `IDEMPOTENCY_CONFLICT`. Без ключа каждая отправка создаёт новую операцию, если хватает лимита.

### Подготовка после входа

```powershell
$api = 'http://127.0.0.1:8080/api'
$token = $login.access_token
$k1 = [guid]::NewGuid().ToString()
$k2 = [guid]::NewGuid().ToString()
$k3 = [guid]::NewGuid().ToString()
$budget = '{"category_name":"Продукты","month":"2026-12","limit_minor":100000}'
$first = '{"category_name":"Продукты","kind":"expense","amount_minor":70000,"occurred_on":"2026-12-10"}'
$second = $first.Replace('70000','30000')
$extra = $first.Replace('70000','1')
$period = 'transactions?from=2026-12-01&to=2026-12-31'
```

### Запросы через PowerShell

```powershell
$auth = @{Authorization="Bearer $token"}
function Invoke-SpendlyPost($path, $json, $key) {
    $headers = $auth.Clone()
    if ($key) { $headers['Idempotency-Key'] = $key }
    $params = @{
        Method = 'Post'
        Uri = "$api/$path"
        Headers = $headers
        Body = [Text.Encoding]::UTF8.GetBytes($json)
        ContentType = 'application/json'
    }
    $result = Invoke-RestMethod @params -SkipHttpErrorCheck -StatusCodeVariable code
    Write-Host "HTTP $code"
    $result
}
Invoke-SpendlyPost budgets $budget
$t1 = Invoke-SpendlyPost transactions $first $k1
Invoke-SpendlyPost transactions $second $k2
$again = Invoke-SpendlyPost transactions $first $k1
$again.replayed -and ($again.id -eq $t1.id)
Invoke-SpendlyPost transactions $extra $k1
$denied = Invoke-SpendlyPost transactions $extra $k3
$denied.error.code
$denied.error.details
Invoke-SpendlyPost budgets ($budget.Replace('100000','99999'))
Invoke-RestMethod -Headers $auth -Uri "$api/budgets?month=2026-12"
Invoke-RestMethod -Headers $auth -Uri "$api/$period"
Invoke-SpendlyPost budgets ($budget.Replace('100000','120000'))
Invoke-SpendlyPost transactions ($extra.Replace('2026-12-10','2027-01-01'))
```

### Запросы через cURL в PowerShell

Выполните подготовку после входа для отдельного пользователя. JWT и ключи передаются через стандартный ввод. Для примеров с 409 cURL выводит тело ошибки и HTTP-код.

```powershell
$bearer = "Authorization: Bearer $token"
function Invoke-SpendlyCurl($path, $json, $key) {
    $headers = @($bearer)
    if ($key) { $headers += "Idempotency-Key: $key" }
    $headers | curl.exe -sS -H '@-' -H 'Content-Type: application/json' --data-binary $json -w "HTTP %{http_code}\n" "$api/$path"
}
Invoke-SpendlyCurl budgets $budget
Invoke-SpendlyCurl transactions $first $k1
Invoke-SpendlyCurl transactions $second $k2
Invoke-SpendlyCurl transactions $first $k1
Invoke-SpendlyCurl transactions $extra $k1
Invoke-SpendlyCurl transactions $extra $k3
Invoke-SpendlyCurl budgets ($budget.Replace('100000','99999'))
$bearer | curl.exe -fsS -H '@-' "$api/budgets?month=2026-12"
$bearer | curl.exe -fsS -H '@-' "$api/$period"
Invoke-SpendlyCurl budgets ($budget.Replace('100000','120000'))
Invoke-SpendlyCurl transactions ($extra.Replace('2026-12-10','2027-01-01'))
```

После трёх ответов 201 повтор K1 даёт 200. Затем идут три ответа 409 с кодами `IDEMPOTENCY_CONFLICT`, `BUDGET_EXCEEDED` и `LIMIT_BELOW_SPENT`. В декабре остаются один бюджет и две операции на 100000. Повышение лимита возвращает 200, январский расход без лимита получает 201.

```json
{"error":{"code":"BUDGET_EXCEEDED","message":"Превышен лимит бюджета","details":{"limit_minor":100000,"spent_minor":100000,"remaining_minor":0,"requested_minor":1},"request_id":"9a74f91c-e594-4d37-bc15-e42e674a8854"}}
```

## Импорт и экспорт CSV

### Демонстрация в PowerShell 7 и curl.exe

Выполните из корня проекта на запущенном локальном стенде. Каждый запуск создаёт нового демонстрационного пользователя и бюджет. [Контрольный файл](examples/transactions.csv) содержит девять записей, включая повторы и ошибки. [Короткий пример](examples/transactions-small.csv) показывает формат без описаний и ключей. PowerShell отправляет файл через `-InFile`, cURL повторяет исходные байты через `--data-binary`. Токен передаётся cURL через стандартный ввод.

```powershell
$api = 'http://127.0.0.1:8080/api'
$credentials = @{
    email = "csv-$([guid]::NewGuid())@example.test"
    password = "Demo!9$([guid]::NewGuid().ToString('N'))"
} | ConvertTo-Json -Compress
$post = @{ Method='Post'; ContentType='application/json'; Body=$credentials }
$null = Invoke-RestMethod @post -Uri "$api/auth/register"
$login = Invoke-RestMethod @post -Uri "$api/auth/login"
$headers = @{ Authorization = "Bearer $($login.access_token)" }

$budget = '{"category_name":"Продукты","month":"2026-12","limit_minor":100000}'
$null = Invoke-RestMethod -Method Post -Uri "$api/budgets" -Headers $headers -ContentType 'application/json' -Body ([Text.Encoding]::UTF8.GetBytes($budget))
$period = 'from=2026-12-01&to=2026-12-31'
$summary = "$api/reports/summary?$period"
$null = Invoke-RestMethod -Uri $summary -Headers $headers
$null = Invoke-RestMethod -Uri $summary -Headers $headers

$file = (Resolve-Path .\examples\transactions.csv).Path
$upload = "$api/transactions/import"
$first = Invoke-RestMethod -Uri $upload -Method Post -Headers $headers -ContentType 'text/csv; charset=utf-8' -InFile $file
$first.errors | Format-Table row,code,message
$report = Invoke-RestMethod -Uri $summary -Headers $headers
$report | Format-List income_minor,expense_minor,balance_minor
$report.budget | Format-List budget_minor,remaining_minor,budget_usage_basis_points
$null = Invoke-RestMethod -Uri $summary -Headers $headers

$raw = "Authorization: $($headers.Authorization)" |
    curl.exe -fsS -H '@-' -H 'Content-Type: text/csv; charset=utf-8' --data-binary "@$file" "$upload"
if ($LASTEXITCODE) { throw 'CSV upload failed' }
$repeat = $raw | ConvertFrom-Json
$first,$repeat | Format-Table processed,imported,replayed,rejected,errors_truncated
$null = Invoke-RestMethod -Uri $summary -Headers $headers

$out = Join-Path $env:TEMP "transactions-$([guid]::NewGuid()).csv"
"Authorization: $($headers.Authorization)" |
    curl.exe -fsS -H '@-' --output "$out" "$api/transactions/export.csv?$period"
if ($LASTEXITCODE) { throw 'CSV download failed' }
$rows = @(Import-Csv -Encoding utf8 -LiteralPath $out)
$rows | Format-Table
$rows.Count
```

| Загрузка | processed | imported | replayed | rejected | errors_truncated |
| --- | ---: | ---: | ---: | ---: | --- |
| Первая | 9 | 4 | 1 | 4 | false |
| Повтор | 9 | 0 | 5 | 4 | false |

В строке 3 ожидается BUDGET_EXCEEDED, в строке 7 IDEMPOTENCY_CONFLICT, в строках 8 и 9 VALIDATION_ERROR из-за суммы и даты. Первая покупка на 70000 проходит, следующая на 40000 превышает лимит. Доход 50000 не пополняет бюджет. Покупка на 30000 исчерпывает его точно.

Декабрьский отчёт покажет доход 50000, расходы 101250 и баланс −51250 копеек. У продуктов остаток 0 и использование 10000 б.п., у кафе бюджет отсутствует. До и после первого импорта два чтения дают MISS → HIT. После повтора сохраняется HIT при действующем TTL. Выгрузка содержит четыре записи. Запрос за 2–3 декабря даёт только доход 50000.

### POST /api/transactions/import

Передайте исходные байты UTF-8 в теле POST с `Content-Type: text/csv` или `text/csv; charset=utf-8`. JWT обязателен. Параметры query, заголовок Idempotency-Key для всего файла, сжатие тела и multipart не поддерживаются. Для проверяемого повтора добавьте ключ в каждую строку.

| Колонка | Правила |
| --- | --- |
| `kind` | Обязательно `expense` или `income` |
| `amount_minor` | Обязательное целое число копеек от 1 до 9223372036854775807 без знака и дробной части |
| `category_name` | Обязательная категория, нормализация и предел 100 символов как у одиночной операции |
| `occurred_on` | Обязательная дата операции YYYY-MM-DD от 0001-01-02 до 9999-12-31 |
| `description` | Необязательная колонка, до 1000 символов. Отсутствие колонки даёт null, пустая ячейка даёт пустую строку. Различие учитывается при повторе |
| `idempotency_key` | Необязательный ненулевой UUID в каноническом нижнем регистре. Пустая ячейка означает операцию без ключа |

Первая физическая строка — заголовок. Порядок колонок свободный, имена точные, повторы и лишние поля запрещены. Разделитель — запятая. Допускаются BOM в начале, LF, CRLF и последняя запись без перевода строки. Значения с запятыми и переносами заключайте в двойные кавычки. Внутреннюю двойную кавычку удваивайте. Пустые строки между записями пропускаются. Для многострочной записи `row` указывает физическую строку её начала. CRLF внутри поля преобразуется в LF.

Пустой файл, неверный UTF-8, неверный заголовок или синтаксическая ошибка кавычек отклоняют весь файл до первой записи. Только заголовок даёт 200 и нулевые счётчики. Ошибки числа полей, даты, суммы, категории, ключа или бизнес-правил отклоняют отдельную запись. В ответе 200 выполняется `processed = imported + replayed + rejected`. Счётчик imported включает только новые фиксации. Возвращаются первые 100 ошибок по порядку, при большем количестве `errors_truncated` равно true. Счётчики остаются полными.

Один читатель проверяет структуру до конца файла. При повторном проходе работники параллельно готовят записи. В работе одновременно до `2 × CSV_WORKERS` записей на файл, включая готовые результаты в ожидании очереди. Один писатель фиксирует каждую операцию в собственной транзакции по порядку файла через общую с POST логику. У независимых запросов общего порядка нет. Каждая новая операция меняет версию отчёта. Повторы с тем же владельцем, ключом и нормализованными данными возвращают replayed. С тем же ключом и другими данными возникает IDEMPOTENCY_CONFLICT.

При потере связи или ошибке БД во время применения ранее зафиксированные операции остаются. Результат последнего COMMIT может быть неизвестен клиенту. Повторите исходный файл с прежними ключами и теми же данными. Ранее отклонённая строка может пройти, если условия изменились. Без ключей повтор способен создать дубли.

### GET /api/transactions/export.csv

JWT обязателен. Укажите по желанию `from` и/или `to` в формате даты операции. Обе границы включены. Без дат возвращаются все операции владельца. Тело, повторы параметров и другие фильтры запрещены. Порядок совпадает со списком операций, по убыванию даты и UUID. Один SQL-запрос читает согласованный снимок последовательно. Предел страницы на экспорт не распространяется.

Ответ — UTF-8 `text/csv; charset=utf-8`, `Content-Disposition: attachment; filename="transactions.csv"`, `Cache-Control: no-store`. Заголовок `kind,amount_minor,occurred_on,category_name,description` присутствует даже при пустом результате. UUID владельца, служебные поля и ключи повторов в файл не попадают. Пустое и отсутствующее описание в выгрузке совпадают. При обратном импорте обе формы станут пустой строкой. Повторная загрузка экспорта без добавленных ключей создаёт новые операции.

Для табличных редакторов Ledger добавляет апостроф перед текстом, если после начальных пробельных, управляющих или форматирующих символов видит `=`, `+`, `-`, `@` или апостроф. Исходный текст в PostgreSQL сохраняется. При обратном импорте защитный апостроф остаётся частью текста и может повлиять на категорию или длину поля. Для просмотра задавайте текстовый тип колонок. После ошибки уже начатой загрузки Gateway разрывает HTTP-поток. Проверяйте код завершения скачивания и отбрасывайте неполный файл.

### Ограничения CSV и ошибки

- `CSV_MAX_FILE_SIZE` — 5242880 байт по умолчанию, допустимо 1–16777216. Gateway и Ledger считают фактические байты независимо. Gateway отправляет metadata и блоки до 64 КиБ, Ledger хранит ограниченный буфер одного файла в памяти до получения EOF. Указанный размер в metadata служит подсказкой.
- `CSV_MAX_ROWS` — 10000 логических записей данных по умолчанию, допустимо 1–100000. `CSV_WORKERS` — 4 по умолчанию, допустимо 1–32. Обе настройки применяются в Ledger. Эти лимиты относятся к импорту.
- `GRPC_STREAM_TIMEOUT` по умолчанию 2 минуты. Для CSV Gateway задаёт отдельные сроки чтения и записи HTTP, оставляя 5 секунд на передачу ошибки. Обычные unary RPC сохраняют срок 3 секунды. На одно сообщение CSV действует предел 1 МиБ.
- Ошибки запроса сохраняют JSON с `error.code`, `message`, `details` и `request_id`. Некорректный формат или период дают 400, отсутствие действующего JWT — 401, превышение лимита байтов или строк — 413 FILE_TOO_LARGE, неверный Content-Type — 415. При недоступной службе или перегрузке возможен 503, при истечении времени — 504. Это относится и к экспорту до передачи первого блока.

## Сводный отчёт по расходам и бюджетам

`GET /api/reports/summary` читает данные владельца из проверенного JWT. Передайте ровно по одному `from` и `to` в формате YYYY-MM-DD. Обе границы входят в период. Можно указать один день или весь диапазон от 0001-01-01 до 9999-12-31. День 0001-01-01 допустим как явно заданная граница отчёта. Для записи операции нулевая дата по-прежнему недопустима. Тело запроса, дополнительные параметры и обратный диапазон запрещены.

### Запрос через PowerShell

Сначала выполните вход из раздела «Регистрация, вход и проверка JWT». Оба примера используют переменную `$login` с результатом входа. На пустом счёте суммы равны нулю, `budget` равен `null`, массивы пусты.

```powershell
$url = 'http://127.0.0.1:8080/api/reports/summary?from=2026-12-15&to=2027-01-10'
$headers = @{ Authorization = "Bearer $($login.access_token)" }
$report = Invoke-RestMethod -Method Get -Uri $url -Headers $headers
$report | ConvertTo-Json -Depth 10
```

### Запрос через cURL в PowerShell 7

```powershell
$url = 'http://127.0.0.1:8080/api/reports/summary?from=2026-12-15&to=2027-01-10'
"Authorization: Bearer $($login.access_token)" | curl.exe -fsS -H '@-' "$url"
```

### Как читать отчёт

- Деньги указаны в целых копейках. `income_minor` — доходы, `expense_minor` — расходы периода, `balance_minor` — доходы минус расходы. В строках категорий и месяцев `spent_minor` содержит все расходы, включая расходы без лимита.
- Сначала Ledger объединяет расходы и лимит каждой категории за каждый календарный месяц. В `budget_minor` каждый лимит попадает один раз. В `remaining_minor` из лимитов вычитаются только расходы тех пар, где лимит установлен. Доход не восстанавливает бюджет. `budget: null` означает отсутствие лимита. У исчерпанного бюджета есть объект с `remaining_minor: 0`.
- **Неполный месяц.** Даже один день пересечения даёт полный месячный лимит. Из него вычитаются расходы только за выбранные даты. Поэтому остаток отчёта может отличаться от суммы, которую система разрешит потратить до конца месяца. Например, с 15 декабря по 10 января у «Продуктов» остаток 40 000 копеек. За весь декабрь расход составил 70 000, остаток — 30 000. Покупка за 14 декабря в первый интервал не вошла, а в январе лимита на продукты нет.
- `budget_usage_basis_points` — покрытые расходы, делённые на сумму лимитов, а `expense_share_basis_points` — все расходы категории, делённые на все расходы периода. Обе величины умножаются на 10 000 с отбрасыванием дробной части. 10 000 означает 100 %, 3 750 означает 37,50 %. При нулевых расходах доли категорий равны нулю. Из-за усечения сумма долей иногда меньше 10 000.
- `categories` включает категории с расходами или бюджетом, в том числе с неиспользованным лимитом. Категории только с доходами входят в общие и месячные итоги. Порядок категорий — по убыванию расходов, затем по каноническому имени и UUID. `months` показывает по возрастанию только месяцы с операциями или бюджетом, как во всём отчёте, так и внутри категории.

### Пример ответа HTTP 200

Пример получен в изолированном тесте. Из 125 000 копеек расходов только 75 000 относятся к категориям и месяцам с лимитом. При лимитах на 200 000 использование равно 37,50 %. Сценарий `TestSummaryFlow` в `tests/integration/summary_test.go` воспроизводит эти суммы через защищённые методы.

<details>
<summary>Полный JSON за 15 декабря 2026 года — 10 января 2027 года</summary>

```json
{
  "from": "2026-12-15",
  "to": "2027-01-10",
  "income_minor": 230000,
  "expense_minor": 125000,
  "balance_minor": 105000,
  "budget": {"budget_minor":200000,"remaining_minor":125000,"budget_usage_basis_points":3750},
  "categories": [
    {
      "category_id": "0061a480-290f-4168-b388-6f796ae3ac16",
      "category_name": "Продукты",
      "income_minor": 0,
      "spent_minor": 100000,
      "expense_share_basis_points": 8000,
      "budget": {"budget_minor":100000,"remaining_minor":40000,"budget_usage_basis_points":6000},
      "months": [
        {"month":"2026-12","income_minor":0,"spent_minor":60000,"balance_minor":-60000,"budget":{"budget_minor":100000,"remaining_minor":40000,"budget_usage_basis_points":6000}},
        {"month":"2027-01","income_minor":0,"spent_minor":40000,"balance_minor":-40000,"budget":null}
      ]
    },
    {
      "category_id": "005b86c5-7150-43f5-94d2-35ad1d7a1aee",
      "category_name": "Транспорт",
      "income_minor": 0,
      "spent_minor": 15000,
      "expense_share_basis_points": 1200,
      "budget": {"budget_minor":80000,"remaining_minor":65000,"budget_usage_basis_points":1875},
      "months": [
        {"month":"2026-12","income_minor":0,"spent_minor":0,"balance_minor":0,"budget":{"budget_minor":50000,"remaining_minor":50000,"budget_usage_basis_points":0}},
        {"month":"2027-01","income_minor":0,"spent_minor":15000,"balance_minor":-15000,"budget":{"budget_minor":30000,"remaining_minor":15000,"budget_usage_basis_points":5000}}
      ]
    },
    {
      "category_id": "08f007f1-a91f-453e-b00d-367c05cc78b1",
      "category_name": "Кафе",
      "income_minor": 0,
      "spent_minor": 10000,
      "expense_share_basis_points": 800,
      "budget": null,
      "months": [
        {"month":"2026-12","income_minor":0,"spent_minor":10000,"balance_minor":-10000,"budget":null}
      ]
    },
    {
      "category_id": "ff42154a-c50d-413e-b6a6-03a7f3217351",
      "category_name": "Книги",
      "income_minor": 0,
      "spent_minor": 0,
      "expense_share_basis_points": 0,
      "budget": {"budget_minor":20000,"remaining_minor":20000,"budget_usage_basis_points":0},
      "months": [
        {"month":"2027-01","income_minor":0,"spent_minor":0,"balance_minor":0,"budget":{"budget_minor":20000,"remaining_minor":20000,"budget_usage_basis_points":0}}
      ]
    }
  ],
  "months": [
    {"month":"2026-12","income_minor":30000,"spent_minor":70000,"balance_minor":-40000,"budget":{"budget_minor":150000,"remaining_minor":90000,"budget_usage_basis_points":4000}},
    {"month":"2027-01","income_minor":200000,"spent_minor":55000,"balance_minor":145000,"budget":{"budget_minor":50000,"remaining_minor":35000,"budget_usage_basis_points":3000}}
  ]
}
```

</details>

### Ошибки и ограничения

Ответы с ошибками сохраняют конверт `error` и `request_id`. Неверный диапазон или параметры дают 400 `VALIDATION_ERROR`, выход за int64 — 400 `OUT_OF_RANGE`. Без действующего токена возвращается 401, при неподдерживаемом методе — 405, при внутренней ошибке — 500. Временная недоступность службы даёт 503, истечение срока вызова — 504.

При полном расчёте Ledger.GetSummary получает агрегаты и версию владельца одним SQL-запросом. Версия остаётся внутри Ledger. Только для этого вызова Gateway запрашивает gzip и допускает до 8 МиБ после распаковки. На передаваемое сообщение по-прежнему действует ограничение 1 МиБ. Превышение любого лимита даёт 503 `OVERLOADED` без частичного отчёта. Остальные методы сохраняют прежние настройки.

## Кеш сводных отчётов и бюджетов в Redis

Ledger проверяет версию данных владельца в PostgreSQL перед каждым поиском в Redis. При `HIT` выполняется один лёгкий SELECT версии, без запроса агрегации. При `MISS` второй запрос читает суммы и фактическую версию одним снимком. Ledger записывает готовый отчёт под версией этого снимка одной командой SET с TTL.

Ключ по умолчанию — `spendly:summary:v1:<user_uuid>:<data_version>:<from>:<to>`. Маркер `v1` обозначает формат значения, обе даты имеют вид YYYY-MM-DD. Новый доход, расход, создание или изменение бюджета увеличивают версию в той же транзакции. После COMMIT следующий запрос любого периода этого владельца использует новую версию. Чтение, совпавшее по времени с записью, может увидеть согласованный снимок до или после неё. Поздняя запись старого отчёта сохраняет старый ключ. Другие владельцы не затронуты. Повтор того же лимита, повтор с тем же ключом идемпотентности, отказ и откат не меняют версию. Старые ключи истекают сами. Чтение не продлевает TTL.

| Параметр Ledger | По умолчанию и назначение |
| --- | --- |
| `REPORT_CACHE_ENABLED` | `true`. При `false` сводка читается сразу из PostgreSQL без предварительного SELECT версии |
| `BUDGET_CACHE_ENABLED` | При отсутствии наследует `REPORT_CACHE_ENABLED`. Явные `true` и `false` управляют только кешем бюджетов |
| `BUDGET_CACHE_TTL` | `20s`. Длительность Go от `10s` до `30s` включительно |
| `REDIS_ADDR`, `REDIS_DB`, `REDIS_PASSWORD` | Вне Compose по умолчанию `localhost:6379`, база `0`, пароль необязателен. В Compose используется `redis:6379` с обязательным паролем, порт 6379 на хосте закрыт |
| `REPORT_CACHE_NAMESPACE` | `spendly` для обоих кешей. Для независимых БД с общим Redis задайте разные имена из 1–64 латинских букв, цифр, дефисов или подчёркиваний |
| `REPORT_CACHE_TTL` | `5m` (5 минут), длительность Go с единицами времени, например `30s`. Минимум 1 мс |
| `REPORT_CACHE_MAX_BYTES` | `524288` байт (512 КиБ), допустимо 1–524288. Общий предел на одно значение каждого кеша. Более крупные результаты возвращаются полностью в пределах ограничений gRPC без записи в Redis |

Одна попытка обращения к Redis занимает до 150 мс в пределах общего срока RPC. Таймауты подключения, чтения, записи и ожидания пула составляют 60, 75, 75 и 30 мс соответственно. При недоступности Redis запуск и готовность служб сохраняются. Ledger читает отчёт из PostgreSQL с меткой `BYPASS`. Если недоступен PostgreSQL, прогретый кеш не заменяет проверку версии. После обнаружения отказа `/ready` и запрос отчёта возвращают 503. Проверка полного стека по-прежнему требует исправного Redis и проверяет его пароль.

Ledger использует один клиент go-redis/v9 на процесс. При запуске он выполняет PING с ограничением времени. Событие `event=redis_connection status=connected` появляется только после PONG. При ошибке записывается `status=unavailable`. Сервис продолжает работать через PostgreSQL и обращается к Redis при следующих чтениях. Когда отключены оба кеша, а также для миграций и healthcheck клиент не создаётся. TTL проверяется для каждого активного кеша, общие настройки проверяются при включении хотя бы одного.

### Кеш ListBudgets

В HTTP-запросе `GET /api/budgets?month=2026-12` Gateway собирает весь месяц. Кеш в Ledger хранит результат отдельного RPC вместе с продолжением. Один HTTP Request ID может соответствовать нескольким событиям `budget cache`.

Шаблон ключа — `<namespace>:budgets:all:v1:<owner_uuid>:<YYYY-MM>:<data_version>:<mode>`.

| Поле page_token в RPC | Окончание ключа | Результат |
|---|---|---|
| Отсутствует | `all` | Полный список по старому контракту |
| Пустая строка | `first` | Первые 1000 бюджетов или меньше |
| Продолжение | `after:<category_uuid>` | Следующая страница по возрастанию UUID категории |

Перед каждым поиском Ledger проверяет месяц, область токена и актуальную версию владельца в PostgreSQL. На `HIT` нужен один SELECT версии на страницу. Бюджеты и имена категорий из БД повторно не читаются. Устаревший токен даёт gRPC Aborted и HTTP 409. Пустой список кешируется. Попадание не продлевает TTL.

На `MISS` версия, бюджеты и имена читаются в отдельной транзакции PostgreSQL с уровнем REPEATABLE READ в режиме только для чтения. После освобождения соединения Ledger сохраняет страницу одним SET с TTL под версией снимка. Повреждённые или чужие значения заменяются после чтения из БД. Ошибка SET не меняет ответ. В журнале `budget_sql` показывает обращение за списком, `cache_store=too_large` означает пропуск записи из-за размера. Для сводки сохранены отдельные события `report cache` и поле `aggregate_sql`.

У списков и сводок общая версия владельца. Изменение бюджета, новая транзакция или успешная запись CSV приводят к промаху и для других месяцев того же владельца. Это упрощает согласование двух кешей ценой дополнительных чтений. Повтор лимита, повтор операции с прежним ключом и теми же данными, отказ или откат версию не меняют. Бюджет при списании всегда проверяется в PostgreSQL. При недоступной БД старые данные из Redis не выдаются.

### Демонстрация MISS → HIT → запись → MISS → HIT

Выполните оба блока из корня проекта в одном окне PowerShell 7 при работающем Compose. Используются стандартные настройки, JSON-журнал уровня INFO и cURL с поддержкой `%header`. Каждый запуск создаёт нового демонстрационного пользователя и два расхода в локальной БД. Для проверки на одноразовых данных используйте тестовый стенд. Токен остаётся в переменной, cURL читает заголовок через стандартный ввод.

```powershell
$api = 'http://127.0.0.1:8080/api'
$loginBody = @{
    email = "demo-$([guid]::NewGuid())@example.test"
    password = "Demo!9$([guid]::NewGuid().ToString('N'))"
} | ConvertTo-Json -Compress
$authPost = @{ Method='Post'; ContentType='application/json'; Body=$loginBody }
$null = Invoke-RestMethod @authPost -Uri "$api/auth/register"
$login = Invoke-RestMethod @authPost -Uri "$api/auth/login"
$headers = @{ Authorization = "Bearer $($login.access_token)" }
$url = "$api/reports/summary?from=2026-12-01&to=2026-12-31"

$reads = foreach ($amount in 10000, 2500) {
    $tx = @{ category_name='Books'; amount_minor=$amount; kind='expense'
             occurred_on='2026-12-15' } | ConvertTo-Json -Compress
    $null = Invoke-RestMethod -Method Post -Uri "$api/transactions" -Headers $headers -ContentType 'application/json' -Body $tx

    $r = Invoke-RestMethod -Uri $url -Headers $headers -ResponseHeadersVariable rh
    [pscustomobject]@{ client='PowerShell'; expense=$r.expense_minor; id=@($rh['X-Request-ID'])[0] }

    $lines = "Authorization: $($headers.Authorization)" |
        curl.exe -fsS -H '@-' -w '\n%header{x-request-id}' "$url"
    if ($LASTEXITCODE) { throw 'cURL failed' }
    $r = ($lines[0..($lines.Count-2)] -join '') | ConvertFrom-Json
    [pscustomobject]@{ client='cURL'; expense=$r.expense_minor; id=$lines[-1] }
}
$reads | Format-Table
```

Команда ниже отбирает строки Ledger по четырём значениям заголовка `X-Request-ID`. Поле `id` первого блока совпадает с `request_id` в журнале.

```powershell
docker compose logs --no-log-prefix --no-color --since 5m ledger |
    Where-Object { $_ -match '"msg":"report cache"' } |
    ConvertFrom-Json |
    Where-Object { $_.request_id -in $reads.id } |
    Select-Object request_id,cache_status,cache_reason,cache_store,aggregate_sql,duration_ms |
    Format-Table
```

| После записи | Чтение | Расходы, коп. | cache_status | aggregate_sql |
| --- | --- | ---: | --- | --- |
| 10 000 | PowerShell | 10 000 | MISS | true |
| Без изменений | cURL | 10 000 | HIT | false |
| Ещё 2 500 | PowerShell | 12 500 | MISS | true |
| Без изменений | cURL | 12 500 | HIT | false |

В журнале `cache_reason` различает `absent` (нет ключа), `found`, `invalid`, `oversized_value`, `unavailable`, `disabled`, `version_error` и отмену. В поле `cache_store` видны успешная запись (`ok`), пропуск (`skipped`), превышение лимита (`too_large`) или ошибка SET (`error`). Ошибка записи в кеш не отменяет готовый отчёт. `duration_ms` измеряет один вызов сценария чтения.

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

В локальной сети Compose Gateway подключается к Auth и Ledger по plaintext gRPC. Имена и порты берутся из `AUTH_GRPC_ADDR` и `LEDGER_GRPC_ADDR`. Обычные вызовы ограничены `GRPC_REQUEST_TIMEOUT`, CSV-потоки — `GRPC_STREAM_TIMEOUT`. Auth и Ledger проверяют доступность нужных таблиц и столбцов запросом `LIMIT 0` с интервалом `GRPC_HEALTH_INTERVAL` и таймаутом `GRPC_HEALTH_TIMEOUT`. При известном отказе запросы к хранилищу получают 503 `SERVICE_UNAVAILABLE` до успешной проверки. Если срок вызова уже истёк, Gateway возвращает 504 `DEADLINE_EXCEEDED`. Вне доверенной сети потребуются TLS и аутентификация межсервисного клиента.

### Интеграционные тесты на PostgreSQL 17 и Redis 7

```powershell
.\scripts\dev.ps1 test-integration
.\scripts\dev.ps1 test-integration-race
```

Аналоги в Make — `make test-integration` и `make test-integration-race`. Для миграций доступны одноимённые цели Make. Тестовый сценарий через Go и Docker создаёт отдельный Compose-проект со случайным именем, собственными паролями и томами. Проверяет Up/Down/Up, репозитории и границы пользователей, повторяет конкурентные тесты, записывает синтетический набор, проверяет все девять RPC на собранных бинарниках, проходит регистрацию, конкурентный повтор, вход и /me для двух пользователей, проверяет прежний JWT после перезапуска Auth и Gateway, останавливает по очереди тестовые Auth, Ledger и PostgreSQL, дожидается восстановления readiness и сравнивает полные строки после запуска базы. В конце очищает ресурсы своего запуска. Основное окружение может продолжать работу.

Два тестовых Gateway подключены к разным процессам Ledger с общей тестовой БД и Redis. Для пяти гонок выполняются по три пары одновременных запросов. Проверяются ответы, записи, суммы, версии и соответствие каждого HTTP request ID журналу нужного Ledger. Сценарий также проверяет откат при ошибке версии, отмену ожидания блокировки и повтор с исходным ключом после перезапуска БД. Дополнительно проверяются 4000 бюджетов в одном месяце, устаревшие страницы, /ready при блокировке таблицы, HTTP при недоступности PostgreSQL и отсутствие тестовых email в журналах. Для отчёта выполняются TestSummarySnapshot, TestSummaryPostgresOverflow, TestSummaryFlow, TestSummaryEdges и TestLargeSummary. Они проверяют параллельную запись, выход за диапазон сумм, точные итоги за два месяца, изоляцию владельцев, граничные даты, 101 покупку в один день и 4 000 категорий через gRPC и HTTP. Режим `test-integration-race` собирает и тесты, и службы с детектором гонок.

В обоих прогонах TestRedisSummaryTTL измеряет PTTL и проверяет истечение, восстановление повреждённого значения и пропуск крупных отчётов. TestCachedSnapshot проверяет чтение во время 60 покупок. TestCacheFlow повторяет контрольный набор и сопоставляет HTTP-запросы с журналами обоих Ledger. Сценарии TestCacheColdStart, TestCacheOffline и TestCacheRestored проверяют работу при недоступности и восстановлении Redis. При остановке PostgreSQL дополнительно проверяется отказ в выдаче прогретого отчёта. В выводе ищите строки `Verified cache`, `PTTL ms` и `cached snapshots`.

Для бюджетов TestBudgetCacheFlow проверяет версии, оба кеша, PTTL и естественное истечение ключа. TestLargeBudgetMonth сравнивает холодный и прогретый месяц, прямые RPC и отказ устаревшего продолжения. TestBudgetRedis проверяет авторизацию на защищённом Redis. Дополнительный контейнер `redis-plain` из тестового профиля `passwordless` доступен только в отдельной внутренней сети с runner. В нём проверяются подключение без пароля и отказ SET при нехватке памяти. В выводе ищите `Verified budget`, `budget PTTL ms` и `event=redis_connection`.

Для CSV запущены два Ledger с 4 и 1 работником. TestCSVFlow сверяет результат, Request ID, версию, коды ошибок, кеш и выгрузку с БД и HTTP. TestCSVTransport проверяет поток, лимиты, отмену и 1100 операций за один день. TestCSVConcurrency проверяет конкурирующие POST и импорты, отмену после двух COMMIT и безопасный повтор. TestCSVExportRelease проверяет освобождение соединения и согласованность выборки. Сетевой TestCSVAbortAfterHeaders проверяет обрыв HTTP при поздней ошибке.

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
