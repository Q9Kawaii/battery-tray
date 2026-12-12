$ErrorActionPreference = 'Stop'
Set-Location $PSScriptRoot

if (-not $env:VERSION) { $env:VERSION = 'dev' }
$env:GOOS = 'windows'
$env:GOARCH = 'amd64'
$env:CGO_ENABLED = '0'

New-Item -ItemType Directory -Force dist | Out-Null
go build -trimpath -ldflags "-s -w -H windowsgui -X main.version=$env:VERSION" -o dist\BatteryTray.exe .
if ($LASTEXITCODE -ne 0) { throw 'go build failed' }
Write-Host ("Built dist\BatteryTray.exe ({0:N0} bytes)" -f (Get-Item dist\BatteryTray.exe).Length)
