# Update whatsmeow and rebuild sekawan.
#
#   .\scripts\update-whatsmeow.ps1          # latest upstream (go.mau.fi/whatsmeow)
#   .\scripts\update-whatsmeow.ps1 -Fork    # use the backup fork instead of upstream
#
# Upstream is tried first; if it cannot be fetched, the backup fork is cloned
# into third_party\whatsmeow and wired in with a go.mod replace directive.
# If the new version does not build, go.mod/go.sum are restored.
param([switch]$Fork)
Set-Location (Join-Path $PSScriptRoot "..")
$forkUrl = if ($env:SEKAWAN_WHATSMEOW_FORK) { $env:SEKAWAN_WHATSMEOW_FORK } else { "https://github.com/Cloud-Dark/whatsmeow" }
$bin = "bin\sekawan.exe"
if (Test-Path $bin) { & $bin stop | Out-Null }

Copy-Item go.mod go.mod.bak -Force
Copy-Item go.sum go.sum.bak -Force

function Restore-Backup {
    Move-Item go.mod.bak go.mod -Force
    Move-Item go.sum.bak go.sum -Force
}

function Use-Fork {
    Write-Host "Using backup fork: $forkUrl"
    if (Test-Path third_party\whatsmeow\.git) {
        git -C third_party/whatsmeow pull --ff-only
    } else {
        New-Item -ItemType Directory -Force third_party | Out-Null
        git clone --depth 1 $forkUrl third_party/whatsmeow
    }
    if ($LASTEXITCODE -ne 0) { return $false }
    go mod edit -replace go.mau.fi/whatsmeow=./third_party/whatsmeow
    go mod tidy
    return ($LASTEXITCODE -eq 0)
}

function Use-Upstream {
    Write-Host "Fetching latest upstream whatsmeow"
    go mod edit -dropreplace go.mau.fi/whatsmeow
    go get go.mau.fi/whatsmeow@latest
    if ($LASTEXITCODE -ne 0) { return $false }
    go mod tidy
    return ($LASTEXITCODE -eq 0)
}

$ok = if ($Fork) { Use-Fork } else { (Use-Upstream) -or (Use-Fork) }
if (-not $ok) {
    Write-Error "Could not fetch whatsmeow (upstream and fork both failed)."
    Restore-Backup
    exit 1
}

New-Item -ItemType Directory -Force bin | Out-Null
$env:CGO_ENABLED = "0"
go build -trimpath -o $bin .\cmd\sekawan
$built = ($LASTEXITCODE -eq 0)
if ($built) { go test ./...; $built = ($LASTEXITCODE -eq 0) }
if ($built) {
    Remove-Item go.mod.bak, go.sum.bak -Force
    & $bin version
    Write-Host "Update OK. Start again with: $bin start"
} else {
    Write-Warning "New whatsmeow does not build against sekawan. Restoring previous go.mod/go.sum."
    Write-Warning "See AGENTS.md > 'When whatsmeow changes its API' to adapt cmd/sekawan."
    Restore-Backup
    go build -trimpath -o $bin .\cmd\sekawan
    exit 2
}
