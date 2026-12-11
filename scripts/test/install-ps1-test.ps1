# Tests for setup/install.ps1. Plain asserts, no Pester. No network: BUENZLI_TEST_DOWNLOAD_DIR points the
# script at a fixture folder, a fake gh (gh.cmd on Windows, a shell script elsewhere) comes first on PATH, and
# every case runs the real script in a child PowerShell with its own environment.
# Usage: pwsh -File scripts/test/install-ps1-test.ps1   Exit 0 when every case passes.
# The platform cases (PROCESSOR_ARCHITECTURE) run on Windows only; elsewhere the host asset comes from the OS.
# On Windows a smoke subset also runs under Windows PowerShell 5.1 (powershell.exe), with PSModulePath reset to the 5.1 default.
# Every case runs twice: FullLanguage, and Constrained Language Mode (the child sets the session's language mode before it
# runs the script; locked-down machines run the script that way). A new Windows-only case builds a fake curl.exe.
$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent (Split-Path -Parent $PSScriptRoot)
$script = Join-Path (Join-Path $root 'setup') 'install.ps1'
$script:clm = $false
$casesJson = Join-Path $PSScriptRoot 'fixtures/sha256sums/cases.json'
$onWindows = $true
if ($PSVersionTable.PSVersion.Major -ge 6) { $onWindows = [bool]$IsWindows }
$utf8 = New-Object System.Text.UTF8Encoding($false)
$tmp = Join-Path ([System.IO.Path]::GetTempPath()) ('buenzli-ps1-test-' + [guid]::NewGuid().ToString('N'))
[void][System.IO.Directory]::CreateDirectory($tmp)
$failed = 0
$modeName = 'full'
$label = "$modeName/setup"

function Pass([string]$Text) { [Console]::Out.WriteLine("ok   [$label] $Text") }
function Fail([string]$Text) { $script:failed++; [Console]::Out.WriteLine("FAIL [$label] $Text") }
function Check([bool]$Cond, [string]$Text, [string]$Detail = '') {
  if ($Cond) { Pass $Text } else { Fail "$Text $Detail" }
}

$assets = @('buenzli-linux-amd64', 'buenzli-linux-arm64', 'buenzli-darwin-amd64', 'buenzli-darwin-arm64',
  'buenzli-windows-amd64.exe', 'buenzli-windows-arm64.exe')

function Write-Fixture([string]$Path) { # six fake binaries and their SHA256SUMS
  [void][System.IO.Directory]::CreateDirectory($Path)
  $sb = New-Object System.Text.StringBuilder
  foreach ($a in $assets) {
    [System.IO.File]::WriteAllText((Join-Path $Path $a), "fake binary $a`n", $utf8)
    $h = (Get-FileHash -LiteralPath (Join-Path $Path $a) -Algorithm SHA256).Hash.ToLowerInvariant()
    [void]$sb.Append("$h  $a`n")
  }
  [System.IO.File]::WriteAllText((Join-Path $Path 'SHA256SUMS'), $sb.ToString(), $utf8)
}

# The asset of this host, as the script must pick it.
$hostArch = [System.Runtime.InteropServices.RuntimeInformation]::OSArchitecture.ToString().ToLowerInvariant()
$hostArch = @{ 'x64' = 'amd64'; 'arm64' = 'arm64' }[$hostArch]
if ($onWindows) { $hostAsset = "buenzli-windows-$hostArch.exe"; $hostDest = 'buenzli.exe' }
else {
  if ($IsMacOS) { $hostAsset = "buenzli-darwin-$hostArch" } else { $hostAsset = "buenzli-linux-$hostArch" }
  $hostDest = 'buenzli'
}

# --- a fake gh -----------------------------------------------------------------------------------------------------
# FAKE_GH_OLD=1: a gh without the attestation command set; =flags: an attestation verify whose --help lists neither
# --source-ref nor --signer-workflow (the gh of install-sh-test.sh).
$fakeBin = Join-Path $tmp 'fakebin'
[void][System.IO.Directory]::CreateDirectory($fakeBin)
if ($onWindows) {
  [System.IO.File]::WriteAllText((Join-Path $fakeBin 'gh.cmd'), (@(
        '@echo off',
        'echo gh %* >> "%FAKE_GH_LOG%"',
        'if "%1"=="auth" exit /b %FAKE_GH_AUTH%',
        'if "%1"=="attestation" if "%FAKE_GH_OLD%"=="1" echo unknown command "attestation" for "gh" 1>&2',
        'if "%1"=="attestation" if "%FAKE_GH_OLD%"=="1" exit /b 1',
        'if "%1"=="attestation" if "%~3"=="--help" goto help',
        'if "%1"=="attestation" if not "%FAKE_GH_VERIFY%"=="0" echo gh: no matching attestation 1>&2',
        'if "%1"=="attestation" exit /b %FAKE_GH_VERIFY%',
        'exit /b 3',
        ':help',
        'echo Usage: gh attestation verify [flags]',
        'if not "%FAKE_GH_OLD%"=="flags" echo       --signer-workflow string   Workflow that signed the attestation',
        'if not "%FAKE_GH_OLD%"=="flags" echo       --source-ref string        Git ref of the source repository',
        'exit /b 0') -join "`r`n") + "`r`n")
} else {
  $ghPath = Join-Path $fakeBin 'gh'
  [System.IO.File]::WriteAllText($ghPath, (@(
        '#!/bin/sh',
        'echo "gh $*" >> "$FAKE_GH_LOG"',
        'case $1 in',
        '  auth) exit "${FAKE_GH_AUTH:-0}" ;;',
        '  attestation)',
        '    if [ "${FAKE_GH_OLD:-0}" = 1 ]; then echo "unknown command \"attestation\" for \"gh\"" >&2; exit 1; fi',
        '    case $* in',
        '      *--help*)',
        '        echo "Usage: gh attestation verify [<file-path> | oci://<image-uri>] [--owner | --repo] [flags]"',
        '        if [ "${FAKE_GH_OLD:-0}" != flags ]; then',
        '          echo "      --signer-workflow string   Workflow that signed the attestation"',
        '          echo "      --source-ref string        Git ref of the source repository"',
        '        fi',
        '        exit 0 ;;',
        '    esac',
        '    if [ "${FAKE_GH_VERIFY:-0}" != 0 ]; then echo "gh: no matching attestation" >&2; fi',
        '    exit "${FAKE_GH_VERIFY:-0}" ;;',
        'esac',
        'exit 3') -join "`n") + "`n")
  & chmod 755 $ghPath
}

# PATH without any real gh, optionally with the fake one first. A folder that holds a real gh is not dropped on Unix
# (GitHub's ubuntu runner has gh in /usr/bin next to uname: dropping the folder made install.ps1 fail with "cannot read
# the processor architecture"); it is replaced by a folder of symlinks to everything in it except gh, made once.
$shimDirs = @{}
function Get-GhFreeDir([string]$Dir) {
  if (-not $shimDirs.ContainsKey($Dir)) {
    $shim = Join-Path $tmp ('nogh' + $shimDirs.Count)
    [void][System.IO.Directory]::CreateDirectory($shim)
    foreach ($f in @(Get-ChildItem -LiteralPath $Dir -Force -ErrorAction SilentlyContinue)) {
      if ($f.Name -eq 'gh') { continue }
      [void](New-Item -ItemType SymbolicLink -Path (Join-Path $shim $f.Name) -Target $f.FullName -ErrorAction SilentlyContinue)
    }
    $shimDirs[$Dir] = $shim
  }
  return $shimDirs[$Dir]
}
function Get-CleanPath([bool]$WithGh) {
  $sep = [System.IO.Path]::PathSeparator
  $keep = @()
  foreach ($d in ([string]$env:PATH).Split($sep)) {
    if ($d.Length -eq 0) { continue }
    $hasGh = $false
    foreach ($n in @('gh', 'gh.exe', 'gh.cmd', 'gh.bat')) {
      if (Test-Path -LiteralPath (Join-Path $d $n) -PathType Leaf) { $hasGh = $true }
    }
    if (-not $hasGh) { $keep += $d }
    elseif (-not $onWindows) { $keep += (Get-GhFreeDir $d) }
  }
  if ($WithGh) { $keep = @($fakeBin) + $keep }
  return ($keep -join $sep)
}

function ConvertTo-QuotedArg([string]$A) { return '"' + ($A -replace '"', '\"') + '"' }

# The shells a case may run under: the one running this test, and on Windows also Windows PowerShell 5.1.
$mainShell = (Get-Process -Id $PID).Path
$shell = $mainShell

# Invoke-Install <fix dir> <args> <env overrides> <with fake gh>: a fresh work folder; '{DEST}' in an argument is the
# empty target folder of this run; returns rc, out, err, dest, work, fix, ghLog.
$runNo = 0
function Invoke-Install([string]$FixSrc, [string[]]$ArgList, [hashtable]$EnvSet = @{}, [bool]$WithGh = $false) {
  $script:runNo++
  $work = Join-Path $tmp "run$($script:runNo)"
  [void][System.IO.Directory]::CreateDirectory($work)
  $fix = Join-Path $work 'fix'
  Copy-Item -LiteralPath $FixSrc -Destination $fix -Recurse
  $tmpDir = Join-Path $work 'tmp'
  [void][System.IO.Directory]::CreateDirectory($tmpDir)
  $dest = Join-Path $work 'dest'
  $ghLog = Join-Path $work 'gh.log'

  $psi = New-Object System.Diagnostics.ProcessStartInfo
  $psi.FileName = $shell
  $ArgList = @($ArgList | ForEach-Object { $_.Replace('{DEST}', $dest) })
  $a = @('-NoProfile', '-NonInteractive')
  if ($onWindows) { $a += @('-ExecutionPolicy', 'Bypass') }
  if ($script:clm) {
    # The calling session must not expand the command: it is one literal string; the script path comes through the
    # environment, the arguments follow as quoted strings that the script block receives in $args.
    $quoted = ($ArgList | ForEach-Object { "'" + ($_ -replace "'", "''") + "'" }) -join ' '
    $cmd = '& { $ExecutionContext.SessionState.LanguageMode = ''ConstrainedLanguage''; & $env:BUENZLI_TEST_SCRIPT @args; exit $LASTEXITCODE } ' + $quoted
    $a += @('-Command', $cmd)
  } else {
    $a += @('-File', $script) + $ArgList
  }
  $psi.Arguments = (($a | ForEach-Object { ConvertTo-QuotedArg $_ }) -join ' ')
  $psi.WorkingDirectory = $work   # a relative TEMP or seam folder in a case is relative to this
  $psi.UseShellExecute = $false
  $psi.RedirectStandardOutput = $true
  $psi.RedirectStandardError = $true
  $e = $psi.EnvironmentVariables
  $e['BUENZLI_TEST_DOWNLOAD_DIR'] = $fix
  $e['BUENZLI_TEST_SCRIPT'] = $script
  if ($shell -ne $mainShell) {
    # A Windows PowerShell 5.1 child of pwsh 7 inherits PSModulePath and cannot load its own modules: reset it.
    $e['PSModulePath'] = (Join-Path $env:SystemRoot 'System32\WindowsPowerShell\v1.0\Modules')
  }
  $e['PATH'] = Get-CleanPath $WithGh
  $e['TEMP'] = $tmpDir; $e['TMP'] = $tmpDir; $e['TMPDIR'] = $tmpDir
  if ($onWindows) { $e['LOCALAPPDATA'] = Join-Path $work 'lad' }
  $e['HOME'] = Join-Path $work 'hm'
  $e['FAKE_GH_LOG'] = $ghLog
  $e['FAKE_GH_AUTH'] = '0'
  $e['FAKE_GH_VERIFY'] = '0'
  $e['FAKE_GH_OLD'] = '0'
  if ($e.ContainsKey('XDG_BIN_HOME')) { $e.Remove('XDG_BIN_HOME') }
  foreach ($k in $EnvSet.Keys) {
    if ($null -eq $EnvSet[$k]) { if ($e.ContainsKey($k)) { $e.Remove($k) } } else { $e[$k] = [string]$EnvSet[$k] }
  }
  $p = [System.Diagnostics.Process]::Start($psi)
  $outTask = $p.StandardOutput.ReadToEndAsync()
  $errTask = $p.StandardError.ReadToEndAsync()
  if (-not $p.WaitForExit(120000)) { $p.Kill(); Fail "timeout: $($ArgList -join ' ')" }
  $p.WaitForExit()
  $o = $outTask.Result.TrimEnd("`r", "`n")
  # Write-Error wraps long messages at the console width (and PowerShell adds its own lines and a "|" gutter): compare on
  # single-spaced text without the gutter and colour codes.
  $r = $errTask.Result.TrimEnd("`r", "`n")
  if ($script:clm) { $r = ($errTask.Result -replace '\x1b\[[0-9;]*m', '' -replace '\s*\|\s*', ' ' -replace '\s+', ' ').Trim() }
  return [pscustomobject]@{ rc = $p.ExitCode; out = $o; err = $r; dest = $dest; work = $work; fix = $fix; ghLog = $ghLog }
}

function Get-LastLine([string]$Text) {
  $l = $Text -split "`r?`n"
  return $l[$l.Length - 1]
}
function Assert-Rc($R, [int]$Want, [string]$Text) {
  Check ($R.rc -eq $Want) $Text "(rc $($R.rc), want $Want; out: $($R.out); err: $($R.err))"
}
function Assert-NothingInDest($R, [string]$Text) {
  $empty = (-not (Test-Path -LiteralPath $R.dest)) -or (@(Get-ChildItem -LiteralPath $R.dest -Force).Count -eq 0)
  Check $empty "${Text}: nothing in DIR"
  $leftover = @(Get-ChildItem -LiteralPath (Join-Path $R.work 'tmp') -Force -Filter 'buenzli-install-*' -ErrorAction SilentlyContinue) # the .NET runtime itself creates .dotnet in TMPDIR on Unix (macos-15 run 48240235225)
  Check ($leftover.Count -eq 0) "${Text}: temp folder removed" (($leftover | ForEach-Object { $_.Name }) -join ' ')
}
function Test-SameFile([string]$A, [string]$B) {
  return (Test-Path -LiteralPath $A) -and ((Get-FileHash -LiteralPath $A).Hash -eq (Get-FileHash -LiteralPath $B).Hash)
}

$fix = Join-Path $tmp 'fix'
Write-Fixture $fix

try {
foreach ($modeName in @('full', 'clm')) {
  $script:clm = ($modeName -eq 'clm')
  # --- the script exists -------------------------------------------------------------------------------------------
  $label = "$modeName/static"
  Check (Test-Path -LiteralPath $script -PathType Leaf) 'setup/install.ps1 exists'
  if (-not (Test-Path -LiteralPath $script -PathType Leaf)) { throw 'no setup/install.ps1' }
  $src = [System.IO.File]::ReadAllText($script)
  Check ($src -notmatch '\?\?|Invoke-Expression') 'no PowerShell 7 only operator, no Invoke-Expression'
  Check ($src -match '-TimeoutSec 300' -and $src -match '\.Length -gt 104857600') 'Invoke-WebRequest has a timeout and a byte cap'
  Check ($src -match 'UseBasicParsing') 'basic parsing for Invoke-WebRequest'
  Check ($src -match "'--proto-redir',\s*'=https',\s*'--tlsv1\.2',") 'curl.exe gets the TLS 1.2 floor of install.sh (--tlsv1.2)'
  Check ($src -match "'--proto',\s*'=https',\s*'--proto-redir',\s*'=https'" -and $src -match 'System32') 'Windows downloads with the system curl.exe, https only, redirects included'
  $code = ($src -split "`n" | Where-Object { $_ -notmatch '^\s*#' }) -join "`n"
  $unguarded = $code -replace '\[Console\]::Error\.WriteLine\(\$Text\)', '' -replace '\[Net\.ServicePointManager\]::SecurityProtocol = \[Net\.ServicePointManager\]::SecurityProtocol -bor \[Net\.SecurityProtocolType\]::Tls12', ''
  Check ($unguarded -notmatch '\[Console\]|SecurityProtocol|New-Object|\[System\.IO\.') 'no unguarded .NET call that Constrained Language Mode refuses (only the two FullLanguage-only branches)'
  Check ($src -match "LanguageMode -eq 'FullLanguage'") 'the .NET branches are guarded by the language mode'

# --- usage -------------------------------------------------------------------------------------------------------
$label = "$modeName/usage"
$r = Invoke-Install $fix @('-Dir', '{DEST}')
Assert-Rc $r 2 'missing -Version'
Check ($r.err -like '*-Version*') 'names -Version' $r.err
Assert-Rc (Invoke-Install $fix @('-Version', '1.2.3', '-Bogus')) 2 'unknown option'
Assert-Rc (Invoke-Install $fix @('-Version')) 2 'flag without a value'
Assert-Rc (Invoke-Install $fix @('-Version', '1.2.3', '-Dir')) 2 '-Dir without a value'
Assert-Rc (Invoke-Install $fix @('-Version', '1.2.3', '-Repo')) 2 '-Repo without a value'
Assert-Rc (Invoke-Install $fix @('-Version', '1.2.3', '-Sums')) 2 '-Sums without a value'
Assert-Rc (Invoke-Install $fix @('1.2.3', 'o/r', '{DEST}')) 2 'positional words'
Assert-Rc (Invoke-Install $fix @('-Ver', '1.2.3', '-Dir', '{DEST}')) 2 'abbreviated flag'
Assert-Rc (Invoke-Install $fix @('-version', '1.2.3', '-DIR', '{DEST}')) 0 'flag names are case-insensitive'
Assert-Rc (Invoke-Install $fix @('-Version', '1.2.3', '-RequireAttestation', '-NoAttestation')) 2 'both attestation flags'
Assert-Rc (Invoke-Install $fix @('-Version', '1.2.3/../x', '-Dir', '{DEST}')) 2 'version with a slash'
Assert-Rc (Invoke-Install $fix @('-Version', '1.2.3', '-Repo', 'bad repo', '-Dir', '{DEST}')) 2 'malformed -Repo'
# a value with a newline: one well-formed line must not pass the check of the whole value (\z, not $)
$r = Invoke-Install $fix @('-Version', "1.2.3`nx/../../evil", '-Dir', '{DEST}')
Assert-Rc $r 2 '-Version with a newline'
Check ($r.err -like '*-Version must look like X.Y.Z*') '-Version with a newline: usage message' $r.err
$r = Invoke-Install $fix @('-Version', '1.2.3', '-Repo', "owner/repo`nevil", '-Dir', '{DEST}')
Assert-Rc $r 2 '-Repo with a newline'
Check ($r.err -like '*-Repo must be OWNER/REPO*') '-Repo with a newline: usage message' $r.err
foreach ($rp in @('./b', 'a/.', '../b', 'a/..')) {
  Assert-Rc (Invoke-Install $fix @('-Version', '1.2.3', '-Repo', $rp, '-Dir', '{DEST}')) 2 "-Repo $rp (dot segment)"
}
$rs = Invoke-Install $fix @('-Version', '1.2.3', '-Dir', '{DEST}')
Check ($rs.err -match 'install\.ps1: BUENZLI_TEST_DOWNLOAD_DIR is set \(test seam\): downloads come from ') 'the seam announces itself on stderr' $rs.err
Assert-Rc (Invoke-Install $fix @('-Version', '1.2.3', '-Repo', 'a/b', '-Dir', '{DEST}', '-Sums', (Join-Path $tmp 'nonexistent'))) 2 '-Sums file missing'

# --- happy path --------------------------------------------------------------------------------------------------
$label = "$modeName/happy"
$r = Invoke-Install $fix @('-Version', '1.2.3', '-Dir', '{DEST}')
Assert-Rc $r 0 'installs the host asset'
$installed = Join-Path $r.dest $hostDest
Check (Test-SameFile $installed (Join-Path $fix $hostAsset)) "DIR/$hostDest is $hostAsset"
Check ((Get-LastLine $r.out) -eq "buenzli 1.2.3: $installed") 'last stdout line' (Get-LastLine $r.out)
Check ($r.out -like '*attestation not checked: gh not found*') 'no gh: not-checked line' $r.out
Check (@(Get-ChildItem -LiteralPath $r.dest -Force).Count -eq 1) 'no temp file left in DIR'
$urls = @(Get-Content -LiteralPath (Join-Path $r.fix 'urls.log'))
Check ($urls -contains 'https://raw.githubusercontent.com/Che4ter/agent-buenzli/v1.2.3/SHA256SUMS') 'default sums URL (tagged commit)' ($urls -join ' ')
Check ($urls -contains "https://github.com/Che4ter/agent-buenzli/releases/download/v1.2.3/$hostAsset") 'asset URL' ($urls -join ' ')
Check (@($r.out -split "`r?`n") -ccontains "$($r.dest) is not on PATH; add it yourself (this script does not edit your shell profile)") 'PATH hint (the line of install.sh)' $r.out
$r = Invoke-Install $fix @('-Version', '1.2.3', '-Repo', 'o/r', '-Dir', '{DEST}')
Check (@(Get-Content -LiteralPath (Join-Path $r.fix 'urls.log')) -contains 'https://raw.githubusercontent.com/o/r/v1.2.3/SHA256SUMS') '-Repo used'
# a target folder that is on PATH gets no hint
$ps = [System.IO.Path]::PathSeparator
$r2dest = Join-Path $tmp 'ondest'
$r = Invoke-Install $fix @('-Version', '1.2.3', '-Dir', $r2dest) @{ PATH = ((Get-CleanPath $false) + $ps + $r2dest) }
Check ($r.rc -eq 0 -and $r.out -notlike '*is not on PATH*') 'no PATH hint when DIR is on PATH' $r.out
# default dir
$r = Invoke-Install $fix @('-Version', '1.2.3')
Assert-Rc $r 0 'default dir'
if ($onWindows) { $defDir = Join-Path (Join-Path (Join-Path $r.work 'lad') 'Programs') 'buenzli' }
else { $defDir = Join-Path (Join-Path (Join-Path $r.work 'hm') '.local') 'bin' }
Check (Test-Path -LiteralPath (Join-Path $defDir $hostDest) -PathType Leaf) 'default dir holds the binary' $defDir
# a second run replaces the first
$r = Invoke-Install $fix @('-Version', '1.2.3', '-Dir', '{DEST}')
Assert-Rc $r 0 'first install'
$dest = $r.dest
[System.IO.File]::WriteAllText((Join-Path $dest $hostDest), 'old', $utf8)
$r3 = Invoke-Install $fix @('-Version', '1.2.3', '-Dir', $dest)
Assert-Rc $r3 0 're-install over an existing file'
Check (Test-SameFile (Join-Path $dest $hostDest) (Join-Path $fix $hostAsset)) 'old file replaced'
Check (@(Get-ChildItem -LiteralPath $dest -Force).Count -eq 1) 're-install: only the binary is left (no .old, no temp file)'
if (-not $onWindows) {
  # off Windows the replace is one mv -f onto the target (an atomic rename, like install.sh), never a move aside first:
  # a logging mv first on PATH proves the call
  $mvDir = Join-Path $tmp "mvlog$modeName"
  [void][System.IO.Directory]::CreateDirectory($mvDir)
  $realMv = (Get-Command mv -CommandType Application | Select-Object -First 1).Source
  [System.IO.File]::WriteAllText((Join-Path $mvDir 'mv'), "#!/bin/sh`necho ""mv `$*"" >> ""`$FAKE_MV_LOG""`nexec '$realMv' ""`$@""`n", $utf8)
  & chmod 755 (Join-Path $mvDir 'mv')
  $mvLog = Join-Path $mvDir 'mv.log'
  $r = Invoke-Install $fix @('-Version', '1.2.3', '-Dir', $dest) @{ PATH = ($mvDir + [System.IO.Path]::PathSeparator + (Get-CleanPath $false)); FAKE_MV_LOG = $mvLog }
  Assert-Rc $r 0 're-install off Windows'
  $mvCalls = @(Get-Content -LiteralPath $mvLog -ErrorAction SilentlyContinue)
  Check ($mvCalls.Count -eq 1 -and $mvCalls[0] -cmatch ('^mv -f -- .*/\.buenzli\.[0-9a-f]{32}\.tmp ' + [regex]::Escape((Join-Path $dest $hostDest)) + '$')) 'off Windows: one mv -f of the temp file onto the target' ($mvCalls -join ' | ')
  Check (@(Get-ChildItem -LiteralPath $dest -Force).Count -eq 1) 'off Windows: no .old file after the re-install'
  # a failing mv: exit 2 naming the target, the old binary untouched, and the finally block removes the temp file in DIR
  # and the work folder
  $failMvDir = Join-Path $tmp "mvfail$modeName"
  [void][System.IO.Directory]::CreateDirectory($failMvDir)
  [System.IO.File]::WriteAllText((Join-Path $failMvDir 'mv'), "#!/bin/sh`necho 'mv: refused' >&2`nexit 1`n", $utf8)
  & chmod 755 (Join-Path $failMvDir 'mv')
  [System.IO.File]::WriteAllText((Join-Path $dest $hostDest), 'old', $utf8)
  $r = Invoke-Install $fix @('-Version', '1.2.3', '-Dir', $dest) @{ PATH = ($failMvDir + [System.IO.Path]::PathSeparator + (Get-CleanPath $false)) }
  Assert-Rc $r 2 'off Windows: a failing mv'
  Check ($r.err -like "*cannot move the binary to $(Join-Path $dest $hostDest): mv: refused*") 'off Windows: a failing mv names the target and mv''s output' $r.err
  Check ([System.IO.File]::ReadAllText((Join-Path $dest $hostDest)) -ceq 'old') 'off Windows: a failing mv leaves the old binary'
  $left = @(Get-ChildItem -LiteralPath $dest -Force | Where-Object { $_.Name -ne $hostDest })
  Check ($left.Count -eq 0) 'off Windows: a failing mv leaves no .buenzli.*.tmp in DIR' (($left | ForEach-Object { $_.Name }) -join ' ')
  $leftWork = @(Get-ChildItem -LiteralPath (Join-Path $r.work 'tmp') -Force -Filter 'buenzli-install-*' -ErrorAction SilentlyContinue)
  Check ($leftWork.Count -eq 0) 'off Windows: a failing mv: temp folder removed' (($leftWork | ForEach-Object { $_.Name }) -join ' ')
}

# --- -Sums -------------------------------------------------------------------------------------------------------
$label = "$modeName/sums"
$r = Invoke-Install $fix @('-Version', '1.2.3', '-Dir', '{DEST}', '-Sums', (Join-Path $fix 'SHA256SUMS'))
Assert-Rc $r 0 '-Sums file'
$urls = @(Get-Content -LiteralPath (Join-Path $r.fix 'urls.log'))
Check (@($urls | Where-Object { $_ -like '*SHA256SUMS' }).Count -eq 0) '-Sums not fetched' ($urls -join ' ')

# --- verification failures ---------------------------------------------------------------------------------------
$label = "$modeName/verify"
$fixBad = Join-Path $tmp 'fixbad'
Write-Fixture $fixBad
[System.IO.File]::WriteAllText((Join-Path $fixBad $hostAsset), "tampered`n", $utf8)
$r = Invoke-Install $fixBad @('-Version', '1.2.3', '-Dir', '{DEST}')
Assert-Rc $r 1 'asset not matching the sums'
Assert-NothingInDest $r 'mismatch'
$fixGone = Join-Path $tmp 'fixgone'
Write-Fixture $fixGone
Remove-Item -LiteralPath (Join-Path $fixGone $hostAsset)
$r = Invoke-Install $fixGone @('-Version', '1.2.3', '-Dir', '{DEST}')
Assert-Rc $r 2 'asset missing'
Assert-NothingInDest $r 'missing asset'
Check ($r.err -like '*not published*' -or $r.err -like '*no asset*') 'names a missing release' $r.err
$fixNoSums = Join-Path $tmp 'fixnosums'
Write-Fixture $fixNoSums
Remove-Item -LiteralPath (Join-Path $fixNoSums 'SHA256SUMS')
$r = Invoke-Install $fixNoSums @('-Version', '1.2.3', '-Dir', '{DEST}')
Assert-Rc $r 2 'SHA256SUMS missing at the tag'
Assert-NothingInDest $r 'missing sums'
$nolist = Join-Path $tmp 'nolist'
$kept = @(Get-Content -LiteralPath (Join-Path $fix 'SHA256SUMS') | Where-Object { $_ -notlike "*  $hostAsset" })
[System.IO.File]::WriteAllText($nolist, (($kept -join "`n") + "`n"), $utf8)
$r = Invoke-Install $fix @('-Version', '1.2.3', '-Dir', '{DEST}', '-Sums', $nolist)
Assert-Rc $r 2 'host asset not in the sums'
Assert-NothingInDest $r 'unlisted asset'

# --- platforms (the environment variables are read on Windows only) ---------------------------------------------
$label = "$modeName/platform"
if ($onWindows) {
  $r = Invoke-Install $fix @('-Version', '1.2.3', '-Dir', '{DEST}') @{ PROCESSOR_ARCHITECTURE = 'ARM64'; PROCESSOR_ARCHITEW6432 = $null }
  Assert-Rc $r 0 'PROCESSOR_ARCHITECTURE=ARM64'
  Check (Test-SameFile (Join-Path $r.dest 'buenzli.exe') (Join-Path $fix 'buenzli-windows-arm64.exe')) 'installs buenzli-windows-arm64.exe as buenzli.exe'
  Check ((Get-LastLine $r.out) -eq "buenzli 1.2.3: $(Join-Path $r.dest 'buenzli.exe')") 'last line names buenzli.exe' (Get-LastLine $r.out)
  $r = Invoke-Install $fix @('-Version', '1.2.3', '-Dir', '{DEST}') @{ PROCESSOR_ARCHITECTURE = 'ARM64'; PROCESSOR_ARCHITEW6432 = 'AMD64' }
  Check (Test-SameFile (Join-Path $r.dest 'buenzli.exe') (Join-Path $fix 'buenzli-windows-amd64.exe')) 'PROCESSOR_ARCHITEW6432 wins'
  $r = Invoke-Install $fix @('-Version', '1.2.3', '-Dir', '{DEST}') @{ PROCESSOR_ARCHITECTURE = 'amd64'; PROCESSOR_ARCHITEW6432 = $null }
  Check (Test-SameFile (Join-Path $r.dest 'buenzli.exe') (Join-Path $fix 'buenzli-windows-amd64.exe')) 'lowercase amd64'
  $r = Invoke-Install $fix @('-Version', '1.2.3', '-Dir', '{DEST}') @{ PROCESSOR_ARCHITECTURE = 'x86'; PROCESSOR_ARCHITEW6432 = $null }
  Assert-Rc $r 2 'x86 is unsupported'
  Assert-NothingInDest $r 'x86'
  $r = Invoke-Install $fix @('-Version', '1.2.3', '-Dir', '{DEST}') @{ PROCESSOR_ARCHITECTURE = $null; PROCESSOR_ARCHITEW6432 = $null }
  Assert-Rc $r 2 'no PROCESSOR_ARCHITECTURE'
} else {
  $r = Invoke-Install $fix @('-Version', '1.2.3', '-Dir', '{DEST}')
  Assert-Rc $r 0 'non-Windows host'
  $exec = (Get-Item -LiteralPath (Join-Path $r.dest 'buenzli')).UnixMode -match '^-rwx'
  Check ([bool]$exec) 'installed file is executable'
  Check (-not (Test-Path -LiteralPath (Join-Path $r.dest 'buenzli.exe'))) 'no .exe off Windows'
}

# --- attestation -------------------------------------------------------------------------------------------------
$label = "$modeName/attestation"
$r = Invoke-Install $fix @('-Version', '1.2.3', '-Dir', '{DEST}', '-RequireAttestation')
Assert-Rc $r 2 'no gh with -RequireAttestation'
Assert-NothingInDest $r 'require without gh'
$r = Invoke-Install $fix @('-Version', '1.2.3', '-Repo', 'o/r', '-Dir', '{DEST}') @{} $true
Assert-Rc $r 0 'gh present and verifying'
$glog = [System.IO.File]::ReadAllText($r.ghLog)
Check ($glog -match 'attestation verify .*--repo o/r --source-ref refs/tags/v1\.2\.3 --signer-workflow o/r/\.github/workflows/release\.yml') 'verify flags' $glog
Check ($r.out -like '*attestation verified*' -and $r.out -notlike '*not checked*') 'says verified' $r.out
$r = Invoke-Install $fix @('-Version', '1.2.3', '-Dir', '{DEST}') @{ FAKE_GH_VERIFY = '1' } $true
Assert-Rc $r 1 'gh attestation verify fails'
Assert-NothingInDest $r 'failed attestation'
Check ($r.err -like '*no matching attestation*') 'gh stderr passed through' $r.err
Check ($r.err -like "*install.ps1: attestation of $hostAsset failed (gh attestation verify, output above); nothing installed*") 'failed verify: the message of install.sh' $r.err
$r = Invoke-Install $fix @('-Version', '1.2.3', '-Dir', '{DEST}') @{ FAKE_GH_AUTH = '1' } $true
Assert-Rc $r 0 'gh without auth: installs'
Check ($r.out -like '*attestation not checked: gh is not logged in*') 'not-checked line names auth' $r.out
$r = Invoke-Install $fix @('-Version', '1.2.3', '-Dir', '{DEST}', '-RequireAttestation') @{ FAKE_GH_AUTH = '1' } $true
Assert-Rc $r 2 'gh without auth and -RequireAttestation'
Assert-NothingInDest $r 'require without auth'
$r = Invoke-Install $fix @('-Version', '1.2.3', '-Dir', '{DEST}', '-NoAttestation') @{ FAKE_GH_VERIFY = '1' } $true
Assert-Rc $r 0 '-NoAttestation skips gh'
Check (-not (Test-Path -LiteralPath $r.ghLog)) 'gh not called'
# a logged-in gh that has no `attestation verify --source-ref --signer-workflow` (an older gh): not checked, not a
# failed verification; -RequireAttestation keeps it an error (install-sh-test.sh has the same cases)
foreach ($old in @('1', 'flags')) {
  $r = Invoke-Install $fix @('-Version', '1.2.3', '-Dir', '{DEST}') @{ FAKE_GH_OLD = $old } $true
  Assert-Rc $r 0 "gh too old ($old): installs"
  Check ($r.out -like '*attestation not checked: gh has no attestation verify with --source-ref and --signer-workflow (update gh)*') "gh too old ($old): not-checked line" "(out: $($r.out); err: $($r.err))"
  $r = Invoke-Install $fix @('-Version', '1.2.3', '-Dir', '{DEST}', '-RequireAttestation') @{ FAKE_GH_OLD = $old } $true
  Assert-Rc $r 2 "gh too old ($old) and -RequireAttestation"
  Check ($r.err -like '*attestation required but not checked: gh has no attestation verify with --source-ref and --signer-workflow (update gh)*') "gh too old ($old) and -RequireAttestation: names the reason" $r.err
  Assert-NothingInDest $r "require with an old gh ($old)"
}

# --- the mode of the child is really the one under test (a probe script prints its language mode) -----------------
$label = "$modeName/mode"
$probe = Join-Path $tmp 'probe.ps1'
[System.IO.File]::WriteAllText($probe, "Write-Output `$ExecutionContext.SessionState.LanguageMode`n", $utf8)
$realScript = $script
$script = $probe
$r = Invoke-Install $fix @('-Version', '1.2.3')
$script = $realScript
if ($script:clm) { Check ($r.out -ceq 'ConstrainedLanguage') 'the child runs in ConstrainedLanguage' $r.out }
else { Check ($r.out -ceq 'FullLanguage') 'the child runs in FullLanguage' $r.out }

# --- cases added with the CI setup item ---------------------------------------------------------------------------------------------
$label = "$modeName/p4"
# a SHA256SUMS with a UTF-8 byte order mark is refused naming line 1 (the raw bytes are checked: reading as text drops the mark)
$bomFile = Join-Path $tmp 'bom.txt'
$bomBytes = [byte[]](0xEF, 0xBB, 0xBF) + $utf8.GetBytes([System.IO.File]::ReadAllText((Join-Path $fix 'SHA256SUMS')))
[System.IO.File]::WriteAllBytes($bomFile, $bomBytes)
$r = Invoke-Install $fix @('-Version', '1.2.3', '-Dir', '{DEST}', '-Sums', $bomFile)
Check ($r.rc -eq 2 -and $r.err -cmatch 'line 1([^0-9]|$)') 'SHA256SUMS with a BOM: exit 2 naming line 1' "(rc $($r.rc): $($r.err))"
Assert-NothingInDest $r 'BOM'
# a TEMP folder with [ ] in its name works (-LiteralPath everywhere)
$brk = Join-Path $tmp 'tm[p]x'
[void][System.IO.Directory]::CreateDirectory($brk)
$r = Invoke-Install $fix @('-Version', '1.2.3', '-Dir', '{DEST}') @{ TEMP = $brk; TMP = $brk; TMPDIR = $brk }
Assert-Rc $r 0 'a TEMP folder with brackets'
Check (Test-SameFile (Join-Path $r.dest $hostDest) (Join-Path $fix $hostAsset)) 'brackets: asset installed'
Check (@(Get-ChildItem -LiteralPath $brk -Force -Filter 'buenzli-install-*' -ErrorAction SilentlyContinue).Count -eq 0) 'brackets: temp folder removed'
# a relative TEMP (TMPDIR off Windows) and a relative seam folder work: both are relative to the run's folder
$relEnv = @{ TEMP = 'tmp'; TMP = 'tmp'; TMPDIR = 'tmp' }
$r = Invoke-Install $fix @('-Version', '1.2.3', '-Dir', '{DEST}') $relEnv
Assert-Rc $r 0 'a relative TEMP'
Check (Test-SameFile (Join-Path $r.dest $hostDest) (Join-Path $fix $hostAsset)) 'relative TEMP: asset installed'
$relEnv['BUENZLI_TEST_DOWNLOAD_DIR'] = 'fix'
$r = Invoke-Install $fix @('-Version', '1.2.3', '-Dir', '{DEST}') $relEnv
Assert-Rc $r 0 'a relative BUENZLI_TEST_DOWNLOAD_DIR'
Check (Test-SameFile (Join-Path $r.dest $hostDest) (Join-Path $fix $hostAsset)) 'relative seam folder: asset installed'
# a target folder with [ ] in its name works too
$brkDest = Join-Path $tmp "de[st]$modeName"
$r = Invoke-Install $fix @('-Version', '1.2.3', '-Dir', $brkDest)
Assert-Rc $r 0 'a -Dir with brackets'
Check (Test-SameFile (Join-Path $brkDest $hostDest) (Join-Path $fix $hostAsset)) 'brackets in -Dir: asset installed'
# a missing ancestor with [ ] in its name is made too (each missing folder is made literally, never through -Path);
# a decoy folder the bracket glob matches (desanc for de[st]anc) exists, so a wildcard read would land there
$brkAnc = Join-Path (Join-Path $tmp "de[st]anc$modeName") 'sub'
$decoy = Join-Path (Join-Path $tmp "desanc$modeName") 'sub'
[void][System.IO.Directory]::CreateDirectory($decoy)
$r = Invoke-Install $fix @('-Version', '1.2.3', '-Dir', $brkAnc)
Assert-Rc $r 0 'a -Dir under a missing ancestor with brackets'
Check (Test-SameFile (Join-Path $brkAnc $hostDest) (Join-Path $fix $hostAsset)) 'brackets in a missing ancestor: asset installed'
Check (@(Get-ChildItem -LiteralPath $decoy -Force -Recurse).Count -eq 0) 'brackets in a missing ancestor: the decoy the glob matches stays empty'
# a leading ~ in -Dir and -Sums is the home folder
$hm = Join-Path $tmp "home$modeName"
[void][System.IO.Directory]::CreateDirectory($hm)
Copy-Item -LiteralPath (Join-Path $fix 'SHA256SUMS') -Destination (Join-Path $hm 'sums')
$r = Invoke-Install $fix @('-Version', '1.2.3', '-Dir', '~/bin dir', '-Sums', '~/sums') @{ HOME = $hm; USERPROFILE = $hm }
Assert-Rc $r 0 '-Dir and -Sums with ~'
Check (Test-SameFile (Join-Path (Join-Path $hm 'bin dir') $hostDest) (Join-Path $fix $hostAsset)) '~ expanded to HOME in -Dir'
# a stale .<name>.<guid>.old of an earlier run (.buenzli.exe.<guid>.old on Windows) is removed
$stale = Join-Path $tmp "stale$modeName"
[void][System.IO.Directory]::CreateDirectory($stale)
$staleOld = Join-Path $stale ".$hostDest.0123456789abcdef0123456789abcdef.old"
[System.IO.File]::WriteAllText($staleOld, 'old', $utf8)
$r = Invoke-Install $fix @('-Version', '1.2.3', '-Dir', $stale)
Assert-Rc $r 0 'install next to a stale .old file'
Check (-not (Test-Path -LiteralPath $staleOld)) 'the stale .old file is removed'
Check (@(Get-ChildItem -LiteralPath $stale -Force).Count -eq 1) 'only the binary is left'

# --- the shared SHA256SUMS case table ----------------------------------------------------------------------------
$label = "$modeName/cases"
$cases = [System.IO.File]::ReadAllText($casesJson, $utf8) | ConvertFrom-Json
$i = 0
foreach ($c in $cases) {
  $f = Join-Path $tmp "case$i.txt"
  $i++
  [System.IO.File]::WriteAllText($f, [string]$c.text, $utf8)
  $r = Invoke-Install $fix @('-Version', '1.2.3', '-Dir', '{DEST}', '-Sums', $f)
  if ($c.expect -is [string]) {
    # parsed: rc 0 (the fixture digests are real), or only the digest (exit 1, "does not match") or the host asset (exit
    # 2, "does not list") differs, as in install-sh-test.sh
    $accepted = ($r.rc -eq 0) -or ($r.rc -eq 1 -and $r.err -like '*does not match*') -or ($r.rc -eq 2 -and $r.err -like '*does not list*')
    Check $accepted "table case '$($c.name)': accepted" "(rc $($r.rc): $($r.err))"
  } else {
    if ($null -ne $c.expect.error) {
      $why = [string]$c.expect.error
      Check ($r.rc -eq 2 -and $r.err.Contains($why)) "table case '$($c.name)': exit 2 $why" "(rc $($r.rc): $($r.err))"
    } else {
      $want = [int]$c.expect.error_line
      Check ($r.rc -eq 2 -and $r.err -cmatch "line $want([^0-9]|$)") "table case '$($c.name)': exit 2 line $want" "(rc $($r.rc): $($r.err))"
    }
    Assert-NothingInDest $r "table case '$($c.name)'"
  }
}

# --- Windows PowerShell 5.1 smoke (Windows only) -----------------------------------------------------------------
if ($onWindows) {
  $label = "$modeName/ps5"
  $ps5 = Get-Command powershell.exe -CommandType Application -ErrorAction SilentlyContinue | Select-Object -First 1
  if ($null -eq $ps5) { [Console]::Out.WriteLine('skip [ps5] powershell.exe not found') }
  elseif ($ps5.Source -ne $mainShell) {
    $shell = $ps5.Source
    $r = Invoke-Install $fix @('-Version', '1.2.3', '-Dir', '{DEST}')
    Assert-Rc $r 0 '5.1: installs'
    Check (Test-SameFile (Join-Path $r.dest 'buenzli.exe') (Join-Path $fix $hostAsset)) '5.1: asset installed'
    $r = Invoke-Install $fixBad @('-Version', '1.2.3', '-Dir', '{DEST}')
    Assert-Rc $r 1 '5.1: mismatch'
    $r = Invoke-Install $fix @('-Version', '1.2.3', '-Dir', '{DEST}') @{ FAKE_GH_VERIFY = '1' } $true
    Assert-Rc $r 1 '5.1: gh verify fails'
    Check ($r.err -like '*no matching attestation*') '5.1: gh stderr passed through' $r.err
    $r = Invoke-Install $fix @('-Version', '1.2.3', '-Dir', '{DEST}') @{} $true
    Assert-Rc $r 0 '5.1: gh verifies'
    $r = Invoke-Install $fix @('-Version', '1.2.3', '-Dir', '{DEST}') @{ FAKE_GH_OLD = 'flags' } $true
    Assert-Rc $r 0 '5.1: gh too old'
    Check ($r.out -like '*attestation not checked: gh has no attestation verify with --source-ref and --signer-workflow (update gh)*') '5.1: gh too old: not-checked line' $r.out
    $r = Invoke-Install $fix @('-Version', '1.2.3') @{}
    Assert-Rc $r 0 '5.1: default dir'
    $r = Invoke-Install $fix @('-Dir', '{DEST}')
    Assert-Rc $r 2 '5.1: usage'
    $brk51 = Join-Path $tmp "tm[p]51$modeName"
    [void][System.IO.Directory]::CreateDirectory($brk51)
    $r = Invoke-Install $fix @('-Version', '1.2.3', '-Dir', '{DEST}') @{ TEMP = $brk51; TMP = $brk51 }
    Assert-Rc $r 0 '5.1: brackets in TEMP'
    Check (Test-SameFile (Join-Path $r.dest 'buenzli.exe') (Join-Path $fix $hostAsset)) '5.1: brackets in TEMP: asset installed'
    $brkDest51 = Join-Path $tmp "de[st]51$modeName"
    $r = Invoke-Install $fix @('-Version', '1.2.3', '-Dir', $brkDest51)
    Assert-Rc $r 0 '5.1: -Dir with brackets'
    Check (Test-SameFile (Join-Path $brkDest51 'buenzli.exe') (Join-Path $fix $hostAsset)) '5.1: brackets in -Dir: asset installed'
    $brkAnc51 = Join-Path (Join-Path $tmp "de[st]anc51$modeName") 'sub'
    $decoy51 = Join-Path (Join-Path $tmp "desanc51$modeName") 'sub'
    [void][System.IO.Directory]::CreateDirectory($decoy51)
    $r = Invoke-Install $fix @('-Version', '1.2.3', '-Dir', $brkAnc51)
    Assert-Rc $r 0 '5.1: -Dir under a missing ancestor with brackets'
    Check (Test-SameFile (Join-Path $brkAnc51 'buenzli.exe') (Join-Path $fix $hostAsset)) '5.1: brackets in a missing ancestor: asset installed'
    Check (@(Get-ChildItem -LiteralPath $decoy51 -Force -Recurse).Count -eq 0) '5.1: brackets in a missing ancestor: the decoy the glob matches stays empty'
    # With HOME and USERPROFILE gone, Windows PowerShell 5.1 derives its automatic $HOME from HOMEDRIVE + HOMEPATH, so this
    # proves the resolution end to end; the script's own third branch ($env:HOMEDRIVE + $env:HOMEPATH) is a fallback for
    # an empty $HOME that no real 5.1 process reaches.
    $hm51 = Join-Path $tmp "home51$modeName"
    [void][System.IO.Directory]::CreateDirectory($hm51)
    $r = Invoke-Install $fix @('-Version', '1.2.3', '-Dir', '~/bin51') @{ HOME = $null; USERPROFILE = $null; HOMEDRIVE = (Split-Path -Qualifier $hm51); HOMEPATH = (Split-Path -NoQualifier $hm51) }
    Assert-Rc $r 0 '5.1: ~ with only HOMEDRIVE/HOMEPATH set'
    Check (Test-Path -LiteralPath (Join-Path (Join-Path $hm51 'bin51') 'buenzli.exe')) '5.1: ~ expanded through HOMEDRIVE/HOMEPATH'

    # The download through curl.exe (never reached under the seam): a fake curl.exe named by BUENZLI_TEST_CURL records its
    # arguments and serves the fixture; Windows PowerShell 5.1 compiles it itself.
    $fcSys = Join-Path $tmp "fakecurl$modeName"
    [void][System.IO.Directory]::CreateDirectory($fcSys)
    $csFile = Join-Path $tmp "fakecurl$modeName.cs"
    [System.IO.File]::WriteAllText($csFile, @'
using System; using System.IO;
public static class FakeCurl { public static int Main(string[] a) {
  File.AppendAllText(Environment.GetEnvironmentVariable("FAKE_CURL_LOG"), string.Join(" ", a) + "\n");
  string url = a[a.Length - 1], outp = null;
  for (int i = 0; i < a.Length - 1; i++) if (a[i] == "-o") outp = a[i + 1];
  File.Copy(Path.Combine(Environment.GetEnvironmentVariable("FAKE_CURL_SRC"), url.Substring(url.LastIndexOf('/') + 1)), outp, true);
  return 0; } }
'@, $utf8)
    $built = & $ps5.Source -NoProfile -NonInteractive -Command "Add-Type -Path '$csFile' -OutputAssembly '$(Join-Path $fcSys 'curl.exe')' -OutputType ConsoleApplication" 2>&1
    if (-not (Test-Path -LiteralPath (Join-Path $fcSys 'curl.exe'))) { Fail "5.1: could not build the fake curl.exe: $built" }
    else {
      $fcLog = Join-Path $tmp "fakecurl$modeName.log"
      $r = Invoke-Install $fix @('-Version', '1.2.3', '-Dir', '{DEST}') @{ BUENZLI_TEST_CURL = (Join-Path $fcSys 'curl.exe'); BUENZLI_TEST_DOWNLOAD_DIR = $null; FAKE_CURL_LOG = $fcLog; FAKE_CURL_SRC = $fix }
      Assert-Rc $r 0 '5.1: downloads through the system curl.exe'
      $calls = @(Get-Content -LiteralPath $fcLog -ErrorAction SilentlyContinue)
      Check ($calls.Count -eq 2) '5.1: curl.exe ran for SHA256SUMS and the asset' ($calls -join ' | ')
      Check (@($calls | Where-Object { $_ -notmatch '-fL --proto =https --proto-redir =https --tlsv1\.2 ' }).Count -eq 0) '5.1: https-only flags, redirects included, TLS 1.2 floor' ($calls -join ' | ')
      Check (@($calls | Where-Object { $_ -notmatch '--connect-timeout 30 --max-time 300 --max-filesize 104857600 ' }).Count -eq 0) '5.1: curl.exe timeouts and byte cap' ($calls -join ' | ')
      Check (Test-SameFile (Join-Path $r.dest 'buenzli.exe') (Join-Path $fix $hostAsset)) '5.1: asset installed through curl.exe'
    }
    $shell = $mainShell
  }
}
}
} finally {
  Remove-Item -LiteralPath $tmp -Recurse -Force -ErrorAction SilentlyContinue
}

if ($failed -gt 0) { [Console]::Out.WriteLine("install-ps1-test: FAILED ($failed)"); exit 1 }
[Console]::Out.WriteLine('install-ps1-test: all passed')
exit 0
