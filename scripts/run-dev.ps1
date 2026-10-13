$ErrorActionPreference = "Stop"
$Root = Split-Path -Parent (Split-Path -Parent $MyInvocation.MyCommand.Path)
Set-Location $Root

if (-not (Get-Command wsl.exe -ErrorAction SilentlyContinue)) {
  throw "WSL is required for the Go and Console development environment."
}

$WslPath = & wsl.exe --exec wslpath -a -u $Root
if ($LASTEXITCODE -ne 0 -or -not $WslPath) {
  throw "Unable to resolve the project path in WSL."
}
$WslRoot = ($WslPath | Select-Object -First 1).Trim()

& wsl.exe --cd $WslRoot --exec bash -lc 'exec bash scripts/run-dev.sh'
# Ctrl+C is reported by WSL/bash as 2 or 130 after the child processes stop.
if ($LASTEXITCODE -notin @(0, 2, 130)) { throw "Development services stopped with exit code $LASTEXITCODE." }
