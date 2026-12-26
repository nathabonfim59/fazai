#!/usr/bin/env pwsh
#Requires -Version 7.0
# Builds the Windows release binary: pure Go (GOOS=windows, CGO_ENABLED=0), -trimpath so no local
# file path (C:\Users\<name>\...) is written into it, and -s -w to drop the symbol and DWARF tables.
# Needs PowerShell 7 or later (pwsh), not Windows PowerShell 5.1.
#
# It also builds fazai-voice.exe, the program behind the local voice model, and puts it beside the
# binary with its third-party notices: fazai looks for it there. That needs Rust and Microsoft's C++
# build tools. -NoVoice leaves it out; then the local voice doesn't work, and fazai says so.
#
# The browser extension's files go into an extension folder beside the binary, where
# fazai browser install finds them.
#
# internal/winres first writes the icon, version and manifest into cmd/fazai as a .syso object that
# go build links in. It is removed again, so a later plain go build can't pick up an old version.
#
#   pwsh scripts/windows/build.ps1                                # <checkout>\bin\fazai.exe
#   pwsh scripts/windows/build.ps1 -Out out\fazai.exe -Check      # relative to your location
#   pwsh scripts/windows/build.ps1 -NoVoice                       # needs no Rust
#
# -Check also fails when the checkout or the module cache path is still embedded, whatever its
# case or slashes; in fazai-voice.exe, also your home and cargo's folder. The caller's location and
# environment are restored on every path, failures included.
#
# From PR #3 (5273379).
[CmdletBinding()]
param(
    [string]$Out,
    [switch]$Check,
    [switch]$NoVoice
)
Set-StrictMode -Version 3.0
$ErrorActionPreference = 'Stop'

# The version ends up inside the -ldflags argument, so anything beyond a plain describe string
# (spaces, quotes, '=') could smuggle extra linker flags in.
$versionPattern = '^[0-9A-Za-z][0-9A-Za-z._+-]{0,127}\z'

# The variables this script sets for go and cargo, restored afterwards exactly as the caller had
# them. $null removes one: cargo would take these flags in place of those in voice\.cargo\config.toml.
$buildEnv = [ordered]@{ GOOS = 'windows'; CGO_ENABLED = '0'; RUSTFLAGS = $null; CARGO_ENCODED_RUSTFLAGS = $null }

# Sets a variable, also to a value saved with GetEnvironmentVariable ($null when it was absent). Not
# [Environment]::SetEnvironmentVariable: pwsh binds a $null argument to "", which leaves the
# variable set but empty instead of removing it. $Value is untyped for the same reason.
function Set-EnvValue([string]$Name, $Value) {
    if ($null -eq $Value) {
        if (Test-Path -LiteralPath "Env:$Name") { Remove-Item -LiteralPath "Env:$Name" }
    }
    else {
        Set-Item -LiteralPath "Env:$Name" -Value $Value
    }
}

function Resolve-OutPath([string]$Root, [bool]$Given) {
    $path = Join-Path $Root 'bin\fazai.exe'
    if ($Given) {
        if ([string]::IsNullOrWhiteSpace($Out)) { throw '-Out must name a file' }
        $path = $Out
    }
    $provider = $null
    $drive = $null
    # Relative to the caller's location (not the checkout), like any other command's path argument.
    $full = $ExecutionContext.SessionState.Path.GetUnresolvedProviderPathFromPSPath($path, [ref]$provider, [ref]$drive)
    if ($provider.Name -ne 'FileSystem') { throw "-Out must be a file system path: $path" }
    if ([IO.Path]::GetExtension($full) -ne '.exe') { throw "-Out must end in .exe: $path" }
    if (Test-Path -LiteralPath $full -PathType Container) { throw "-Out is a directory: $full" }
    return $full
}

# Go's answer to one `go env` question.
function Get-GoEnv([string]$Name) {
    $lines = @(& go env $Name)
    if ($LASTEXITCODE -ne 0) { throw "go env $Name failed (exit $LASTEXITCODE)" }
    if ($lines.Count -ne 1 -or [string]::IsNullOrWhiteSpace($lines[0])) { throw "go env $Name printed no value" }
    return "$($lines[0])".Trim()
}

function Get-CargoHome {
    if ($env:CARGO_HOME) { return $env:CARGO_HOME }
    return Join-Path $HOME '.cargo'
}

# Builds fazai-voice for the processor fazai is built for, and returns the program's path.
function Build-Voice([string]$Root) {
    $goarch = Get-GoEnv 'GOARCH'
    $target = @{ amd64 = 'x86_64-pc-windows-msvc'; arm64 = 'aarch64-pc-windows-msvc' }[$goarch]
    if (-not $target) { throw "fazai-voice can't be built for $goarch; -NoVoice builds fazai without it" }
    # The same as the Makefile's: the paths would carry the name of whoever builds it.
    $remap = foreach ($p in @(@((Get-CargoHome), 'cargo'), @($Root, 'fazai'))) {
        if ($p[0].Contains("'")) { throw "cargo can't be given a path with an apostrophe: $($p[0])" }
        "'--remap-path-prefix=$($p[0])=$($p[1])'"
    }
    $targetDir = Join-Path $Root 'voice\target'
    # In its own folder, where cargo finds voice\.cargo\config.toml.
    Push-Location -LiteralPath (Join-Path $Root 'voice') -StackName fazai-voice
    try {
        & cargo build --release --locked --target $target --target-dir $targetDir --config "target.'cfg(all())'.rustflags=[$($remap -join ', ')]" | Out-Host
        if ($LASTEXITCODE -ne 0) { throw "building fazai-voice failed (exit $LASTEXITCODE)" }
    }
    finally { Pop-Location -StackName fazai-voice }
    $exe = Join-Path $targetDir "$target\release\fazai-voice.exe"
    if (-not (Test-Path -LiteralPath $exe -PathType Leaf)) { throw "cargo wrote no program: $exe" }
    & go run ./internal/voicecheck $exe | Out-Host
    if ($LASTEXITCODE -ne 0) { throw "fazai-voice.exe didn't pass its check (exit $LASTEXITCODE)" }
    return $exe
}

function Get-BuildVersion {
    $lines = $null
    $code = 0
    try {
        $lines = @(& git describe --tags --always --dirty 2>$null)
        $code = $LASTEXITCODE
    }
    catch [System.Management.Automation.CommandNotFoundException] {
        $code = -1
    }
    if ($code -ne 0 -or $lines.Count -eq 0) {
        # Same fallback as the Makefile: a tarball or a shallow clone without git still builds.
        Write-Warning "git describe failed (exit $code), building version dev"
        return 'dev'
    }
    if ($lines.Count -ne 1) { throw "git describe printed $($lines.Count) lines, expected one" }
    $version = "$($lines[0])".Trim()
    if ($version -cnotmatch $versionPattern) { throw "git describe printed an unexpected version: $version" }
    return $version
}

# Returns the first of Paths embedded in Bytes, or $null. Go stores paths as UTF-8; both sides use
# / as the separator and compare case-insensitively (Windows paths are), non-ASCII letters too.
# Bytes that are not UTF-8 decode to U+FFFD, which no path contains.
function Find-EmbeddedPath([byte[]]$Bytes, [string[]]$Paths) {
    $text = [Text.Encoding]::UTF8.GetString($Bytes).Replace('\', '/')
    foreach ($p in $Paths) {
        $needle = $p.Replace('\', '/').TrimEnd('/')
        # A drive root alone ("C:") would match unrelated text; never silently skip it either.
        if ($needle.Length -lt 4) { throw "path too short to check: $p" }
        if ($text.IndexOf($needle, [StringComparison]::OrdinalIgnoreCase) -ge 0) { return $p }
    }
    return $null
}

$root = (Resolve-Path -LiteralPath (Join-Path $PSScriptRoot '..\..')).ProviderPath
if (-not (Test-Path -LiteralPath (Join-Path $root 'go.mod') -PathType Leaf)) {
    throw "not a fazai checkout (no go.mod): $root"
}
# Resolved before moving to the checkout, so a relative -Out means the caller's location.
$outPath = Resolve-OutPath -Root $root -Given ($PSBoundParameters.ContainsKey('Out'))
$voicePath = Join-Path (Split-Path -Parent $outPath) 'fazai-voice.exe'
$noticesPath = Join-Path (Split-Path -Parent $outPath) 'THIRD-PARTY-NOTICES-fazai-voice.txt'
if ($outPath -eq $voicePath) { throw '-Out is the name of the voice program: choose another' }
if (-not $NoVoice -and -not (Get-Command cargo -ErrorAction Ignore)) {
    throw "fazai-voice, the program behind the local voice, needs Rust: install it from https://rustup.rs, or pass -NoVoice to build fazai without the local voice"
}

$savedEnv = @{}
foreach ($name in $buildEnv.Keys) {
    $savedEnv[$name] = [Environment]::GetEnvironmentVariable($name)
}
# A private stack name: Pop-Location below can only undo our own Push-Location.
Push-Location -LiteralPath $root -StackName fazai-build
try {
    $version = Get-BuildVersion
    $outDir = Split-Path -Parent $outPath
    if (-not (Test-Path -LiteralPath $outDir -PathType Container)) {
        New-Item -ItemType Directory -Path $outDir -Force | Out-Null
    }

    foreach ($name in $buildEnv.Keys) {
        Set-EnvValue $name $buildEnv[$name]
    }
    # First, so that a failure leaves no fazai without its voice.
    $voiceBuilt = if ($NoVoice) { $null } else { Build-Voice -Root $root }
    & go run ./internal/winres -version $version -dir cmd/fazai
    if ($LASTEXITCODE -ne 0) { throw "writing the Windows resources failed (exit $LASTEXITCODE)" }
    & go build -trimpath "-ldflags=-s -w -X main.version=$version" -o $outPath ./cmd/fazai
    if ($LASTEXITCODE -ne 0) { throw "go build failed (exit $LASTEXITCODE)" }
    if (-not (Test-Path -LiteralPath $outPath -PathType Leaf)) { throw "go build wrote no binary: $outPath" }
    $bytes = [IO.File]::ReadAllBytes($outPath)
    # Every Windows executable starts with the DOS header magic; anything else is the wrong target.
    if ($bytes.Length -lt 2 -or $bytes[0] -ne 0x4D -or $bytes[1] -ne 0x5A) {
        throw "go build did not write a Windows executable: $outPath"
    }
    $size = [math]::Round($bytes.Length / 1MB, 1)
    Write-Host "built $outPath ($size MB, version $version)"

    Copy-Item -LiteralPath (Join-Path $root 'internal\ui\svg\THIRD-PARTY-NOTICES.txt') -Destination (Join-Path $outDir 'THIRD-PARTY-NOTICES-fazai.txt') -Force
    if ($voiceBuilt) {
        Copy-Item -LiteralPath $voiceBuilt -Destination $voicePath -Force
        Copy-Item -LiteralPath (Join-Path $root 'voice\THIRD-PARTY-NOTICES.txt') -Destination $noticesPath -Force
        Write-Host "built $voicePath"
    }
    else {
        Write-Warning "built without fazai-voice: the local voice won't work"
        if (Test-Path -LiteralPath $voicePath) { Write-Warning "an earlier build's program is still there: $voicePath" }
    }

    # The browser loads this folder unpacked, so it holds the runtime files only, as in the Linux package.
    $extensionDir = Join-Path $outDir 'extension'
    New-Item -ItemType Directory -Path $extensionDir -Force | Out-Null
    foreach ($f in 'manifest.json', 'worker.js', 'worker-transport.js', 'commands.js', 'snapshot.js', 'content.js') {
        Copy-Item -LiteralPath (Join-Path $root "extension\$f") -Destination (Join-Path $extensionDir $f) -Force
    }

    if ($Check) {
        # The paths that would identify the build machine: this checkout and the module cache.
        $found = Find-EmbeddedPath -Bytes $bytes -Paths @($root, (Get-GoEnv 'GOMODCACHE'))
        if ($null -ne $found) { throw "the binary still embeds a local path: $found" }
        if ($voiceBuilt) {
            $found = Find-EmbeddedPath -Bytes ([IO.File]::ReadAllBytes($voicePath)) -Paths @($root, (Get-CargoHome), $HOME)
            if ($null -ne $found) { throw "fazai-voice.exe still embeds a local path: $found" }
        }
        Write-Host 'no local paths embedded'
    }
}
finally {
    Remove-Item -Path (Join-Path $root 'cmd\fazai\rsrc_windows_*.syso') -ErrorAction Ignore
    # One the caller never set is removed again; an empty one stays empty.
    foreach ($name in $savedEnv.Keys) {
        Set-EnvValue $name $savedEnv[$name]
    }
    Pop-Location -StackName fazai-build
}
# Reaching here means success: don't leave an earlier native exit code (a failed git describe)
# for a caller, such as a GitHub pwsh step, that exits with $LASTEXITCODE.
exit 0
