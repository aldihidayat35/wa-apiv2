# Load portable toolchain environment on E:\ (keeps C:\ clean)
$root = Split-Path -Parent $PSScriptRoot
$toolsDir = Join-Path $root '.tools'

$env:GOROOT = Join-Path $toolsDir 'go'
$env:GOPATH = Join-Path $toolsDir 'gopath'
$env:GOCACHE = Join-Path $toolsDir 'gocache'
$env:GOMODCACHE = Join-Path $toolsDir 'gomodcache'
$env:GOTMPDIR = Join-Path $toolsDir 'gotmp'
$env:npm_config_cache = Join-Path $toolsDir 'npm-cache'

foreach ($d in @($env:GOPATH, $env:GOCACHE, $env:GOMODCACHE, $env:GOTMPDIR, $env:npm_config_cache)) {
    if (-not (Test-Path $d)) {
        New-Item -ItemType Directory -Path $d -Force | Out-Null
    }
}

$extraPaths = @(
    (Join-Path $toolsDir 'go\bin'),
    (Join-Path $toolsDir 'bin'),
    (Join-Path $toolsDir 'pgsql\bin')
)
$currentParts = ($env:Path -split ';') | Where-Object { $_ -and ($extraPaths -notcontains $_) }
$env:Path = ($extraPaths + $currentParts) -join ';'
