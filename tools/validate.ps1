param(
    [string]$Go = 'go',
    [ValidatePattern('^\d+\.\d+\.\d+$')][string]$Version,
    [switch]$Race
)

$ErrorActionPreference = 'Stop'
$root = Split-Path $PSScriptRoot -Parent
$oldLocation = Get-Location
$oldGOOS = $env:GOOS
$oldGOARCH = $env:GOARCH
$oldCGO = $env:CGO_ENABLED
$temp = Join-Path $env:LOCALAPPDATA ('Temp\opencode\umagp-validate-' + [Guid]::NewGuid().ToString('N'))

function Check-Exit([string]$Step) {
    if ($LASTEXITCODE -ne 0) { throw "$Step failed (exit $LASTEXITCODE)" }
}

function Invoke-Offline([string[]]$Arguments) {
    # The CLI reads .env relative to its working directory. Keep repository
    # credentials and live databases out of every validation command.
    Push-Location -LiteralPath $temp
    try {
        & $windows @Arguments
        Check-Exit 'Offline binary'
    } finally {
        Pop-Location
    }
}

try {
    Set-Location $root
    New-Item -ItemType Directory -Force dist, $temp | Out-Null
    if (!$Version) { $Version = (Get-Content -LiteralPath deploy/release.json -Raw | ConvertFrom-Json).version }
    if ($Version -notmatch '^\d+\.\d+\.\d+$') { throw 'Invalid release version' }
    $windows = Join-Path $root 'dist/umagpbot-windows-amd64.exe'
    $ldflags = "-ldflags=-s -w -X main.version=$Version"
    $env:GOOS = 'windows'
    $env:GOARCH = 'amd64'
    $env:CGO_ENABLED = '0'
    & $Go mod verify
    Check-Exit 'Module verification'
    & $Go vet ./...
    Check-Exit 'Go vet'
    $testOutput = & $Go test ./... -count=1 '-coverprofile=coverage.out'
    Check-Exit 'Unit tests'
    $testOutput | Write-Output
    $coverageOutput = & $Go tool cover '-func=coverage.out'
    Check-Exit 'Coverage summary'
    if ($Race) {
        $env:CGO_ENABLED = '1'
        & $Go test -race ./... -count=1
        Check-Exit 'Race detector'
        $env:CGO_ENABLED = '0'
    }
    & $Go build -trimpath -buildvcs=false $ldflags -o $windows ./cmd/umagpbot
    Check-Exit 'Windows build'
    $compatibilityOutput = & $Go run ./tools/check-compatibility --binary dist/umagpbot-windows-amd64.exe --verify-history
    Check-Exit 'Command compatibility'
    $compatibilityOutput | Write-Output
    $compatibility = $compatibilityOutput | ConvertFrom-Json
    Copy-Item user_data.json, seen_news.json $temp
    $database = Join-Path $temp 'migration.db'
    $snapshot = Join-Path $temp 'snapshot.db'
    Invoke-Offline @('--db', $database, '--import-legacy', $temp)
    $migrationOutput = & $Go run ./tools/verify-migration --source $temp --db $database
    Check-Exit 'Imported fields'
    $migrationOutput | Write-Output
    $migration = $migrationOutput | ConvertFrom-Json
    $checkOutput = Invoke-Offline @('--db', $database, '--check')
    $checkOutput | Write-Output
    $offlineCheck = $checkOutput | ConvertFrom-Json
    if ($offlineCheck.version -ne $Version -or $offlineCheck.commands -ne ($compatibility.original_commands_matched + $compatibility.new_commands) -or $offlineCheck.new_features -ne $compatibility.new_commands) { throw 'Unexpected registry or version' }
    Invoke-Offline @('--db', $database, '--backup', $snapshot)
    $snapshotOutput = & $Go run ./tools/verify-migration --source $temp --db $snapshot
    Check-Exit 'Snapshot contents'
    $snapshotOutput | Write-Output
    $snapshotCheck = $snapshotOutput | ConvertFrom-Json
    $env:GOOS = 'linux'
    & $Go build -trimpath -buildvcs=false $ldflags -o dist/umagpbot-linux-amd64 ./cmd/umagpbot
    Check-Exit 'Linux cross-build'
    git diff --exit-code -- user_data.json seen_news.json
    Check-Exit 'Original files unchanged'
    $hashes = Get-FileHash dist/umagpbot-windows-amd64.exe, dist/umagpbot-linux-amd64 -Algorithm SHA256
    $hashes | Format-Table -AutoSize
    $goVersion = & $Go version
    Check-Exit 'Go version'
    $baseCommit = git rev-parse HEAD
    Check-Exit 'Base commit'
    $artifacts = @($hashes | ForEach-Object {
        [ordered]@{
            path = 'dist/' + (Split-Path $_.Path -Leaf)
            bytes = (Get-Item -LiteralPath $_.Path).Length
            sha256 = $_.Hash.ToLowerInvariant()
            build = 'passed'
            execution = $(if ($_.Path.EndsWith('.exe')) { 'offline commands exercised' } else { 'cross-build only; Linux runtime unverified' })
        }
    })
    $report = [ordered]@{
        schema_version = 1
        generated_at_utc = [DateTime]::UtcNow.ToString('o')
        base_commit = "$baseCommit".Trim()
        environment = [ordered]@{ go = "$goVersion".Trim(); os = 'windows'; arch = 'amd64'; cgo_enabled = $false }
        checks = [ordered]@{
            modules = 'passed'
            vet = 'passed'
            unit_tests = 'passed'
            package_results = @($testOutput)
            statement_coverage = "$($coverageOutput[-1])".Trim()
            race_detector = $(if ($Race) { 'passed' } else { 'not run; requires CGO and a suitable C compiler' })
            compatibility = $compatibility
            migration = $migration
            offline_check = $offlineCheck
            sqlite_snapshot = $snapshotCheck
            original_files_unchanged = @('user_data.json', 'seen_news.json')
            compatibility_source = 'Frozen Python AST contract; original Git blob SHA-256 verified by Go'
        }
        artifacts = $artifacts
        limitations = @(
            'This offline run does not contact Discord, Gemini or public search services. See docs/VALIDATION.md for separate public API checks.',
            'Docker/container build and execution have not been verified; Docker is unavailable in this environment.',
            'Linux executable is cross-built; Linux runtime and systemd deployment have not been verified.',
            'This report covers local validation; consult the pull request for GitHub Actions results.',
            'This report does not verify a server deployment.',
            'Offline tests and command-schema compatibility do not establish complete behavioral equivalence.',
            'Rendered artwork was redrawn in Go; pixel equivalence and Japanese font coverage remain unverified.'
        )
    }
    $json = ($report | ConvertTo-Json -Depth 12) + [Environment]::NewLine
    [IO.File]::WriteAllText((Join-Path $root 'docs/validation-results.json'), $json, [Text.UTF8Encoding]::new($false))
    Write-Output 'Offline validation complete. Discord and deployment have not been exercised.'
}
finally {
    $env:GOOS = $oldGOOS
    $env:GOARCH = $oldGOARCH
    $env:CGO_ENABLED = $oldCGO
    Set-Location $oldLocation
    if (Test-Path $temp) { Remove-Item -Recurse -Force $temp }
}
