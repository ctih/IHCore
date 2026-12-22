<#
.SYNOPSIS
  Byte-clean deploy of ihcd to an IHC controller from Windows, then run install.sh.

.DESCRIPTION
  Transfers the ARMv5 binary to the box WITHOUT corrupting it, stages install.sh,
  and runs it. Use this instead of `powershell -File deploy.ps1 ...`, which
  PREPENDS a UTF-8 BOM to piped output and produces a broken ELF -> the watchdog
  reboots the unit to stock. This script pipes raw bytes via cmd/ssh and verifies
  an md5 on the box before anything is launched.

.EXAMPLE
  # Over USB (the controller is always 10.18.93.2 there):
  .\push.ps1 -TargetHost 10.18.93.2 -BinPath ..\bin\ihcd

  # Over the LAN, with a first configuration:
  .\push.ps1 -TargetHost <address> -BinPath ..\bin\ihcd -SeedConfig .\ihc.conf

  # Fixed WiFi driver only (takes effect at the next reboot):
  .\push.ps1 -TargetHost 10.18.93.2 -WifiDriver ..\docs\kernel-abi\8188eu.ko

  # wpa_supplicant 2.11 (dir holding wpa_supplicant + wpa_cli; used from the next WiFi reconnect):
  .\push.ps1 -TargetHost 10.18.93.2 -Supplicant ..\docs\wpa_supplicant
#>
[CmdletBinding()]
param(
  [Parameter(Mandatory)] [string] $TargetHost,
  [string] $BinPath,                          # ihcd binary (omit to push only the WiFi driver)
  [string] $WifiDriver,                       # optional: fixed 8188eu.ko -> install-wifi-driver.sh
  [switch] $WifiDriverForce,                  # accept a rebuild whose md5 differs from the reference
  [string] $Supplicant,                       # optional: dir with wpa_supplicant + wpa_cli -> install-wpa-supplicant.sh
  [string] $User = "lk",
  # SSH key for the box; or set IHC_SSH_KEY / IHC_KNOWN_HOSTS once.
  [string] $KeyPath     = $(if ($env:IHC_SSH_KEY) { $env:IHC_SSH_KEY } else { "$HOME\.ssh\ihc_key" }),
  [string] $KnownHosts  = $(if ($env:IHC_KNOWN_HOSTS) { $env:IHC_KNOWN_HOSTS } else { "$HOME\.ssh\known_hosts" }),
  [string] $SeedConfig,                       # optional: local ihc.conf to seed (only if none on box)
  [string] $DriversDir,                       # optional: local dir of *.ko to keep
  [string] $Storage = "/mnt/fsuser-1/utcs/controller/storage",
  [string] $Staging = "/tmp/ihc-install"
)
$ErrorActionPreference = "Stop"

$sshOpts = @(
  "-i", $KeyPath,
  "-o", "MACs=+hmac-sha1",
  "-o", "PubkeyAcceptedAlgorithms=+ssh-rsa",
  "-o", "HostKeyAlgorithms=+ssh-rsa",
  "-o", "BatchMode=yes",
  "-o", "StrictHostKeyChecking=no",
  "-o", "UserKnownHostsFile=$KnownHosts",
  "-o", "ConnectTimeout=10"
)
$remote = "$User@$TargetHost"
$optStr = ($sshOpts -join ' ')

function Invoke-Remote([string]$cmd) {
  # Prepend PATH: non-interactive ssh on the box has a minimal PATH.
  $full = "export PATH=/sbin:/usr/sbin:/bin:/usr/bin:`$PATH; $cmd"
  & ssh @sshOpts $remote $full
  if ($LASTEXITCODE -ne 0) { throw "remote command failed ($LASTEXITCODE): $cmd" }
}
function Copy-RawToBox([string]$local, [string]$dest) {
  # Raw byte pipe — no BOM, no CRLF translation. cmd handles the stdin redirect.
  cmd /c "ssh $optStr $remote `"cat > $dest`" < `"$local`""
  if ($LASTEXITCODE -ne 0) { throw "transfer failed ($LASTEXITCODE): $local -> $dest" }
}
function Copy-TextToBox([string]$local, [string]$dest) {
  # Strip CR so shell scripts run on the box; write a clean temp, then raw-pipe it.
  $tmp = [System.IO.Path]::GetTempFileName()
  $txt = [System.IO.File]::ReadAllText($local) -replace "`r", ""
  [System.IO.File]::WriteAllText($tmp, $txt, (New-Object System.Text.UTF8Encoding($false)))
  try { Copy-RawToBox $tmp $dest } finally { Remove-Item $tmp -Force }
}

if (-not $BinPath -and -not $WifiDriver -and -not $Supplicant) { throw "nothing to push: give -BinPath, -WifiDriver and/or -Supplicant" }
if ($Supplicant -and -not ((Test-Path "$Supplicant\wpa_supplicant") -and (Test-Path "$Supplicant\wpa_cli"))) { throw "wpa_supplicant/wpa_cli not found in: $Supplicant" }
if ($BinPath -and -not (Test-Path $BinPath)) { throw "binary not found: $BinPath" }
if ($WifiDriver -and -not (Test-Path $WifiDriver)) { throw "WiFi driver not found: $WifiDriver" }
Write-Host "Target : $remote" -ForegroundColor Cyan
if ($BinPath) {
  $md5 = (Get-FileHash -Algorithm MD5 $BinPath).Hash.ToLower()
  Write-Host "Binary : $BinPath ($md5)" -ForegroundColor Cyan
}
if ($WifiDriver) {
  Write-Host "WiFi   : $WifiDriver ($((Get-FileHash -Algorithm MD5 $WifiDriver).Hash.ToLower()))" -ForegroundColor Cyan
}
# IHC_LIVE_HOSTS: comma-separated addresses of controllers in daily use.
if (($env:IHC_LIVE_HOSTS -split "\s*,\s*") -contains $TargetHost) {
  Write-Host "*** $TargetHost IS IN DAILY USE *** Ctrl+C now to abort." -ForegroundColor Yellow
  Start-Sleep -Seconds 4
}

Invoke-Remote "rm -rf $Staging; mkdir -p $Staging/drivers"

if ($BinPath) {
  Copy-RawToBox  $BinPath "$Staging/ihcd"
  $md5 | Out-File -FilePath "$env:TEMP\ihcd.md5" -Encoding ascii -NoNewline
  Copy-RawToBox  "$env:TEMP\ihcd.md5" "$Staging/ihcd.md5"
  $installSh = Join-Path $PSScriptRoot "install.sh"
  Copy-TextToBox $installSh "$Staging/install.sh"
  if ($SeedConfig) { Copy-TextToBox $SeedConfig "$Staging/ihc.conf" }
  if ($DriversDir) { Get-ChildItem "$DriversDir\*.ko" | ForEach-Object { Copy-RawToBox $_.FullName "$Staging/drivers/$($_.Name)" } }

  Write-Host "Running installer on the box..." -ForegroundColor Cyan
  Invoke-Remote "IHC_STORAGE='$Storage' sh $Staging/install.sh $Staging"
}

if ($WifiDriver) {
  # The WiFi driver lives on the rootfs and is loaded by udev at boot; the installer
  # verifies it (vermagic/srcversion/md5), backs up the stock one to flash and swaps
  # the file. It never touches the running driver: activation is at the next reboot.
  Copy-RawToBox  $WifiDriver "$Staging/8188eu.ko"
  Copy-TextToBox (Join-Path $PSScriptRoot "install-wifi-driver.sh") "$Staging/install-wifi-driver.sh"
  $force = if ($WifiDriverForce) { "--force " } else { "" }
  Write-Host "Installing the fixed WiFi driver on the box..." -ForegroundColor Cyan
  Invoke-Remote "sh $Staging/install-wifi-driver.sh $force$Staging"
  Write-Host "WiFi driver staged for the next reboot." -ForegroundColor Yellow
}

if ($Supplicant) {
  # Static binaries on the user partition; ihcd prefers them over the stock
  # /usr/sbin/wpa_supplicant (v0.6.9) from its next WiFi (re)connect.
  Copy-RawToBox  "$Supplicant\wpa_supplicant" "$Staging/wpa_supplicant"
  Copy-RawToBox  "$Supplicant\wpa_cli" "$Staging/wpa_cli"
  Copy-TextToBox (Join-Path $PSScriptRoot "install-wpa-supplicant.sh") "$Staging/install-wpa-supplicant.sh"
  Write-Host "Installing wpa_supplicant 2.11 on the box..." -ForegroundColor Cyan
  Invoke-Remote "sh $Staging/install-wpa-supplicant.sh $Staging"
}
Write-Host "Done." -ForegroundColor Green
