# Проверка Redis за несколько минут

Демонстрация показывает, как Ledger кеширует сводку расходов и список бюджетов. Все команды выполняются из корня Spendly. Достаточно файлов репозитория и собственного окружения. Скрипт создаёт нового пользователя с адресом на example.test, один бюджет и один расход при каждом запуске. Они остаются в БД выбранного проекта. Для повторного показа очищать Redis не требуется.

## Запуск

Проверено на Windows в PowerShell 7.6.9 с Docker Desktop в режиме Linux containers, Docker Compose 5.3.1 и Go 1.27.5. Для демонстрации нужен PowerShell 7.2 или новее и работающий Docker с поддержкой Compose v2 и `up --wait`. Первый запуск скачивает образы и зависимости. Если локального Go нет, init-env использует контейнер Go. Для команды интеграционной проверки ниже нужен локальный Go из [go.mod](../go.mod).

В чистой копии выполните команды по очереди. При ошибке остановитесь и проверьте вывод последней команды.

```powershell
.\scripts\init-env.ps1
docker compose up -d --build --wait
docker compose ps -a
.\scripts\check-stack.ps1
.\scripts\demo-redis.ps1
```

[Инициализация](../scripts/init-env.ps1) создаёт локальный .env с паролями и ключами. Сохраняйте его вне Git. У пяти служб должен быть статус healthy. Обе миграции завершаются с кодом 0. Для уже работающего стека нужна только последняя команда. Она получает порт локального Gateway из Compose, сама выполняет регистрацию и вход, хранит JWT в памяти и выводит результаты без учётных данных.

Если порт 8080 занят, перед запуском задайте в том же окне `$env:GATEWAY_HTTP_PORT = '18842'` и передайте его проверке `.\scripts\check-stack.ps1 -GatewayPort 18842`. Для второго проекта используйте отдельную копию и установите в ней `$env:COMPOSE_PROJECT_NAME = 'spendly-exam'` до запуска. Выполняйте все команды в одном проекте и окне. Стандартный Gateway доступен только на 127.0.0.1. Redis не публикуется на хосте.

## Критерии преподавателя

Веса в таблице относятся к шкале экзамена по нереляционным базам данных.

| Баллы | Критерий и реализация | Команда в PowerShell | Что наблюдать |
|---:|---|---|---|
| 1 | [Redis в Compose](../docker-compose.yml), [переменные REDIS_*](../.env.example), [проверка доступа](../scripts/check-stack.ps1) | `docker compose ps -a` и `.\scripts\check-stack.ps1` | Redis healthy. Проверка получает NOAUTH без пароля и PONG с паролем, проверяет отсутствие внешнего порта |
| 4 | [Клиент go-redis/v9 внутри Ledger](../services/ledger/cmd/ledger/main.go), [PING, ключ и SET с TTL](../services/ledger/internal/repository/rediscache/cache.go), [GetSummary](../services/ledger/internal/usecase/cache.go) | `.\scripts\demo-redis.ps1` и `.\scripts\dev.ps1 test-integration` | Событие connected после PONG. В TestRedisSummaryTTL срок уменьшается, ключ истекает и заполняется снова |
| 4 | [Демонстрация MISS и HIT](../scripts/demo-redis.ps1), [проверка между двумя Ledger](../tests/integration/cache_test.go) | `.\scripts\demo-redis.ps1` | Строки 3–4 и 7–8 показывают разные ID, одинаковые суммы внутри пары и переход от MISS с SQL к HIT без агрегации |
| 1 | [ListBudgets](../services/ledger/internal/usecase/budget_cache.go), [хранилище](../services/ledger/internal/repository/rediscache/budgets.go), [TTL и изоляция владельцев](../tests/integration/budget_cache_test.go) | `.\scripts\demo-redis.ps1` и `.\scripts\dev.ps1 test-integration` | Строки 1–2 и 5–6 отражают смену лимита. TestBudgetCacheFlow проверяет двух владельцев, месяцы и истечение TTL |

## Как читать результат

Скрипт устанавливает декабрьский лимит 100000 для «Продуктов» и создаёт расход 25000 на 15 декабря 2026 года. Между четвёртым и пятым чтениями один POST меняет тот же бюджет на 125000. Новых расходов нет. Суммы в копейках, Bp означает базисные пункты. 2500 б.п. соответствуют 25%, 2000 б.п. — 20%.

| № | Метод | Limit | Spent | Left | Bp | cache_status | cache_store | SQL |
|---:|---|---:|---:|---:|---:|---|---|---|
| 1 | ListBudgets | 100000 | — | — | — | MISS | ok | True |
| 2 | ListBudgets | 100000 | — | — | — | HIT | skipped | False |
| 3 | GetSummary | 100000 | 25000 | 75000 | 2500 | MISS | ok | True |
| 4 | GetSummary | 100000 | 25000 | 75000 | 2500 | HIT | skipped | False |
| 5 | ListBudgets | 125000 | — | — | — | MISS | ok | True |
| 6 | ListBudgets | 125000 | — | — | — | HIT | skipped | False |
| 7 | GetSummary | 125000 | 25000 | 100000 | 2000 | MISS | ok | True |
| 8 | GetSummary | 125000 | 25000 | 100000 | 2000 | HIT | skipped | False |

Это ожидаемый результат. В реальной таблице есть ещё ID. Для сопоставления используется полный X-Request-ID из каждого HTTP-ответа и соответствующее событие Ledger с сообщением `report cache` или `budget cache`. Для показа остаются первые восемь символов. SQL отражает поле `aggregate_sql` для сводки и `budget_sql` для списка. На HIT остаётся один лёгкий SELECT версии на вызов Ledger. При MISS выполняется агрегация или чтение бюджетов и имён категорий из PostgreSQL. `cache_store=ok` подтверждает успешный SET.

Дополнительно скрипт проверяет пустой январь 2027 для обоих методов, повторное чтение января и возврат к декабрю без новой записи. Обе декабрьские записи должны дать HIT. После успешной проверки появится строка «Проверка Redis пройдена».

## Методы, ключи и срок жизни

- **GetReportSummary** из задания соответствует GetSummary. HTTP-маршрут — `GET /api/reports/summary?from=2026-12-01&to=2026-12-31`. Ключ сводки — `<namespace>:summary:v1:<owner>:<version>:<from>:<to>`.
- **SetBudget** соответствует UpsertBudget через `POST /api/budgets`.
- **ListBudgets** соответствует `GET /api/budgets?month=2026-12`. В ключе `<namespace>:budgets:all:v1:<owner>:<month>:<version>:<mode>` владелец и месяц разделяют наборы данных. Версия отсекает устаревшие результаты. Режимы all, first и after с UUID последней категории разделяют полный вызов, первую страницу и продолжение. Gateway запрашивает до 1000 бюджетов на страницу. В примере нужна одна страница.

Оба кеша используют версию владельца из PostgreSQL. Новый бюджет, изменение лимита или новая операция, включая импорт CSV, меняют версию в той же транзакции. После COMMIT ключи всех месяцев и периодов этого владельца становятся недоступны для новых чтений и истекают сами. Данные других пользователей не затрагиваются. Повтор того же лимита, повтор с прежним ключом и теми же данными, отказ или откат версию не меняют.

В [конфигурации Ledger](../services/ledger/internal/repository/rediscache/config.go) вне Compose по умолчанию REDIS_ADDR равен localhost:6379 и REDIS_DB равен 0. Можно подключиться к отдельно запущенному Redis без пароля. В контейнере localhost указывает на сам Ledger. Compose использует DNS-имя сервиса redis:6379 и требует REDIS_PASSWORD из локального окружения. Порт 6379 остаётся внутри сети. Оба кеша используют один клиент на процесс Ledger.

REPORT_CACHE_TTL по умолчанию равен 5m, допустим пример 30s. Для бюджетов BUDGET_CACHE_TTL равен 20s, диапазон 10s–30s. REPORT_CACHE_ENABLED по умолчанию true. BUDGET_CACHE_ENABLED наследует его значение, если явно не задан. Для показа нужны оба кеша и штатный JSON-журнал уровня INFO.

## Отдельная проверка TTL и отказов

```powershell
.\scripts\dev.ps1 test-integration
```

Команда запускает [одноразовый стенд](../tests/integration/cmd/check/main.go) с отдельными PostgreSQL, Redis, двумя Gateway и двумя Ledger. Полный прогон занимает несколько минут. Он не использует данные основного стека. В выводе найдите следующие строки.

- [TestRedisSummaryTTL](../services/ledger/internal/repository/rediscache/cache_integration_test.go) выводит `PTTL ms` для отчёта с тестовым TTL 1500 мс.
- [TestBudgetCacheFlow](../tests/integration/budget_cache_test.go) выводит `budget PTTL ms` для списка с тестовым TTL 10 секунд.
- В обоих случаях SET даёт положительное число, после HIT оно меньше, затем `expired=-2` подтверждает отсутствие ключа, а `refill` снова положителен. Тесты ждут естественного истечения конкретного ключа. Рабочие настройки сохраняются.
- [TestLargeBudgetMonth](../tests/integration/audit_test.go) сверяет 4000 бюджетов и отклонение устаревшего продолжения. [Тесты отказов](../tests/integration/cache_test.go) проверяют старт без Redis, восстановление и недоступность PostgreSQL. События `Verified cache` и `Verified budget` связывают реальные вызовы с журналами обоих Ledger.

При старте после PONG Ledger пишет `event=redis_connection status=connected`. Если Redis недоступен, появляется `status=unavailable`. Это состояние на момент запуска. При последующем восстановлении проверяйте свежие события чтения. При BYPASS приложение продолжает получать данные из PostgreSQL, а демонстрация завершается ошибкой. При недоступной БД проверка версии невозможна, готовность и чтения возвращают 503. Если записи журнала отсутствуют, проверьте выбранный Compose-проект, LOG_FORMAT=json и LOG_LEVEL=INFO.

[Вернуться к описанию проекта](../README.md)
