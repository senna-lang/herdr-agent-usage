# Windows counterpart of ensure-binary.sh: provision bin\usagebar.exe.
#
#   --in-tree  Guarantee THIS checkout carries bin\usagebar.exe. Used by the
#              herdr-plugin.toml [[build]] hook on every `herdr plugin install`
#              and GitHub-managed `herdr plugin update`, which start from a fresh
#              checkout without the gitignored binary. $env:USAGEBAR_BIN and a
#              usagebar.exe on PATH deliberately do NOT satisfy this mode (see
#              ensure-binary.sh and issue #48).
#   --build [OUTPUT]
#              Always compile from source and fail hard.
#   (default)  Ensure usagebar is resolvable: $env:USAGEBAR_BIN ->
#              bin\usagebar.exe -> usagebar.exe on PATH, as on macOS/Linux.
#
# On Windows the manifest runs bin\usagebar.exe directly for every other entry
# (Herdr resolves "bin/usagebar" through PATHEXT), so this is the only script.
#
# Build-or-download modes compile with the local Go toolchain (1.26 or later)
# and fall back to the prebuilt binary of this checkout's exact release
# (usagebar-windows-<arch>.exe). It reaches bin\usagebar.exe only after its
# SHA-256 matches the same release's SHA256SUMS and it runs `version`.
# The tag is v<version> from herdr-plugin.toml. gh and the HTTPS fallback both
# use $releaseRepo, whose value includes the public host, so a configured
# GH_HOST cannot redirect the download. There is no latest fallback. A tag
# that does not publish both the exe and SHA256SUMS is not installed.
# Staging happens in bin\.usagebar-download.<random>, removed on every path
# this script controls; a forcibly killed install can leave one behind, which
# is never removed automatically (delete it by hand when no install runs).
# Continue, not Stop: in Windows PowerShell 5.1 a native command's redirected
# stderr would otherwise become a terminating error. Every step checks its
# own result instead.
$ErrorActionPreference = 'Continue'
$root = Split-Path -Parent $PSScriptRoot
# HOST/OWNER/REPO. gh --repo treats a leading host as explicit. The HTTPS
# fallback is the same value under https://, the normal public URL.
$releaseRepo = 'github.com/senna-lang/herdr-agent-usage'
$target = Join-Path $root 'bin\usagebar.exe'

$version = $null
foreach ($line in Get-Content -LiteralPath (Join-Path $root 'herdr-plugin.toml')) {
  if ($line -match '^version = "([^"]+)"') { $version = $Matches[1]; break }
}

function Write-Err([string]$message) { [Console]::Error.WriteLine($message) }

function Get-ReleaseAssetName {
  $arch = if ($env:PROCESSOR_ARCHITEW6432) { $env:PROCESSOR_ARCHITEW6432 } else { $env:PROCESSOR_ARCHITECTURE }
  switch ($arch) {
    'AMD64' { return 'usagebar-windows-amd64.exe' }
    'ARM64' { return 'usagebar-windows-arm64.exe' }
    default { return $null }
  }
}

function Invoke-Build([string]$output) {
  if (-not (Get-Command go -CommandType Application -ErrorAction SilentlyContinue)) { return $false }
  Write-Err "usagebar: building $output with go..."
  New-Item -ItemType Directory -Force -Path (Split-Path -Parent $output) | Out-Null
  Push-Location $root
  try {
    & go build -o $output ./cmd/usagebar | Out-Host
    return ($LASTEXITCODE -eq 0)
  } finally {
    Pop-Location
  }
}

# Download one asset of release $tag to $dest; leaves no partial file on failure.
function Get-ReleaseAsset([string]$tag, [string]$asset, [string]$dest) {
  try {
    if (Get-Command gh -CommandType Application -ErrorAction SilentlyContinue) {
      & gh release download $tag --repo $releaseRepo --pattern $asset -O $dest 2>$null
      if ($LASTEXITCODE -eq 0 -and (Test-Path -LiteralPath $dest)) { return $true }
    }
    $url = "https://$releaseRepo/releases/download/$tag/$asset"
    if (Get-Command curl.exe -CommandType Application -ErrorAction SilentlyContinue) {
      & curl.exe -fsSL $url -o $dest
      if ($LASTEXITCODE -eq 0) { return $true }
    } else {
      [Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12
      Invoke-WebRequest -UseBasicParsing -Uri $url -OutFile $dest -ErrorAction Stop
      return $true
    }
  } catch { }
  Remove-Item -LiteralPath $dest -Force -ErrorAction SilentlyContinue
  return $false
}

# The lowercase digest SHA256SUMS records for exactly $name, or $null.
# SHA-256 through .NET rather than Get-FileHash: Windows PowerShell 5.1 started
# from a PowerShell 7 session inherits its PSModulePath and cannot autoload
# Microsoft.PowerShell.Utility, so Get-FileHash may not exist.
function Get-Sha256([string]$path) {
  $stream = [System.IO.File]::OpenRead($path)
  try {
    $sha = [System.Security.Cryptography.SHA256]::Create()
    try { return (-join ($sha.ComputeHash($stream) | ForEach-Object { $_.ToString('x2') })) } finally { $sha.Dispose() }
  } finally {
    $stream.Dispose()
  }
}

function Get-ExpectedSha256([string]$sums, [string]$name) {
  $records = @()
  foreach ($line in Get-Content -LiteralPath $sums) {
    if ($line -match '^([0-9A-Fa-f]{64}) [ *](.+)$' -and $Matches[2] -ceq $name) {
      $records += $Matches[1].ToLowerInvariant()
    } elseif ($line -match "[ *]$([regex]::Escape($name))$") {
      Write-Err "usagebar: SHA256SUMS has a malformed record for $name."
      return $null
    }
  }
  if ($records.Count -ne 1) {
    Write-Err "usagebar: SHA256SUMS must contain exactly one record for $name (found $($records.Count))."
    return $null
  }
  return $records[0]
}

function Install-ReleaseBinary {
  $asset = Get-ReleaseAssetName
  if (-not $asset) { Write-Err 'usagebar: no prebuilt release binary for this platform.'; return $false }
  if (-not $version) { Write-Err 'usagebar: herdr-plugin.toml has no version, so no release can be selected.'; return $false }
  $tag = "v$version"
  $stage = Join-Path $root ("bin\.usagebar-download." + [guid]::NewGuid().ToString('N'))
  New-Item -ItemType Directory -Force -Path $stage | Out-Null
  try {
    Write-Err "usagebar: downloading prebuilt binary ($asset from $tag)..."
    $file = Join-Path $stage $asset
    $sums = Join-Path $stage 'SHA256SUMS'
    if (-not (Get-ReleaseAsset $tag $asset $file)) { Write-Err "usagebar: release $tag does not publish $asset."; return $false }
    if (-not (Get-ReleaseAsset $tag 'SHA256SUMS' $sums)) { Write-Err "usagebar: release $tag does not publish SHA256SUMS to verify $asset."; return $false }
    $expected = Get-ExpectedSha256 $sums $asset
    if (-not $expected) { return $false }
    $actual = Get-Sha256 $file
    if ($actual -ne $expected) { Write-Err "usagebar: $asset from release $tag does not match SHA256SUMS; not installing it."; return $false }
    & $file version *> $null
    if ($LASTEXITCODE -ne 0) { Write-Err "usagebar: verified $asset does not run on this machine; not installing it."; return $false }
    # Windows locks a running executable (the limits pane and the idle watcher
    # keep bin\usagebar.exe open) but allows renaming it, as go build does.
    if (Test-Path -LiteralPath $target) {
      $old = "$target~"
      Remove-Item -LiteralPath $old -Force -ErrorAction SilentlyContinue
      Move-Item -LiteralPath $target -Destination $old -Force -ErrorAction Stop
    }
    Move-Item -LiteralPath $file -Destination $target -ErrorAction Stop
    return $true
  } catch {
    Write-Err "usagebar: download failed: $($_.Exception.Message)"
    return $false
  } finally {
    Remove-Item -LiteralPath $stage -Recurse -Force -ErrorAction SilentlyContinue
  }
}

# Go first; the exact-tag prebuilt binary only when the source build fails.
function Install-Binary {
  if (Invoke-Build $target) { return 0 }
  if (Install-ReleaseBinary) { Write-Err 'usagebar: prebuilt binary installed to bin\usagebar.exe'; return 0 }
  Write-Err 'usagebar: could not build or download the usagebar binary.'
  Write-Err 'Fix one of:'
  Write-Err '  - install Go 1.26 or later (https://go.dev/dl/), then from the plugin root run:'
  Write-Err '      powershell.exe -NoProfile -NonInteractive -ExecutionPolicy Bypass -File bin\ensure-binary.ps1 --build'
  Write-Err "  - install an explicit ref whose release publishes the Windows exe and SHA256SUMS. This checkout selects v$version exactly. There is no fallback to latest."
  Write-Err '    That ref avoids Go only when both files are published and they verify.'
  return 127
}

function Test-Resolvable {
  if ($env:USAGEBAR_BIN -and (Test-Path -LiteralPath $env:USAGEBAR_BIN -PathType Leaf)) { return $true }
  if (Test-Path -LiteralPath $target -PathType Leaf) { return $true }
  return [bool](Get-Command usagebar.exe -CommandType Application -ErrorAction SilentlyContinue)
}

# Herdr runs "bin/usagebar" and tries that exact path before PATHEXT, so an
# extensionless bin\usagebar (make build or ensure-binary.sh run from Git Bash)
# would shadow bin\usagebar.exe and fail with "not a valid Win32 application".
$shadow = Join-Path $root 'bin\usagebar'
if (Test-Path -LiteralPath $shadow -PathType Leaf) {
  Write-Err 'usagebar: removing bin\usagebar, which would shadow bin\usagebar.exe on Windows'
  Remove-Item -LiteralPath $shadow -Force -ErrorAction SilentlyContinue
}

$mode = if ($args.Count -gt 0) { $args[0] } else { '' }
switch ($mode) {
  '--in-tree' {
    if (-not (Test-Path -LiteralPath $target -PathType Leaf)) { exit (Install-Binary) }
    exit 0
  }
  '--build' {
    $output = if ($args.Count -gt 1) { $args[1] } else { $target }
    if (-not (Invoke-Build $output)) {
      Write-Err 'usagebar: go build failed (install Go 1.26 or later: https://go.dev/dl/)'
      exit 1
    }
    exit 0
  }
  '' {
    if (-not (Test-Resolvable)) { exit (Install-Binary) }
    exit 0
  }
  default {
    Write-Err 'usage: ensure-binary.ps1 [--in-tree|--build [OUTPUT]]'
    exit 2
  }
}
