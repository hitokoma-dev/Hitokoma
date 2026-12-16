# Installs hitokoma for Windows:
#
#   irm https://github.com/hitokoma-dev/Hitokoma/releases/latest/download/install.ps1 | iex
#
# It downloads the release's build for this machine, checks it against the release's
# checksums, puts hitokoma.exe in %LOCALAPPDATA%\Programs\hitokoma and adds that folder
# to your PATH. Nothing else is touched.
#
#   $env:HITOKOMA_VERSION      a release to install, such as v0.1.0; the latest when unset
#   $env:HITOKOMA_INSTALL_DIR  where to put it
#   $env:HITOKOMA_REPO_URL     where the releases are, for testing the installer
#
# It runs in the PowerShell that comes with Windows (5.1) and in PowerShell 7.
$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'

$repo = if ($env:HITOKOMA_REPO_URL) { $env:HITOKOMA_REPO_URL.TrimEnd('/') } else { 'https://github.com/hitokoma-dev/Hitokoma' }
$dir = if ($env:HITOKOMA_INSTALL_DIR) { $env:HITOKOMA_INSTALL_DIR } else { Join-Path $env:LOCALAPPDATA 'Programs\hitokoma' }

$arch = switch ($env:PROCESSOR_ARCHITECTURE) {
  'AMD64' { 'amd64' }
  'ARM64' { 'arm64' }
  default { throw "There's no build for $($env:PROCESSOR_ARCHITECTURE): go install github.com/hitokoma-dev/hitokoma/cmd/hitokoma@latest" }
}

# One release, named once: the archive and the checksums must come from the same one,
# so "latest" is settled to a version before anything is downloaded.
$version = $env:HITOKOMA_VERSION
if (-not $version) {
  $response = Invoke-WebRequest -Uri "$repo/releases/latest" -Method Head -UseBasicParsing
  # Where the request ended up, after GitHub sent it on to the release. The two
  # PowerShells keep that in different places.
  $landed = $response.BaseResponse.ResponseUri
  if (-not $landed) { $landed = $response.BaseResponse.RequestMessage.RequestUri }
  $latest = $landed.AbsoluteUri
  $version = $latest.Substring($latest.LastIndexOf('/') + 1)
  if ($version -notmatch '^v[0-9]') { throw "Couldn't tell the latest release from $latest" }
}
$base = "$repo/releases/download/$version"

$archive = "hitokoma_windows_$arch.zip"
$tmp = Join-Path ([IO.Path]::GetTempPath()) ("hitokoma-" + [Guid]::NewGuid())
New-Item -ItemType Directory -Path $tmp | Out-Null
try {
  Write-Host "Downloading $archive from $base"
  Invoke-WebRequest -Uri "$base/$archive" -OutFile (Join-Path $tmp $archive) -UseBasicParsing
  Invoke-WebRequest -Uri "$base/checksums.txt" -OutFile (Join-Path $tmp 'checksums.txt') -UseBasicParsing

  # Checked before anything is unpacked or replaced.
  $line = Get-Content (Join-Path $tmp 'checksums.txt') | Where-Object { ($_ -split '\s+')[1] -eq $archive } | Select-Object -First 1
  if (-not $line) { throw "checksums.txt doesn't list $archive" }
  $want = ($line -split '\s+')[0].ToLower()
  $got = (Get-FileHash -Algorithm SHA256 (Join-Path $tmp $archive)).Hash.ToLower()
  if ($got -ne $want) { throw "The download doesn't match its checksum (got $got, want $want): nothing was installed" }

  Expand-Archive -Path (Join-Path $tmp $archive) -DestinationPath $tmp -Force
  New-Item -ItemType Directory -Path $dir -Force | Out-Null
  # Windows won't overwrite a program that's running, but lets it be renamed: a hub that's
  # up keeps running the old one until it's restarted.
  $target = Join-Path $dir 'hitokoma.exe'
  $old = Join-Path $dir 'hitokoma.old.exe'
  Remove-Item $old -Force -ErrorAction SilentlyContinue
  if (Test-Path $target) { Rename-Item $target $old -Force }
  Copy-Item (Join-Path $tmp 'hitokoma.exe') $target -Force
  Remove-Item $old -Force -ErrorAction SilentlyContinue
} finally {
  Remove-Item -Recurse -Force $tmp -ErrorAction SilentlyContinue
}

$exe = Join-Path $dir 'hitokoma.exe'
Write-Host ''
Write-Host "Installed $(& $exe version) in $dir"

# On PATH for new terminals, and for this one.
$userPath = [string][Environment]::GetEnvironmentVariable('Path', 'User')  # empty when there's none
if (($userPath -split ';') -notcontains $dir) {
  [Environment]::SetEnvironmentVariable('Path', (($userPath.TrimEnd(';') + ';' + $dir).TrimStart(';')), 'User')
  Write-Host "Added $dir to your PATH, for terminals you open from now on."
}
if (($env:Path -split ';') -notcontains $dir) { $env:Path = "$env:Path;$dir" }

Write-Host ''
Write-Host 'Start it and connect your assistant:  hitokoma setup'
