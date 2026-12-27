. "$PSScriptRoot\env.ps1"
$root = Split-Path -Parent $PSScriptRoot
$pgData = Join-Path $root '.local\pgdata'
$pgLog = Join-Path $root '.local\pg.log'

if (-not (Test-Path $pgData)) {
    Write-Error "pgdata not found at $pgData. Run initdb first."
    exit 1
}

$status = & pg_ctl -D $pgData status 2>&1
if ($LASTEXITCODE -eq 0) {
    Write-Host "PostgreSQL is already running."
    exit 0
}

& pg_ctl -D $pgData -l $pgLog start
exit $LASTEXITCODE
