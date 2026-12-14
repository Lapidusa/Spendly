param([ValidateSet('proto','proto-lint','proto-check','help','build','up','down','restart','ps','logs','test','test-race','cover','lint','fmt','vet','tidy','migrate-up','migrate-status','migrate-auth-up','migrate-ledger-up','migrate-auth-down','migrate-ledger-down','test-integration','test-integration-race')]
    [string]$Task = 'help')
$ErrorActionPreference = 'Stop'
Push-Location (Split-Path -Parent $PSScriptRoot)
try {
    switch ($Task) {
        { $_ -in 'proto','proto-lint','proto-check' } { docker compose -f tools/proto/compose.yml run --rm --build generator $Task }
        help { 'proto proto-lint proto-check build up down restart ps logs test test-race cover lint fmt vet tidy migrate-up migrate-status migrate-auth-up migrate-ledger-up migrate-auth-down migrate-ledger-down test-integration test-integration-race'; return }
        test-integration { go run ./tests/integration/cmd/check }
        test-integration-race { go run ./tests/integration/cmd/check -race }
        { $_ -in 'migrate-up','migrate-status' } {
            $operation = $Task.Substring(8)
            foreach ($service in 'auth','ledger') {
                docker compose run --rm "$service-migrate" migrate $operation
                if ($LASTEXITCODE -ne 0) { break }
            }
        }
        { $_ -match '^migrate-(auth|ledger)-(up|down)$' } {
            $parts = $Task.Split('-')
            docker compose run --rm "$($parts[1])-migrate" migrate $parts[2]
        }
        build { docker compose build }
        up { docker compose up --build -d --wait }
        down { docker compose down }
        restart {
            docker compose restart
            if ($LASTEXITCODE -eq 0) { docker compose up -d --wait }
        }
        ps { docker compose ps }
        logs { docker compose logs --tail=100 -f }
        test { go test ./... }
        test-race {
            if ((go env CGO_ENABLED) -eq '1' -and (Get-Command (go env CC) -ErrorAction SilentlyContinue)) {
                go test -race ./...
            } else {
                $version = ((Select-String '^go (\S+)$' go.mod).Matches[0].Groups[1].Value)
                # Bind only the Go sources and module files. Local .env stays on the host.
                $mounts = foreach ($part in 'go.mod','go.sum','gen','internal','pkg','services','tests','tools') {
                    '--mount'
                    "type=bind,src=$(Join-Path $PWD.Path $part),dst=/src/$part,readonly"
                }
                docker run --rm @mounts -w /src -e CGO_ENABLED=1 "golang:$version" go test -mod=readonly -race ./...
            }
        }
        cover {
            go test '-coverprofile=cover.out' ./...
            if ($LASTEXITCODE -eq 0) { go tool cover '-func=cover.out' }
        }
        { $_ -in 'lint','vet' } { go vet ./... }
        fmt { go fmt ./... }
        tidy {
            go mod tidy
            if ($LASTEXITCODE -eq 0) { go mod verify }
        }
    }
    $code = $LASTEXITCODE
} finally { Pop-Location }
exit $code
