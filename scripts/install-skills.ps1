# Copy the Sekawan skills into a skills directory so they can be used as
# slash commands (for example /sekawan-summarize).
#
# Usage: powershell -ExecutionPolicy Bypass -File scripts\install-skills.ps1 [-Target <dir>]
# Default target: $HOME\.claude\skills (Claude Code user skills).
param(
    [string]$Target = (Join-Path $HOME ".claude\skills")
)
$ErrorActionPreference = "Stop"

$repoDir = Split-Path -Parent $PSScriptRoot
New-Item -ItemType Directory -Force -Path $Target | Out-Null

$count = 0
Get-ChildItem -Directory (Join-Path $repoDir "skills") | ForEach-Object {
    $src = Join-Path $_.FullName "SKILL.md"
    if (Test-Path $src) {
        $dest = Join-Path $Target $_.Name
        New-Item -ItemType Directory -Force -Path $dest | Out-Null
        Copy-Item $src (Join-Path $dest "SKILL.md") -Force
        Write-Host "installed $($_.Name) -> $dest"
        $count++
    }
}
Write-Host "$count skills installed in $Target"
