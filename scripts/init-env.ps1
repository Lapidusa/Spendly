# Windows PowerShell 5.1+ and PowerShell 7
$ErrorActionPreference = 'Stop'
Push-Location (Split-Path -Parent $PSScriptRoot)
try {
    if (Get-Command go -ErrorAction SilentlyContinue) {
        go run ./tools/initenv
    } else {
        $version = ((Select-String '^go (\S+)$' go.mod).Matches[0].Groups[1].Value)
        docker run --rm --network none --mount "type=bind,src=$($PWD.Path),dst=/src" -w /src "golang:$version" go run ./tools/initenv
    }
    if ($LASTEXITCODE -ne 0) { throw 'Local environment initialization failed.' }
} finally { Pop-Location }
