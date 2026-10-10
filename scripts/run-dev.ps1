$ErrorActionPreference = "Stop"
$Root = Split-Path -Parent (Split-Path -Parent $MyInvocation.MyCommand.Path)
Set-Location $Root

if (-not (Get-Command npm -ErrorAction SilentlyContinue)) {
  throw "npm is required. Install Node.js or run scripts/run-dev.sh inside WSL."
}

& npm run dev:all
if ($LASTEXITCODE -ne 0) { throw "Development services stopped with exit code $LASTEXITCODE." }
