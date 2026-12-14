# PowerShell 5.1+; read-only checks against the running Compose project.
param([int]$GatewayPort = 8080)
$ErrorActionPreference = 'Stop'
Push-Location (Split-Path -Parent $PSScriptRoot)
try {
    foreach ($name in 'postgres','redis','auth','ledger','gateway') {
        $id = docker compose ps -q $name
        if (!$id) { throw "$name is missing" }
        $health = docker inspect --format '{{.State.Health.Status}}' $id
        if ($health -ne 'healthy') { throw "$name is $health" }
        $binding = docker port $id
        if ($LASTEXITCODE -ne 0) { throw "docker port failed for $name" }
        if ($name -eq 'gateway') {
            if ($binding -ne ("${GatewayPort}/tcp -> 127.0.0.1:${GatewayPort}")) { throw 'Unexpected Gateway binding' }
        } elseif ($binding) { throw "$name has a published port" }
        "$name healthy"
    }
    $uri = "http://127.0.0.1:$GatewayPort/ping"
    $resp = Invoke-WebRequest -UseBasicParsing -Uri $uri -TimeoutSec 10
    $body = $resp.Content | ConvertFrom-Json
    if ($resp.StatusCode -ne 200 -or ($resp.Headers['Content-Type'] -ne 'application/json') -or
        $body.status -ne 'ok' -or @($body.PSObject.Properties).Count -ne 1) { throw 'Unexpected /ping response' }
    foreach ($name in 'auth','ledger') {
        $serving = docker compose exec -T $name "/$name" healthcheck
        if ($LASTEXITCODE -ne 0 -or $serving -ne 'SERVING') { throw "$name health RPC failed" }
        "$name gRPC SERVING"
    }
    $ready = Invoke-RestMethod -Uri "http://127.0.0.1:$GatewayPort/ready" -TimeoutSec 10
    if ($ready.status -ne 'ready') { throw 'Unexpected /ready response' }
    docker compose exec -T gateway /gateway check-rpc
    if ($LASTEXITCODE -ne 0) { throw 'Gateway RPC registration check failed' }
    'Named health, Auth validation and authentication for all seven Ledger methods verified through Gateway clients.'
    $sql = @'
\getenv auth_db AUTH_DB_NAME
\getenv ledger_db LEDGER_DB_NAME
\getenv auth_role AUTH_DB_USER
\getenv ledger_role LEDGER_DB_USER
SELECT count(*) = 2 AND bool_and(rolcanlogin AND NOT (rolsuper OR rolcreatedb OR rolcreaterole OR rolreplication OR rolbypassrls))
FROM pg_roles WHERE rolname IN (:'auth_role', :'ledger_role');
SELECT has_database_privilege(:'auth_role', :'auth_db', 'CONNECT')
   AND has_database_privilege(:'ledger_role', :'ledger_db', 'CONNECT')
   AND NOT has_database_privilege(:'auth_role', :'ledger_db', 'CONNECT')
   AND NOT has_database_privilege(:'ledger_role', :'auth_db', 'CONNECT')
   AND NOT has_database_privilege(:'auth_role', :'auth_db', 'CREATE')
   AND NOT has_database_privilege(:'ledger_role', :'ledger_db', 'CREATE');
'@
    $result = @($sql | docker compose exec -T postgres sh -ec 'exec psql -X -Atq -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d postgres')
    if ($LASTEXITCODE -ne 0 -or ($result -join ',') -ne 't,t') { throw 'Database role check failed' }
    foreach ($service in 'AUTH','LEDGER') {
        $check = @'
SELECT has_schema_privilege(current_user, 'public', 'USAGE') AND NOT has_schema_privilege(current_user, 'public', 'CREATE');
'@
        $run = 'export PGPASSWORD="$SERVICE_DB_PASSWORD"; exec psql -XwAtq -v ON_ERROR_STOP=1 -h 127.0.0.1 -U "$SERVICE_DB_USER" -d "$SERVICE_DB_NAME"'
        $access = $check | docker compose exec -T postgres sh -ec ($run.Replace('SERVICE_DB', "${service}_DB"))
        if ($LASTEXITCODE -ne 0 -or $access -ne 't') { throw "$service schema check failed" }
    }
    foreach ($name in 'auth','ledger') {
        $job = docker compose ps -a -q "$name-migrate"
        if (!$job) { throw "Missing $name migration job" }
        $state = docker inspect --format '{{.State.Status}} {{.State.ExitCode}}' $job
        if ($state -ne 'exited 0') { throw "$name migration job: $state" }

        $tables = if ($name -eq 'auth') { @('users') } else { @('categories','budgets','transactions','report_versions') }
        $quoted = ($tables | ForEach-Object { "'$_'" }) -join ','
        $versions = @(Get-ChildItem "services/$name/migrations/*.sql" | ForEach-Object { [long](($_.BaseName -split '_')[0]) } | Sort-Object)
        $check = @"
\getenv role SERVICE_DB_USER
SELECT count(*) = $($tables.Count) FROM pg_tables WHERE schemaname='public' AND tablename IN ($quoted);
SELECT array_agg(version_id ORDER BY version_id) = ARRAY[$($versions -join ',')]::bigint[]
  FROM spendly_meta.goose_db_version WHERE is_applied AND version_id > 0;
SELECT EXISTS(SELECT FROM pg_stat_activity WHERE datname=current_database() AND usename=:'role' AND application_name='spendly-$name');
"@
        $run = 'exec psql -XwAtq -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d "$SERVICE_DB_NAME"'
        $prefix = $name.ToUpperInvariant() + '_DB'
        $checked = @($check.Replace('SERVICE_DB',$prefix) | docker compose exec -T postgres sh -ec ($run.Replace('SERVICE_DB',$prefix)))
        if ($LASTEXITCODE -ne 0 -or $checked.Count -ne 3 -or $checked[0] -ne 't' -or $checked[1] -ne 't') { throw "$name table or migration check failed" }
        if ($checked[2] -ne 't') {
            # Zero minimum allows the pool to release all idle sessions after startup.
            $serviceId = docker compose ps -q $name
            $zeroMin = docker inspect --format '{{range .Config.Env}}{{if eq . "DB_MIN_CONNS=0"}}yes{{end}}{{end}}' $serviceId
            if ($zeroMin -ne 'yes') { throw "$name has no database session" }
        }
        "$name schema and migration job OK"
    }
    $denied = docker compose exec -T redis redis-cli --raw ping
    if ($LASTEXITCODE -ne 0 -or ($denied -join ' ') -notmatch 'NOAUTH') { throw 'Expected Redis to require authentication' }
    $pong = docker compose exec -T redis sh -ec 'REDISCLI_AUTH="$REDIS_PASSWORD" redis-cli --raw ping'
    if ($LASTEXITCODE -ne 0 -or $pong -ne 'PONG') { throw 'Redis authentication failed' }
    'HTTP 200, database privileges and Redis authentication verified.'
} finally { Pop-Location }
