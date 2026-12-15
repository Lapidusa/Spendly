#requires -Version 7.2
# Creates one demo account, one budget and one expense in the current Compose project.
$ErrorActionPreference = 'Stop'
Set-StrictMode -Version Latest

function Invoke-SpendlyCompose {
    param([string[]]$Command)
    $output = & docker compose @Command 2>$null
    if ($LASTEXITCODE -ne 0) { throw "Ошибка docker compose $($Command[0]). Проверьте проект и Docker Desktop." }
    return $output
}

function Get-SpendlyGateway {
    $lines = Invoke-SpendlyCompose -Command 'ps','--format','json','gateway','ledger'
    $services = @($lines | ConvertFrom-Json)
    $gateway = @($services | Where-Object Service -CEQ 'gateway')
    $ledger = @($services | Where-Object Service -CEQ 'ledger')
    if ($gateway.Count -ne 1 -or $ledger.Count -ne 1 -or
        $gateway[0].Project -cne $ledger[0].Project -or $ledger[0].Health -ne 'healthy' -or
        $gateway[0].Health -ne 'healthy') {
        throw 'Требуется по одному готовому Gateway и Ledger в текущем проекте Compose.'
    }
    $ports = @($gateway[0].Publishers | Where-Object Protocol -EQ 'tcp')
    if ($ports.Count -ne 1 -or $ports[0].URL -cne '127.0.0.1' -or
        [int]$ports[0].PublishedPort -lt 1 -or [int]$ports[0].PublishedPort -gt 65535) {
        throw 'Требуется один порт Gateway на 127.0.0.1.'
    }
    return "http://127.0.0.1:$([int]$ports[0].PublishedPort)"
}

function Invoke-SpendlyRequest {
    param([string]$Path, [int]$Status = 200, [hashtable]$Body)
    $params = @{
        Uri = "$gatewayUri$Path"
        Headers = $headers
        Method = 'GET'
        TimeoutSec = 15
        SkipHttpErrorCheck = $true
        MaximumRedirection = 0
        NoProxy = $true
        Verbose = $false
        Debug = $false
    }
    if ($null -ne $Body) {
        $params.Method = 'POST'
        $params.ContentType = 'application/json; charset=utf-8'
        $params.Body = [Text.Encoding]::UTF8.GetBytes(($Body | ConvertTo-Json -Compress))
    }
    try {
        $response = Invoke-WebRequest @params
        $id = [string]($response.Headers['X-Request-ID'] -join ',')
    } catch { throw "Ошибка соединения с локальным Gateway при запросе $Path." }
    if ($response.StatusCode -ne $Status) { throw "Запрос $Path вернул HTTP $($response.StatusCode), ожидался $Status." }
    if ($id -cnotmatch '^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$' -or
        $id -eq [guid]::Empty.ToString() -or !$ids.Add($id)) {
        throw "Отсутствует уникальный X-Request-ID для $Path."
    }
    try { $json = $response.Content | ConvertFrom-Json -AsHashtable }
    catch { throw "Неверный JSON при запросе $Path." }
    return @{ ID = $id; Data = $json }
}

function Assert-SpendlyUsage {
    param($Usage, [int]$Limit)
    $points = if ($Limit -eq 100000) { 2500 } else { 2000 }
    if ($null -eq $Usage -or $Usage.budget_minor -ne $Limit -or
        $Usage.remaining_minor -ne ($Limit - 25000) -or $Usage.budget_usage_basis_points -ne $points) {
        throw 'Лимит, остаток или использование бюджета в сводке не совпали с ожидаемыми.'
    }
}

function Read-SpendlyCache {
    param([string]$Method, [string]$Expected, [int]$Limit)
    $month = if ($Limit) { '2026-12' } else { '2027-01' }
    $entry = [ordered]@{
        Method = $Method; Expected = $Expected; Month = $month
        Limit = $null; Spent = $null; Remaining = $null; Bp = $null
    }
    if ($Method -eq 'ListBudgets') {
        $reply = Invoke-SpendlyRequest "/api/budgets?month=$month"
        $items = $reply.Data.items
        if ($items -isnot [array] -or $items.Count -ne [int]($Limit -gt 0)) { throw "Неверное число бюджетов за $month." }
        if ($Limit) {
            $item = $items[0]
            if ($item.id -cne $budget.id -or $item.category_id -cne $budget.category_id -or
                $item.category_name -cne 'Продукты' -or $item.month -cne $month -or $item.limit_minor -ne $Limit) {
                throw 'Список бюджетов содержит неверные данные.'
            }
            $entry.Limit = $item.limit_minor
        }
        $entry.Event = 'budget cache'
        $entry.SqlField = 'budget_sql'
    } else {
        $reply = Invoke-SpendlyRequest "/api/reports/summary?from=$month-01&to=$month-31"
        $s = $reply.Data
        $expectedExpense = if ($Limit) { 25000 } else { 0 }
        if ($s.from -cne "$month-01" -or $s.to -cne "$month-31" -or $s.income_minor -ne 0 -or
            $s.expense_minor -ne $expectedExpense -or $s.balance_minor -ne (-$expectedExpense) -or
            $s.categories -isnot [array] -or $s.months -isnot [array]) {
            throw "Неверный период или итоги сводки за $month."
        }
        if ($Limit) {
            if ($s.categories.Count -ne 1 -or $s.months.Count -ne 1 -or $s.months[0].month -cne $month -or
                $s.months[0].spent_minor -ne 25000 -or $s.categories[0].category_id -cne $budget.category_id -or
                $s.categories[0].category_name -cne 'Продукты' -or $s.categories[0].spent_minor -ne 25000) {
                throw 'Неверная детализация сводки.'
            }
            Assert-SpendlyUsage $s.budget $Limit
            Assert-SpendlyUsage $s.categories[0].budget $Limit
            Assert-SpendlyUsage $s.months[0].budget $Limit
            $entry.Limit = $s.budget.budget_minor
            $entry.Remaining = $s.budget.remaining_minor
            $entry.Bp = $s.budget.budget_usage_basis_points
        } elseif ($null -ne $s.budget -or $s.categories.Count -ne 0 -or $s.months.Count -ne 0) {
            throw 'В пустом периоде обнаружены данные.'
        }
        $entry.Spent = $s.expense_minor
        $entry.Event = 'report cache'
        $entry.SqlField = 'aggregate_sql'
    }
    $entry.ID = $reply.ID
    return $entry
}

function Get-SpendlyEvidence {
    param([array]$Checks)
    $pending = @{}
    foreach ($check in $Checks) { $pending[$check.ID] = $check }
    # Rebuild the index on every poll so a repeated log read never counts as a second event.
    $timer = [Diagnostics.Stopwatch]::StartNew()
    do {
        $found = @{}
        $connection = $null
        $lines = Invoke-SpendlyCompose -Command 'logs','--no-log-prefix','--no-color','ledger'
        foreach ($line in $lines) {
            if ($line -cnotmatch '"(budget cache|report cache|redis_connection)"') { continue }
            try { $event = $line | ConvertFrom-Json -AsHashtable } catch { continue }
            if ($event -isnot [System.Collections.IDictionary] -or $event['service'] -cne 'ledger') { continue }
            if ($event['event'] -ceq 'redis_connection') {
                $connection = $event['status']
                continue
            }
            $id = [string]$event['request_id']
            $check = $pending[$id]
            if ($null -eq $check -or $id -cne $check.ID -or $event['msg'] -cne $check.Event) { continue }
            if ($found.ContainsKey($id)) { throw "Неоднозначное событие Ledger для $($check.Method) $($id.Substring(0,8))." }
            $found[$id] = $event
        }
        if ($found.Count -eq $Checks.Count) { break }
        if ($timer.Elapsed.TotalSeconds -ge 5) {
            throw "Ledger вернул $($found.Count) из $($Checks.Count) событий. Проверьте LOG_FORMAT=json и LOG_LEVEL=INFO."
        }
        Start-Sleep -Milliseconds 250
    } while ($true)

    if ($connection -cin 'connected','unavailable') {
        Write-Host "При запуске Ledger  event=redis_connection status=$connection"
    }
    foreach ($check in $Checks) {
        $event = $found[$check.ID]
        $sql = $event[$check.SqlField]
        $miss = $check.Expected -ceq 'MISS'
        $store = if ($miss) { 'ok' } else { 'skipped' }
        $reason = if ($miss) { 'absent' } else { 'found' }
        if ($event['cache_status'] -ceq 'BYPASS') {
            $why = switch ($event['cache_reason']) {
                'unavailable' { 'Redis недоступен' }
                'disabled' { 'кеш выключен' }
                default { 'кеш пропущен' }
            }
            throw "$($check.Method) BYPASS. $why. Проверьте настройки Ledger и состояние Redis."
        }
        if ($event['cache_status'] -cne $check.Expected -or $event['cache_reason'] -cne $reason -or
            $event['cache_store'] -cne $store -or $sql -isnot [bool] -or $sql -ne $miss) {
            throw "Не совпали статус, причина, SET или SQL для $($check.Method) $($check.ID.Substring(0,8))."
        }
    }
    return $found
}

Push-Location (Split-Path -Parent $PSScriptRoot)
try {
    $gatewayUri = Get-SpendlyGateway
    $ids = [Collections.Generic.HashSet[string]]::new([StringComparer]::Ordinal)
    $headers = @{}
    if ((Invoke-SpendlyRequest '/ready').Data.status -cne 'ready') { throw 'Gateway не готов.' }

    $credentials = @{
        email = "redis-$([guid]::NewGuid())@example.test"
        password = 'Demo!9a' + [Convert]::ToHexString([Security.Cryptography.RandomNumberGenerator]::GetBytes(20))
    }
    $null = Invoke-SpendlyRequest '/api/auth/register' 201 $credentials
    $login = (Invoke-SpendlyRequest '/api/auth/login' 200 $credentials).Data
    if ($login.token_type -cne 'Bearer' -or !$login.access_token) { throw 'Ошибка входа.' }
    $headers.Authorization = "Bearer $($login.access_token)"
    $login = $credentials = $null

    $limit = @{ category_name = 'Продукты'; month = '2026-12'; limit_minor = 100000 }
    $budget = (Invoke-SpendlyRequest '/api/budgets' 201 $limit).Data
    if (!$budget.id -or !$budget.category_id -or $budget.limit_minor -ne 100000) { throw 'Не удалось создать бюджет.' }
    $expense = (Invoke-SpendlyRequest '/api/transactions' 201 @{
        category_name = 'Продукты'; kind = 'expense'; amount_minor = 25000; occurred_on = '2026-12-15'
    }).Data
    if ($expense.category_id -cne $budget.category_id -or $expense.amount_minor -ne 25000 -or
        $expense.kind -cne 'expense' -or $expense.occurred_on -cne '2026-12-15' -or $expense.replayed) {
        throw 'Не удалось создать единственный расход.'
    }

    $checks = @(
        Read-SpendlyCache ListBudgets MISS 100000
        Read-SpendlyCache ListBudgets HIT  100000
        Read-SpendlyCache GetSummary  MISS 100000
        Read-SpendlyCache GetSummary  HIT  100000
    )
    $limit.limit_minor = 125000
    $updated = (Invoke-SpendlyRequest '/api/budgets' 200 $limit).Data
    if ($updated.id -cne $budget.id -or $updated.category_id -cne $budget.category_id -or
        $updated.created_at -ne $budget.created_at -or $updated.limit_minor -ne 125000) {
        throw 'Ожидалось изменение существующего бюджета.'
    }
    $checks += @(
        Read-SpendlyCache ListBudgets MISS 125000
        Read-SpendlyCache ListBudgets HIT  125000
        Read-SpendlyCache GetSummary  MISS 125000
        Read-SpendlyCache GetSummary  HIT  125000
    )
    $extra = @(
        Read-SpendlyCache ListBudgets MISS 0
        Read-SpendlyCache ListBudgets HIT  0
        Read-SpendlyCache GetSummary  MISS 0
        Read-SpendlyCache GetSummary  HIT  0
        Read-SpendlyCache ListBudgets HIT  125000
        Read-SpendlyCache GetSummary  HIT  125000
    )
    Write-Host 'HTTP 200 и суммы проверены для 8 основных и 6 дополнительных чтений.'
    $events = Get-SpendlyEvidence -Checks ($checks + $extra)
    $rows = for ($i = 0; $i -lt $checks.Count; $i++) {
        $c = $checks[$i]
        $event = $events[$c.ID]
        [pscustomobject]@{
            N = $i + 1
            Method = $c.Method
            ID = $c.ID.Substring(0,8)
            Limit = $c.Limit
            Spent = $c.Spent
            Left = $c.Remaining
            Bp = $c.Bp
            cache_status = $event.cache_status
            cache_store = $event.cache_store
            SQL = $event[$c.SqlField]
        }
    }
    ($rows | Format-Table -AutoSize | Out-String -Width 140).TrimEnd()
    foreach ($method in 'ListBudgets','GetSummary') {
        $statuses = @($extra | Where-Object Method -EQ $method | ForEach-Object { $events[$_.ID].cache_status })
        "$method  январь 2027 (пусто) $($statuses[0]) → $($statuses[1]), возврат к декабрю $($statuses[2])"
    }
    'Проверка Redis пройдена.'
} finally {
    $headers = $credentials = $login = $null
    Pop-Location
}
