# Installs diskwise for the current Windows user. To remove it, delete the
# folder %LOCALAPPDATA%\Programs\diskwise.
$ErrorActionPreference = 'Stop'

$repo = 'cristiansteib/diskwise'
$dir = Join-Path $env:LOCALAPPDATA 'Programs\diskwise'
$arch = if ($env:PROCESSOR_ARCHITECTURE -eq 'ARM64') { 'arm64' } else { 'amd64' }
$file = "diskwise_windows_$arch.zip"

if (-not (Get-Command gh -ErrorAction SilentlyContinue)) {
    throw 'Install the GitHub CLI first: winget install GitHub.cli'
}
gh auth status *> $null
if ($LASTEXITCODE -ne 0) { throw 'Log in first: gh auth login' }

$tmp = Join-Path ([IO.Path]::GetTempPath()) ([Guid]::NewGuid())
New-Item -ItemType Directory $tmp | Out-Null
try {
    gh release download -R $repo -D $tmp -p $file -p checksums.txt
    if ($LASTEXITCODE -ne 0) { throw 'The download failed.' }
    $line = Get-Content (Join-Path $tmp 'checksums.txt') | Where-Object { $_ -like "*  $file" }
    $got = (Get-FileHash (Join-Path $tmp $file) -Algorithm SHA256).Hash
    if (-not $line -or ($line -split ' ')[0] -ne $got) { throw 'The download is damaged (checksum).' }
    Expand-Archive (Join-Path $tmp $file) (Join-Path $tmp 'out')
    New-Item -ItemType Directory -Force $dir | Out-Null
    Copy-Item (Join-Path $tmp 'out\diskwise.exe') $dir -Force
} finally {
    Remove-Item -Recurse -Force $tmp
}

$path = [Environment]::GetEnvironmentVariable('Path', 'User')
if (($path -split ';') -notcontains $dir) {
    [Environment]::SetEnvironmentVariable('Path', "$path;$dir".TrimStart(';'), 'User')
    Write-Host 'Open a new terminal to use diskwise.'
}
$env:Path += ";$dir"
Write-Host "Installed $(& (Join-Path $dir 'diskwise.exe') version) in $dir"
