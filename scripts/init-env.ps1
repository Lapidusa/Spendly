# Запуск в Windows PowerShell 5.1 или PowerShell 7.
$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot
$target = Join-Path $root '.env'
if (Test-Path -LiteralPath $target) {
    Write-Output 'Existing .env preserved.'
    return
}
$content = [IO.File]::ReadAllText((Join-Path $root '.env.example'))
$rng = [Security.Cryptography.RandomNumberGenerator]::Create()
try {
    foreach ($name in 'POSTGRES_PASSWORD','AUTH_DB_PASSWORD','LEDGER_DB_PASSWORD','REDIS_PASSWORD') {
        $bytes = New-Object byte[] 32
        $rng.GetBytes($bytes)
        $value = [BitConverter]::ToString($bytes).Replace('-', '').ToLowerInvariant()
        $content = [regex]::Replace($content, "(?m)^$name=\r?$", "$name=$value")
    }
    $stream = [IO.File]::Open($target, [IO.FileMode]::CreateNew, [IO.FileAccess]::Write, [IO.FileShare]::None)
    try {
        $data = [Text.UTF8Encoding]::new($false).GetBytes($content)
        $stream.Write($data, 0, $data.Length)
    } finally { $stream.Dispose() }
} finally { $rng.Dispose() }
Write-Output 'Created .env.'
