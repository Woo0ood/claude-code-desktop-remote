# Run on a native Windows runner after npm run build in web/.
$ErrorActionPreference = 'Stop'
$env:GOTOOLCHAIN = 'local'
$env:CGO_ENABLED = '0'

function Invoke-Go {
    & go @args
    if ($LASTEXITCODE -ne 0) { throw "go $args failed (exit $LASTEXITCODE)" }
}

# Build every production package, including CLI host code shared with Desktop.
Invoke-Go build ./...
# The CLI backend is not supported on Windows yet. Its integration suite uses
# POSIX signals, FIFOs and shell wrappers. Test every other package, including
# admin, logfile, planmcp and the Windows-specific file/process guards.
$packages = @(Invoke-Go list ./... | Where-Object { $_ -ne 'ccdr/internal/clihost' })
Invoke-Go vet @packages
Invoke-Go test -timeout 10m @packages

$version = if ($env:GITHUB_REF_TYPE -eq 'tag') { $env:GITHUB_REF_NAME } else { 'ci-windows' }
New-Item -ItemType Directory -Force bin | Out-Null
Invoke-Go build -trimpath -ldflags "-s -w -X main.version=$version" -o bin/ccdr.exe ./cmd/ccdr
$actual = & ./bin/ccdr.exe --version
if ($LASTEXITCODE -ne 0 -or $actual -ne $version) { throw "Windows executable smoke test failed: $actual" }
