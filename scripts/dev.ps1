# Build the embedded UI, then start soulseekd with config.yaml.
# Usage (from repo root):  .\scripts\dev.ps1
# Extra args are passed to soulseekd, e.g. .\scripts\dev.ps1 --demo

[CmdletBinding()]
param(
  [Parameter(ValueFromRemainingArguments = $true)]
  [string[]]$SoulseekArgs
)

$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot
Set-Location $root

if (-not $SoulseekArgs -or $SoulseekArgs.Count -eq 0) {
  $config = Join-Path $root 'config.yaml'
  if (-not (Test-Path $config)) {
    Write-Error "config.yaml not found. Copy config.example.yaml to config.yaml, or run: .\scripts\dev.ps1 --demo"
  }
  $SoulseekArgs = @('--config', 'config.yaml')
}

$listeners = @(Get-NetTCPConnection -LocalPort 8842 -State Listen -ErrorAction SilentlyContinue |
  Select-Object -ExpandProperty OwningProcess -Unique)
foreach ($procId in $listeners) {
  if ($procId -and $procId -gt 0) {
    Write-Host "Stopping process $procId on port 8842"
    Stop-Process -Id $procId -Force -ErrorAction SilentlyContinue
  }
}

Write-Host 'Building web UI…'
Push-Location (Join-Path $root 'web')
try {
  if (-not (Test-Path 'node_modules')) { npm ci }
  npm run build
} finally {
  Pop-Location
}

Write-Host "Starting soulseekd ($($SoulseekArgs -join ' '))…"
Write-Host 'Open http://127.0.0.1:8842 and refresh the tab (normal reload is enough).'
& go run ./cmd/soulseekd @SoulseekArgs
