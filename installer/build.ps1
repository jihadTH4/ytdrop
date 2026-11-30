# Builds dist\YTDrop-Setup.exe from dist\YTDrop.exe with Inno Setup (installed on the fly if missing).
param([Parameter(Mandatory)][string]$Version)
$ErrorActionPreference = "Stop"
$iscc = Join-Path ${env:ProgramFiles(x86)} "Inno Setup 6\ISCC.exe"
if (-not (Test-Path $iscc)) {
  choco install innosetup -y --no-progress | Out-Null
}
if (-not (Test-Path $iscc)) { throw "Inno Setup was not found" }
$ar = Join-Path (Split-Path $iscc) "Languages\Arabic.isl"
Write-Host "Inno Setup: $iscc  (Arabic language file present: $(Test-Path $ar))"
& $iscc "/DAppVersion=$Version" "$PSScriptRoot\ytdrop.iss"
if ($LASTEXITCODE -ne 0) { throw "ISCC failed with exit code $LASTEXITCODE" }
Get-Item "$PSScriptRoot\..\dist\YTDrop-Setup.exe" | Format-List Name, Length
