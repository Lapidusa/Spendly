param([ValidateSet('help','build','up','down','restart','ps','logs','test','test-race','cover','lint','fmt','vet','tidy')]
    [string]$Task = 'help')
$ErrorActionPreference = 'Stop'
Push-Location (Split-Path -Parent $PSScriptRoot)
try {
    switch ($Task) {
        help { 'build up down restart ps logs test test-race cover lint fmt vet tidy'; return }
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
                docker run --rm --mount "type=bind,src=$($PWD.Path),dst=/src,readonly" -w /src -e CGO_ENABLED=1 "golang:$version" go test -mod=readonly -race ./...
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
