#!/usr/bin/env pwsh
#Requires -Version 7.0
# Tests for build.ps1 with go, git and cargo replaced by functions: nothing is compiled here. The script is
# copied into a fresh temp checkout whose path has spaces and non-ASCII characters, and the temp
# directory (ours, uniquely named) is removed at the end. Exits 1 when any case fails.
#
#   pwsh scripts/windows/build.test.ps1
Set-StrictMode -Version 3.0
$ErrorActionPreference = 'Stop'

$source = Join-Path $PSScriptRoot 'build.ps1'
$tmp = Join-Path ([IO.Path]::GetTempPath()) ("fazai build test ção " + [guid]::NewGuid().ToString('N'))
$root = Join-Path $tmp 'check out'
$buildScript = Join-Path $root 'scripts\windows\build.ps1'
$syso = 'cmd\fazai\rsrc_windows_amd64.syso'
$failures = 0

# Read by the mocks below without a scope modifier: they run inside build.ps1's scope chain, where
# $script: would mean build.ps1's own scope. Only its contents change, never the variable.
$fbtMock = @{}

function Reset-Mock {
    $fbtMock.Clear()
    $fbtMock.Calls = [System.Collections.Generic.List[object]]::new()
    $fbtMock.Version = @('v1.2.3-4-gabcdef0')
    $fbtMock.GitExit = 0
    $fbtMock.ModCache = @('C:\Users\runner admin\go\pkg\mod')
    $fbtMock.EnvExit = 0
    $fbtMock.GoArch = 'amd64'
    $fbtMock.CargoExit = 0
    $fbtMock.CheckExit = 0
    $fbtMock.Voice = [Text.Encoding]::UTF8.GetBytes("MZ`0voice cargo\registry\ptts`0")
    $fbtMock.ResExit = 0
    $fbtMock.SysoAtBuild = $false
    $fbtMock.BuildExit = 0
    $fbtMock.BuildViaProcess = $false
    $fbtMock.Binary = [Text.Encoding]::UTF8.GetBytes("MZ`0fazai`0github.com/nathabonfim59/fazai/cmd/fazai`0")
}

function git {
    $fbtMock.Calls.Add([pscustomobject]@{ Tool = 'git'; Args = @($args) })
    $global:LASTEXITCODE = $fbtMock.GitExit
    if ($fbtMock.GitExit -eq 0) { $fbtMock.Version }
}

function go {
    $fbtMock.Calls.Add([pscustomobject]@{
            Tool = 'go'; Args = @($args); Cgo = $env:CGO_ENABLED; Goos = $env:GOOS; Location = (Get-Location).ProviderPath
        })
    switch ($args[0]) {
        'env' {
            if ($args[1] -eq 'GOARCH') { $global:LASTEXITCODE = 0; $fbtMock.GoArch; return }
            $global:LASTEXITCODE = $fbtMock.EnvExit
            if ($fbtMock.EnvExit -eq 0) { $fbtMock.ModCache }
        }
        'run' {
            if ($args[1] -eq './internal/voicecheck') { $global:LASTEXITCODE = $fbtMock.CheckExit; return }
            $global:LASTEXITCODE = $fbtMock.ResExit
            [IO.File]::WriteAllText((Join-Path $root $syso), 'object')
        }
        'build' {
            $fbtMock.SysoAtBuild = Test-Path -LiteralPath (Join-Path $root $syso)
            if ($fbtMock.BuildViaProcess) {
                # A real child process, so $LASTEXITCODE comes from the OS like go.exe's would.
                & (Get-Process -Id $PID).Path -NoProfile -NonInteractive -Command "exit $($fbtMock.BuildExit)"
                return
            }
            $global:LASTEXITCODE = $fbtMock.BuildExit
            if ($fbtMock.BuildExit -eq 0) {
                $out = $args[[array]::IndexOf($args, '-o') + 1]
                [IO.File]::WriteAllBytes($out, $fbtMock.Binary)
            }
        }
        default { throw "unexpected go call: $args" }
    }
}

# Only there while Invoke-Build runs, so that a case can go without it.
$fakeCargo = {
    $fbtMock.Calls.Add([pscustomobject]@{
            Tool = 'cargo'; Args = @($args); Location = (Get-Location).ProviderPath
            Flags = (Test-Path -LiteralPath Env:RUSTFLAGS) -or (Test-Path -LiteralPath Env:CARGO_ENCODED_RUSTFLAGS)
        })
    $global:LASTEXITCODE = $fbtMock.CargoExit
    if ($fbtMock.CargoExit -ne 0) { return }
    $dir = Join-Path $args[[array]::IndexOf($args, '--target-dir') + 1] "$($args[[array]::IndexOf($args, '--target') + 1])\release"
    New-Item -ItemType Directory -Path $dir -Force | Out-Null
    [IO.File]::WriteAllBytes((Join-Path $dir 'fazai-voice.exe'), $fbtMock.Voice)
}

function CargoCalls { @($fbtMock.Calls | Where-Object { $_.Tool -eq 'cargo' }) }

function EnvCalls([string]$Name) {
    @($fbtMock.Calls | Where-Object { $_.Tool -eq 'go' -and $_.Args[0] -eq 'env' -and $_.Args[1] -eq $Name })
}

function Invoke-Build([hashtable]$Params = @{}) {
    Set-Item -LiteralPath Function:cargo -Value $fakeCargo
    & $buildScript @Params 3>$null 6>$null | Out-Null
}

function BuildCalls { @($fbtMock.Calls | Where-Object { $_.Tool -eq 'go' -and $_.Args[0] -eq 'build' }) }

function Assert-True([bool]$Cond, [string]$Message) {
    if (-not $Cond) { throw $Message }
}

function Assert-Throws([scriptblock]$Body, [string]$Pattern) {
    $threw = $false
    try { & $Body }
    catch {
        $threw = $true
        if ("$_" -notmatch $Pattern) { throw "expected an error matching '$Pattern', got: $_" }
    }
    Assert-True $threw "expected an error matching '$Pattern', got none"
}

# Every case starts from the same caller state and must leave it unchanged, failures included.
$callerDir = Join-Path $tmp 'caller dir'
$cargoHome = 'C:\Users\runner admin\.cargo'
function Test-Case([string]$Name, [scriptblock]$Body) {
    Reset-Mock
    Set-Location -LiteralPath $callerDir
    $env:CGO_ENABLED = '1'
    $env:GOOS = 'linux'
    $env:RUSTFLAGS = '-C debuginfo=2'
    $env:CARGO_HOME = $cargoHome
    $global:LASTEXITCODE = 0
    try {
        & $Body
        Assert-True ((Get-Location).ProviderPath -eq $callerDir) "location not restored: $((Get-Location).ProviderPath)"
        Assert-True ($env:CGO_ENABLED -eq '1') "CGO_ENABLED not restored: '$env:CGO_ENABLED'"
        Assert-True ($env:GOOS -eq 'linux') "GOOS not restored: '$env:GOOS'"
        Assert-True ($env:RUSTFLAGS -eq '-C debuginfo=2') "RUSTFLAGS not restored: '$env:RUSTFLAGS'"
        Write-Host "ok   $Name"
    }
    catch {
        $script:failures++
        Write-Host "FAIL $Name`n     $_"
    }
}

function With-Binary([string]$Text) { $fbtMock.Binary = [Text.Encoding]::UTF8.GetBytes("MZ`0$Text`0end") }

$startLocation = Get-Location
# Same restore as build.ps1's: a $null passed to SetEnvironmentVariable would become "".
function Restore-EnvValue([string]$Name, $Value) {
    if ($null -eq $Value) {
        if (Test-Path -LiteralPath "Env:$Name") { Remove-Item -LiteralPath "Env:$Name" }
    }
    else {
        Set-Item -LiteralPath "Env:$Name" -Value $Value
    }
}
$savedEnv = @{
    CGO_ENABLED = [Environment]::GetEnvironmentVariable('CGO_ENABLED')
    RUSTFLAGS   = [Environment]::GetEnvironmentVariable('RUSTFLAGS')
    CARGO_HOME  = [Environment]::GetEnvironmentVariable('CARGO_HOME')
    PATH        = [Environment]::GetEnvironmentVariable('PATH')
    GOOS        = [Environment]::GetEnvironmentVariable('GOOS')
}
try {
    New-Item -ItemType Directory -Path (Split-Path -Parent $buildScript) -Force | Out-Null
    New-Item -ItemType Directory -Path $callerDir -Force | Out-Null
    New-Item -ItemType Directory -Path (Join-Path $root 'cmd\fazai') -Force | Out-Null
    Copy-Item -LiteralPath $source -Destination $buildScript
    New-Item -ItemType Directory -Path (Join-Path $root 'voice') -Force | Out-Null
    Set-Content -LiteralPath (Join-Path $root 'voice\THIRD-PARTY-NOTICES.txt') -Value 'licences'
    New-Item -ItemType Directory -Path (Join-Path $root 'internal\ui\svg') -Force | Out-Null
    Set-Content -LiteralPath (Join-Path $root 'internal\ui\svg\THIRD-PARTY-NOTICES.txt') -Value 'licences'
    New-Item -ItemType Directory -Path (Join-Path $root 'extension') -Force | Out-Null
    foreach ($f in 'manifest.json', 'worker.js', 'worker-transport.js', 'commands.js', 'snapshot.js', 'content.js', 'worker.test.js') {
        Set-Content -LiteralPath (Join-Path $root "extension\$f") -Value $f
    }
    Set-Content -LiteralPath (Join-Path $root 'go.mod') -Value 'module github.com/nathabonfim59/fazai'

    Test-Case 'default output goes to the checkout bin with release flags' {
        Invoke-Build
        $exe = Join-Path $root 'bin\fazai.exe'
        Assert-True (Test-Path -LiteralPath $exe -PathType Leaf) "no binary at $exe"
        $b = @(BuildCalls)
        Assert-True ($b.Count -eq 1) "expected one build, got $($b.Count)"
        $want = @('build', '-trimpath', '-ldflags=-s -w -X main.version=v1.2.3-4-gabcdef0', '-o', $exe, './cmd/fazai')
        Assert-True (@(Compare-Object $want $b[0].Args -SyncWindow 0).Count -eq 0) "build args: $($b[0].Args -join ' | ')"
        Assert-True ($b[0].Cgo -eq '0') "CGO_ENABLED during build: '$($b[0].Cgo)'"
        Assert-True ($b[0].Goos -eq 'windows') "GOOS during build: '$($b[0].Goos)'"
        Assert-True ($LASTEXITCODE -eq 0) "LASTEXITCODE after success: $LASTEXITCODE"
        Assert-True ($b[0].Location -eq $root) "build ran in $($b[0].Location)"
    }

    Test-Case 'the browser extension is put beside fazai, without its tests' {
        Invoke-Build @{ Out = 'with extension\fazai.exe' }
        $got = @(Get-ChildItem -LiteralPath (Join-Path $callerDir 'with extension\extension') | ForEach-Object Name | Sort-Object)
        $want = @('commands.js', 'content.js', 'manifest.json', 'snapshot.js', 'worker-transport.js', 'worker.js') | Sort-Object
        Assert-True (@(Compare-Object $want $got).Count -eq 0) "extension files: $($got -join ' | ')"
    }

    Test-Case 'unset CGO_ENABLED and GOOS stay unset' {
        Remove-Item -LiteralPath Env:CGO_ENABLED, Env:GOOS
        Invoke-Build
        Assert-True (-not (Test-Path -LiteralPath Env:CGO_ENABLED)) "CGO_ENABLED left as '$env:CGO_ENABLED'"
        Assert-True (-not (Test-Path -LiteralPath Env:GOOS)) "GOOS left as '$env:GOOS'"
        Assert-True ((BuildCalls)[0].Goos -eq 'windows') "GOOS during build: '$((BuildCalls)[0].Goos)'"
        $env:CGO_ENABLED = '1'
        $env:GOOS = 'linux'
    }

    # Before pwsh 7.5, assigning '' removes the variable, so empty values exist only from 7.5 on.
    if ($PSVersionTable.PSVersion -ge [version]'7.5') {
        Test-Case 'explicitly empty CGO_ENABLED and GOOS stay empty' {
            Set-Item -LiteralPath Env:CGO_ENABLED -Value ''
            Set-Item -LiteralPath Env:GOOS -Value ''
            Assert-True ((Test-Path -LiteralPath Env:CGO_ENABLED) -and $env:CGO_ENABLED -eq '') 'setup: CGO_ENABLED not present and empty'
            Assert-True ((Test-Path -LiteralPath Env:GOOS) -and $env:GOOS -eq '') 'setup: GOOS not present and empty'
            Invoke-Build
            Assert-True ((Test-Path -LiteralPath Env:CGO_ENABLED) -and $env:CGO_ENABLED -eq '') 'empty CGO_ENABLED not kept'
            Assert-True ((Test-Path -LiteralPath Env:GOOS) -and $env:GOOS -eq '') 'empty GOOS not kept'
            Assert-True ((BuildCalls)[0].Goos -eq 'windows') "GOOS during build: '$((BuildCalls)[0].Goos)'"
            Assert-True ((BuildCalls)[0].Cgo -eq '0') "CGO_ENABLED during build: '$((BuildCalls)[0].Cgo)'"
            $env:CGO_ENABLED = '1'
            $env:GOOS = 'linux'
        }
    }

    Test-Case 'a directory at the default output is refused before building' {
        $exe = Join-Path $root 'bin\fazai.exe'
        if (Test-Path -LiteralPath $exe) { Remove-Item -LiteralPath $exe -Force }
        New-Item -ItemType Directory -Path $exe | Out-Null
        try {
            Assert-Throws { Invoke-Build } 'is a directory'
            Assert-True (@(BuildCalls).Count -eq 0) 'built anyway'
        }
        finally { Remove-Item -LiteralPath $exe -Recurse -Force }
    }

    Test-Case 'output that is not a Windows executable fails' {
        $fbtMock.Binary = [Text.Encoding]::UTF8.GetBytes("`u{7f}ELF not windows")
        Assert-Throws { Invoke-Build @{ Out = 'elf.exe' } } 'not write a Windows executable'
    }

    Test-Case 'relative -Out resolves against the caller location' {
        Invoke-Build @{ Out = 'out dir\fazai test.exe' }
        $exe = Join-Path $callerDir 'out dir\fazai test.exe'
        Assert-True (Test-Path -LiteralPath $exe -PathType Leaf) "no binary at $exe"
        Assert-True ((BuildCalls)[0].Args[4] -eq $exe) "built to $((BuildCalls)[0].Args[4])"
    }

    Test-Case '-Check passes a binary without local paths' {
        Invoke-Build @{ Out = 'clean.exe'; Check = $true }
        Assert-True (@(EnvCalls 'GOMODCACHE').Count -eq 1) 'GOMODCACHE not queried'
    }

    $embedded = [ordered]@{
        'checkout, backslashes'          = { $root }
        'checkout, forward slashes'      = { $root.Replace('\', '/') }
        'checkout, other case'           = { $root.ToUpperInvariant() }
        'checkout, mixed slashes'        = { $i = 0; -join ($root.ToCharArray() | ForEach-Object { if ($_ -eq '\') { $i++; if ($i % 2) { '/' } else { '\' } } else { $_ } }) }
        'checkout, non-ASCII other case' = { $root.Replace('ção', 'ÇÃO') }
        'module cache, backslashes'      = { 'C:\Users\runner admin\go\pkg\mod' }
        'module cache, forward slashes'  = { 'c:/users/runner admin/go/pkg/mod/github.com/x@v1/y.go' }
        'module cache, mixed and case'   = { 'C:/USERS\Runner Admin/go\PKG/mod' }
    }
    foreach ($case in $embedded.GetEnumerator()) {
        $text = & $case.Value
        Test-Case "-Check detects the $($case.Key)" {
            With-Binary $text
            Assert-Throws { Invoke-Build @{ Out = 'leak.exe'; Check = $true } } 'still embeds a local path'
        }
    }

    Test-Case 'without -Check an embedded path is not inspected' {
        With-Binary $root
        Invoke-Build @{ Out = 'nocheck.exe' }
        Assert-True (@(EnvCalls 'GOMODCACHE').Count -eq 0) 'GOMODCACHE queried'
    }

    Test-Case 'the resources carry the version, are there for go build and are removed' {
        Invoke-Build
        $run = @($fbtMock.Calls | Where-Object { $_.Tool -eq 'go' -and $_.Args[0] -eq 'run' -and $_.Args[1] -eq './internal/winres' })
        Assert-True ($run.Count -eq 1) "go run called $($run.Count) times"
        Assert-True (($run[0].Args -join ' ') -eq 'run ./internal/winres -version v1.2.3-4-gabcdef0 -dir cmd/fazai') "args: $($run[0].Args)"
        Assert-True ($run[0].Goos -eq 'windows' -and $run[0].Location -eq $root) "GOOS $($run[0].Goos) in $($run[0].Location)"
        Assert-True $fbtMock.SysoAtBuild 'go build ran without the resources'
        Assert-True (-not (Test-Path -LiteralPath (Join-Path $root $syso))) 'the object was left behind'
    }

    Test-Case 'failing resources stop the build and leave no object' {
        $fbtMock.ResExit = 1
        Assert-Throws { Invoke-Build } 'Windows resources failed \(exit 1\)'
        Assert-True (@(BuildCalls).Count -eq 0) 'go build ran anyway'
        Assert-True (-not (Test-Path -LiteralPath (Join-Path $root $syso))) 'the object was left behind'
    }

    Test-Case 'a failing go build leaves no object' {
        $fbtMock.BuildExit = 3
        Assert-Throws { Invoke-Build } 'go build failed'
        Assert-True (-not (Test-Path -LiteralPath (Join-Path $root $syso))) 'the object was left behind'
    }

    Test-Case 'a failing go build process fails the script with its exit code' {
        $fbtMock.BuildExit = 3
        $fbtMock.BuildViaProcess = $true
        Assert-Throws { Invoke-Build @{ Out = 'fail.exe' } } 'go build failed \(exit 3\)'
    }

    Test-Case 'a failing go env fails -Check' {
        $fbtMock.EnvExit = 2
        Assert-Throws { Invoke-Build @{ Out = 'env.exe'; Check = $true } } 'go env GOMODCACHE failed \(exit 2\)'
    }

    Test-Case 'an empty GOMODCACHE fails -Check' {
        $fbtMock.ModCache = @('')
        Assert-Throws { Invoke-Build @{ Out = 'env.exe'; Check = $true } } 'printed no value'
    }

    foreach ($bad in @('v1 -X main.evil=1', 'v1"x', '-v1', "v1`tx", ('v' * 200))) {
        Test-Case "version '$($bad.Substring(0, [Math]::Min(20, $bad.Length)))' is rejected before building" {
            $fbtMock.Version = @($bad)
            Assert-Throws { Invoke-Build @{ Out = 'ver.exe' } } 'unexpected version'
            Assert-True (@(BuildCalls).Count -eq 0) 'built anyway'
        }
    }

    Test-Case 'multi-line git describe output is rejected' {
        $fbtMock.Version = @('v1', 'v2')
        Assert-Throws { Invoke-Build @{ Out = 'ver.exe' } } 'expected one'
        Assert-True (@(BuildCalls).Count -eq 0) 'built anyway'
    }

    Test-Case 'a failing git describe builds version dev' {
        $fbtMock.GitExit = 128
        Invoke-Build @{ Out = 'dev.exe' }
        Assert-True ((BuildCalls)[0].Args[2] -eq '-ldflags=-s -w -X main.version=dev') "ldflags: $((BuildCalls)[0].Args[2])"
        Assert-True ($LASTEXITCODE -eq 0) "stale LASTEXITCODE after success: $LASTEXITCODE"
    }

    Test-Case 'fazai-voice is built, checked and put beside fazai with its notices' {
        Invoke-Build @{ Out = 'with voice\fazai test.exe'; Check = $true }
        $c = @(CargoCalls)
        Assert-True ($c.Count -eq 1) "cargo called $($c.Count) times"
        $config = "target.'cfg(all())'.rustflags=['--remap-path-prefix=$cargoHome=cargo', '--remap-path-prefix=$root=fazai']"
        $want = @('build', '--release', '--locked', '--target', 'x86_64-pc-windows-msvc', '--target-dir', (Join-Path $root 'voice\target'), '--config', $config)
        Assert-True (@(Compare-Object $want $c[0].Args -SyncWindow 0).Count -eq 0) "cargo args: $($c[0].Args -join ' | ')"
        Assert-True ($c[0].Location -eq (Join-Path $root 'voice')) "cargo ran in $($c[0].Location)"
        Assert-True (-not $c[0].Flags) "the caller's RUSTFLAGS reached cargo"
        $check = @($fbtMock.Calls | Where-Object { $_.Tool -eq 'go' -and $_.Args[1] -eq './internal/voicecheck' })
        Assert-True ($check.Count -eq 1 -and (Test-Path -LiteralPath $check[0].Args[2])) 'the program was not checked'
        $dir = Join-Path $callerDir 'with voice'
        Assert-True ([Text.Encoding]::UTF8.GetString([IO.File]::ReadAllBytes((Join-Path $dir 'fazai-voice.exe'))) -match 'voice') 'no fazai-voice.exe'
        Assert-True (Test-Path -LiteralPath (Join-Path $dir 'THIRD-PARTY-NOTICES-fazai-voice.txt')) 'no notices'
        Assert-True (Test-Path -LiteralPath (Join-Path $dir 'THIRD-PARTY-NOTICES-fazai.txt')) 'no notices of fazai itself'
    }

    Test-Case 'an ARM64 build gets an ARM64 fazai-voice' {
        $fbtMock.GoArch = 'arm64'
        Invoke-Build @{ Out = 'arm\fazai.exe' }
        Assert-True ((CargoCalls)[0].Args -contains 'aarch64-pc-windows-msvc') "cargo args: $((CargoCalls)[0].Args -join ' | ')"
    }

    Test-Case 'without Rust the build stops at once and names both ways on' {
        $path = $env:PATH
        $env:PATH = ''
        try { Assert-Throws { & $buildScript -Out 'norust\fazai.exe' } 'rustup\.rs.*-NoVoice' }
        finally { $env:PATH = $path }
        Assert-True ($fbtMock.Calls.Count -eq 0) 'something ran anyway'
    }

    Test-Case '-NoVoice needs no Rust, builds no voice and says so' {
        $path = $env:PATH
        $env:PATH = ''
        try { $said = & $buildScript -Out 'novoice\fazai.exe' -NoVoice -Check 3>&1 6>$null | Out-String }
        finally { $env:PATH = $path }
        Assert-True ($said -match 'without fazai-voice') "said: $said"
        Assert-True (Test-Path -LiteralPath (Join-Path $callerDir 'novoice\fazai.exe')) 'no fazai.exe'
        Assert-True (-not (Test-Path -LiteralPath (Join-Path $callerDir 'novoice\fazai-voice.exe'))) 'a fazai-voice.exe'
    }

    foreach ($part in @(@{ Name = 'cargo build'; Key = 'CargoExit'; Pattern = 'building fazai-voice failed \(exit 4\)' },
            @{ Name = 'check of fazai-voice'; Key = 'CheckExit'; Pattern = "didn't pass its check" })) {
        Test-Case "a failing $($part.Name) fails the script and leaves no fazai" {
            $fbtMock[$part.Key] = 4
            Assert-Throws { Invoke-Build @{ Out = 'voicefail\fazai.exe' } } $part.Pattern
            Assert-True (@(BuildCalls).Count -eq 0) 'fazai was built anyway'
            Assert-True (-not (Test-Path -LiteralPath (Join-Path $callerDir 'voicefail\fazai-voice.exe'))) 'fazai-voice.exe was left'
        }
    }

    foreach ($leak in @($root, $cargoHome.ToUpperInvariant().Replace('\', '/'), (Join-Path $HOME 'x'))) {
        Test-Case "-Check detects $leak in fazai-voice" {
            $fbtMock.Voice = [Text.Encoding]::UTF8.GetBytes("MZ`0$leak`0")
            Assert-Throws { Invoke-Build @{ Out = 'voiceleak\fazai.exe'; Check = $true } } 'fazai-voice\.exe still embeds a local path'
        }
    }

    $misuse = [ordered]@{
        'an empty -Out'          = @{ Out = ''; Pattern = 'must name a file' }
        'a blank -Out'           = @{ Out = '   '; Pattern = 'must name a file' }
        'a non-.exe -Out'        = @{ Out = 'fazai.txt'; Pattern = 'must end in \.exe' }
        "the voice program's -Out" = @{ Out = 'Fazai-Voice.exe'; Pattern = 'name of the voice program' }
        'a directory -Out'       = @{ Out = 'dir.exe'; Pattern = 'is a directory'; Dir = $true }
        'a registry -Out'        = @{ Out = 'HKCU:\Software\fazai.exe'; Pattern = 'file system path' }
    }
    foreach ($case in $misuse.GetEnumerator()) {
        $c = $case.Value
        Test-Case "$($case.Key) is refused before building" {
            if ($c.ContainsKey('Dir')) { New-Item -ItemType Directory -Path (Join-Path $callerDir $c.Out) -Force | Out-Null }
            Assert-Throws { Invoke-Build @{ Out = $c.Out } } $c.Pattern
            Assert-True (@(BuildCalls).Count -eq 0) 'built anyway'
        }
    }
}
finally {
    Set-Location -LiteralPath $startLocation.ProviderPath
    foreach ($name in $savedEnv.Keys) { Restore-EnvValue $name $savedEnv[$name] }
    if (Test-Path -LiteralPath $tmp) { Remove-Item -LiteralPath $tmp -Recurse -Force }
}

if ($failures -gt 0) {
    Write-Host "$failures case(s) failed"
    exit 1
}
Write-Host 'all build.ps1 cases passed'
# The failure cases leave a mock's nonzero $LASTEXITCODE behind, which a GitHub pwsh step would
# otherwise turn into the step's exit code.
exit 0
