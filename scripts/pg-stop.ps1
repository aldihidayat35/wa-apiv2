. "$PSScriptRoot\env.ps1"
$root = Split-Path -Parent $PSScriptRoot
$pgData = Join-Path $root '.local\pgdata'
& pg_ctl -D $pgData stop -m fast
exit $LASTEXITCODE
