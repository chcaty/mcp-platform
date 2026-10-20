[CmdletBinding()]
param(
  [string]$Tag = (Get-Date -Format "yyyyMMddHHmmss"),
  [Alias("Prefix")]
  [string]$ImagePrefix = "mcp-platform",
  [string]$EnvFile = "",
  [string[]]$Service = @(),
  [switch]$DryRun
)

$ErrorActionPreference = "Stop"
$Root = Split-Path -Parent (Split-Path -Parent $MyInvocation.MyCommand.Path)
$ComposeFile = Join-Path $Root "deploy/docker/compose.yaml"

if (-not (Get-Command docker -ErrorAction SilentlyContinue)) {
  throw "Docker CLI was not found. Install and start Docker Desktop, then reopen PowerShell."
}

if ([string]::IsNullOrWhiteSpace($EnvFile)) {
  $configuredEnv = Join-Path $Root "deploy/docker/.env"
  $exampleEnv = Join-Path $Root "deploy/docker/.env.example"
  if (Test-Path -LiteralPath $configuredEnv) {
    $EnvFile = $configuredEnv
  } else {
    $EnvFile = $exampleEnv
    Write-Warning "deploy/docker/.env does not exist; building with .env.example. Runtime secrets and FastDB settings are not production-ready."
  }
} elseif (-not [System.IO.Path]::IsPathRooted($EnvFile)) {
  $EnvFile = Join-Path $Root $EnvFile
}

if (-not (Test-Path -LiteralPath $EnvFile)) {
  throw "Docker environment file was not found: $EnvFile"
}

function Read-DotEnv([string]$Path) {
  $values = @{}
  foreach ($line in Get-Content -LiteralPath $Path) {
    $trimmed = $line.Trim()
    if (-not $trimmed -or $trimmed.StartsWith("#")) { continue }
    $separator = $trimmed.IndexOf("=")
    if ($separator -le 0) { continue }
    $name = $trimmed.Substring(0, $separator).Trim()
    $value = $trimmed.Substring($separator + 1).Trim()
    if ($value.Length -ge 2 -and (($value.StartsWith('"') -and $value.EndsWith('"')) -or
        ($value.StartsWith("'") -and $value.EndsWith("'")))) {
      $value = $value.Substring(1, $value.Length - 2)
    }
    $values[$name] = $value
  }
  return $values
}

$runtime = Read-DotEnv $EnvFile
$fastDbNames = @("GATEWAY_FASTDB_SERVICE_URL", "GATEWAY_FASTDB_ACCESS_TOKEN", "GATEWAY_FASTDB_DATABASE")
$configuredFastDb = @($fastDbNames | Where-Object { -not [string]::IsNullOrWhiteSpace($runtime[$_]) })
if ($configuredFastDb.Count -ne 0 -and $configuredFastDb.Count -ne $fastDbNames.Count) {
  $missing = @($fastDbNames | Where-Object { [string]::IsNullOrWhiteSpace($runtime[$_]) }) -join ", "
  throw "Gateway FastDB configuration is incomplete in $EnvFile. Missing: $missing"
}
if ($configuredFastDb.Count -eq $fastDbNames.Count) {
  Write-Host "Gateway FastDB department mapping: configured (access token redacted)."
} else {
  Write-Warning "Gateway FastDB department mapping is disabled: all GATEWAY_FASTDB_* values are empty."
}

foreach ($name in @("INTERNAL_SERVICE_TOKEN", "GATEWAY_CONTROL_TOKEN")) {
  $value = $runtime[$name]
  if ([string]::IsNullOrWhiteSpace($value) -or $value -like "replace-*") {
    Write-Warning "$name is empty or still a placeholder. The image can be built, but deployment is not production-ready."
  }
}

$composeArguments = @("compose", "--env-file", $EnvFile, "-f", $ComposeFile, "build") + $Service
Write-Host "Building image tag: $ImagePrefix/manager-go:$Tag and $ImagePrefix/gateway-go:$Tag"
Write-Host "docker $($composeArguments -join ' ')"
if ($DryRun) { return }

$previousTag = $env:IMAGE_TAG
$previousPrefix = $env:IMAGE_PREFIX
try {
  $env:IMAGE_TAG = $Tag
  $env:IMAGE_PREFIX = $ImagePrefix
  Push-Location $Root
  try {
    & docker @composeArguments
    if ($LASTEXITCODE -ne 0) { throw "Docker image build failed with exit code $LASTEXITCODE." }
  } finally {
    Pop-Location
  }
} finally {
  $env:IMAGE_TAG = $previousTag
  $env:IMAGE_PREFIX = $previousPrefix
}

Write-Host "Built images:"
Write-Host "  $ImagePrefix/manager-go:$Tag"
Write-Host "  $ImagePrefix/gateway-go:$Tag"
