# Build the sekawan CLI into .\bin. Requires Go 1.24 or newer.
$ErrorActionPreference = "Stop"
Set-Location (Join-Path $PSScriptRoot "..")

if (-not (Get-Command go -ErrorAction SilentlyContinue)) {
    Write-Error "Go is not installed. Install it from https://go.dev/dl/ (or: winget install GoLang.Go) and run this script again."
    exit 1
}

Write-Host "Using $(go version)"
go mod download
if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
New-Item -ItemType Directory -Force bin | Out-Null
$env:CGO_ENABLED = "0"
go build -trimpath -o bin\sekawan.exe .\cmd\sekawan
if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
.\bin\sekawan.exe version
Write-Host "Installed: $((Resolve-Path bin\sekawan.exe).Path)"
