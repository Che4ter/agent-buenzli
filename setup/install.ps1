# Installs the buenzli release binary for this host, checked against the SHA256SUMS of the tagged commit.
# The PowerShell twin of install.sh (same semantics, messages and exit codes); Windows PowerShell 5.1 and PowerShell 7.
#   install.ps1 -Version X.Y.Z [-Repo OWNER/REPO] [-Dir DIR] [-Sums FILE] [-RequireAttestation | -NoAttestation]
# Trust anchor: SHA256SUMS of the tag v<version> (fetched from raw.githubusercontent.com, or -Sums FILE). The
# asset is downloaded from the release v<version> and must match its line there; the file is untrusted input
# and read strictly (core/process/public-release.md "Release assets and SHA256SUMS"; the --check input of GNU
# coreutils sha256sum(1)): 64 lowercase hex digits, two spaces or " *", an asset name; one trailing CR is
# stripped; the final newline is optional; an empty line, a duplicate name, a name outside the asset grammar or
# any other line stops with exit 2 naming the line number (INPUT-02). Lines end at LF only. A NUL byte anywhere in
# the file stops with exit 2 "contains a NUL byte".
# Attestation: when gh is on PATH, logged in and its `gh attestation verify` has --source-ref and --signer-workflow,
# that command also checks the asset (repo, tag ref, release workflow); otherwise one line "attestation not
# checked: <why>". -RequireAttestation makes that an error (exit 2), -NoAttestation skips it. A failed verify is
# exit 1 (gh's own message is passed through).
# Result: DIR\buenzli.exe (buenzli on a non-Windows host; default DIR is $env:LOCALAPPDATA\Programs\buenzli, or
# ~/.local/bin off Windows), written through a random temp name and a move after all checks (off Windows one mv -f,
# an atomic rename like install.sh's; on Windows the old file is renamed aside first, since a running .exe cannot be
# overwritten); a stale
# .<name>.<guid>.old of an earlier run (.buenzli.exe.<guid>.old on Windows) is removed; the last stdout
# line is "buenzli <version>: <path>". This script never edits a profile or PATH.
# Constrained Language Mode (locked-down Windows machines): the script calls no .NET method and creates no .NET object
# where CLM runs it (only cmdlets, core-type methods and static property reads); the two guarded FullLanguage-only
# branches (stderr through [Console]::Error, TLS 1.2 for 5.1) never run under CLM. In CLM stderr goes through
# Write-Error, so there each message is wrapped in PowerShell's error text.
# Size cap: a download over 104857600 bytes (a byte count, INPUT-03) is refused, with curl.exe (--max-filesize) and
# after Invoke-WebRequest (-TimeoutSec 300; the size is checked on the finished file).
# Download: Windows PowerShell 5.1 runs on .NET Framework, whose Invoke-WebRequest often offers no TLS 1.2, and CLM
# forbids setting ServicePointManager; so on Windows PowerShell 5.1 the script downloads with
# %SystemRoot%\System32\curl.exe (Windows 10 1803 and later; Schannel uses the OS TLS defaults), https only, redirects
# included. Without that file it falls back to Invoke-WebRequest (FullLanguage 5.1 enables TLS 1.2 first), which
# fails on 5.1 under CLM and then exits 2 naming TLS 1.2. PowerShell 7 (any OS) uses Invoke-WebRequest.
# Test seam (tests only): BUENZLI_TEST_DOWNLOAD_DIR is a folder that stands in for both download URLs (a file named
# like the last URL segment) and receives urls.log, one requested URL per line (a notice on stderr says it is set).
# Exit: 0 installed; 1 verification failed (sum or attestation); 2 usage, platform, missing tool, download.
# No param() block: PowerShell would bind by position, accept prefixes and exit 1 on a missing value. The
# arguments are parsed by hand like install.sh (case-insensitive exact names), every usage error is exit 2.
$Version = ''
$Repo = 'Che4ter/agent-buenzli'
$Dir = ''
$Sums = ''
$RequireAttestation = $false
$NoAttestation = $false

$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'

# stderr: the plain line through [Console]::Error in FullLanguage; Constrained Language Mode refuses that call (the
# branch never runs there), so there it is Write-Error, the one writer CLM allows (an error record, wrapped).
function Write-Err([string]$Text) {
  if ($ExecutionContext.SessionState.LanguageMode -eq 'FullLanguage') {
    [Console]::Error.WriteLine($Text)
  } else {
    Write-Error -Message $Text -ErrorAction Continue
  }
}

function Exit-Install([int]$Code, [string]$Message) {
  Write-Err "install.ps1: $Message"
  exit $Code
}

function Write-Line([string]$Text) {
  Write-Output $Text
}

# A relative path becomes absolute against the current folder (no .NET path call: CLM refuses them).
# A leading ~ (alone, or before / or \) is the home folder. A drive-relative path (C:foo) is not resolved.
function Get-FullPath([string]$Path) {
  if ($Path -cmatch '^~([\\/]|\z)') {
    # HOME, else USERPROFILE, else HOMEDRIVE + HOMEPATH (Windows PowerShell 5.1 may leave $HOME unset).
    $home1 = $HOME
    if ([string]::IsNullOrEmpty($home1)) { $home1 = $env:USERPROFILE }
    if ([string]::IsNullOrEmpty($home1)) { $home1 = $env:HOMEDRIVE + $env:HOMEPATH }
    $Path = $home1 + $Path.Substring(1)
  }
  if (Split-Path -Path $Path -IsAbsolute) { return $Path }
  return (Join-Path (Get-Location).ProviderPath $Path)
}

# -Destination and -OutFile read wildcards on Windows PowerShell 5.1 and take no -LiteralPath twin, and an escape differs
# between 5.1 and 7. So no path with [ ] * ? goes into them: the cmdlet runs inside the destination folder (Push-Location
# -LiteralPath) and gets the file name alone, which is a fixed or random name without those characters.
# New-Item has no -LiteralPath on 5.1, so every missing folder, each missing ancestor first, is made from its parent
# (Push-Location -LiteralPath) with -Name (a literal name). Defensive: its -Path did not expand [ ] in the tests, even with
# a folder the pattern matches. A missing root is an error.
function New-Folder {
  [Diagnostics.CodeAnalysis.SuppressMessageAttribute('PSUseShouldProcessForStateChangingFunctions', '', Justification = 'reason: internal helper of a script without -WhatIf; ShouldProcess would be a dead switch')]
  param([string]$Path)
  $Path = Get-FullPath $Path
  if (Test-Path -LiteralPath $Path -PathType Container) { return }
  $parent = Split-Path -Parent $Path
  if ($parent -eq '') { throw "no such drive or root: $Path" }
  if (-not (Test-Path -LiteralPath $parent -PathType Container)) { New-Folder $parent }
  Push-Location -LiteralPath $parent
  try { New-Item -ItemType Directory -Name (Split-Path -Leaf $Path) -Force -ErrorAction Stop | Out-Null } finally { Pop-Location }
}
# Both verbs run inside the destination folder (Push-Location -LiteralPath) and name the target by its leaf alone: the
# copy because -Destination reads wildcards (above); the move because it is always inside one folder here (temp name ->
# target, target -> aside), so it is Rename-Item -NewName, which takes a literal name (target is moved aside first, so
# it does not exist when a new file takes its name).
function Invoke-InFolder([string]$Path, [string]$Verb, [string]$Source) {
  # absolute before the Push-Location: a relative source or destination would be read from the new folder
  $Path = Get-FullPath $Path
  if ($Source -ne '') { $Source = Get-FullPath $Source }
  $folder = Split-Path -Parent $Path
  $leaf = Split-Path -Leaf $Path
  Push-Location -LiteralPath $folder
  try {
    if ($Verb -eq 'copy') { Copy-Item -LiteralPath $Source -Destination $leaf -ErrorAction Stop }
    else { Rename-Item -LiteralPath $Source -NewName $leaf -ErrorAction Stop }
  } finally {
    Pop-Location
  }
}

$work = $null
$tmpfile = $null
try {
  $usage = 'usage: install.ps1 -Version X.Y.Z [-Repo OWNER/REPO] [-Dir DIR] [-Sums FILE] [-RequireAttestation | -NoAttestation]'
  $i = 0
  while ($i -lt $args.Count) {
    $arg = [string]$args[$i]
    switch ($arg.ToLowerInvariant()) {
      { $_ -in '-version', '-repo', '-dir', '-sums' } {
        if ($i + 1 -ge $args.Count) { Exit-Install 2 "$arg needs a value" }
        $value = [string]$args[$i + 1]
        switch ($_) {
          '-version' { $Version = $value }
          '-repo' { $Repo = $value }
          '-dir' { $Dir = $value }
          '-sums' { $Sums = $value }
        }
        $i += 2
        break
      }
      '-requireattestation' { $RequireAttestation = $true; $i++; break }
      '-noattestation' { $NoAttestation = $true; $i++; break }
      default { Exit-Install 2 "unknown argument: $arg ($usage)" }
    }
  }
  if ($RequireAttestation -and $NoAttestation) {
    Exit-Install 2 '-RequireAttestation and -NoAttestation exclude each other'
  }
  if ($Version -eq '') { Exit-Install 2 '-Version X.Y.Z is required' }
  # \z, not $: in .NET `$` also matches before a final newline.
  if ($Version -cnotmatch '^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?\z') {
    Exit-Install 2 "-Version must look like X.Y.Z, got: $Version"
  }
  if ($Repo -cnotmatch '^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+\z') {
    Exit-Install 2 "-Repo must be OWNER/REPO, got: $Repo"
  }
  foreach ($seg in $Repo.Split('/')) {
    if ($seg -ceq '.' -or $seg -ceq '..') { Exit-Install 2 "-Repo must be OWNER/REPO, got: $Repo" }
  }

  # --- the platform (the mapping of Buenzli.Binary.Platform) ---------------------------------------------------
  $onWindows = $true
  if ($PSVersionTable.PSVersion.Major -ge 6) { $onWindows = [bool]$IsWindows }
  if ($onWindows) {
    $os = 'windows'
    $raw = $env:PROCESSOR_ARCHITEW6432
    if ([string]::IsNullOrEmpty($raw)) { $raw = $env:PROCESSOR_ARCHITECTURE }
    if ([string]::IsNullOrEmpty($raw)) {
      Exit-Install 2 'no buenzli binary for windows/unknown (PROCESSOR_ARCHITECTURE is not set)'
    }
  } else {
    if ($IsMacOS) { $os = 'darwin' }
    elseif ($IsLinux) { $os = 'linux' }
    else { Exit-Install 2 'no buenzli binary for this operating system' }
    # uname from PATH, else from the usual folders; the error names the real reason (INPUT-01).
    $uname = Get-Command uname -CommandType Application -ErrorAction SilentlyContinue | Select-Object -First 1
    $unamePath = $null
    if ($null -ne $uname) { $unamePath = $uname.Source }
    elseif (Test-Path -LiteralPath '/usr/bin/uname' -PathType Leaf) { $unamePath = '/usr/bin/uname' }
    elseif (Test-Path -LiteralPath '/bin/uname' -PathType Leaf) { $unamePath = '/bin/uname' }
    if ($null -eq $unamePath) { Exit-Install 2 'cannot read the processor architecture: uname -m failed (uname not found on PATH, /usr/bin or /bin)' }
    try {
      $raw = ("$(& $unamePath -m)").Trim()
    } catch {
      Exit-Install 2 "cannot read the processor architecture: uname -m failed ($($_.Exception.Message))"
    }
    if ($LASTEXITCODE -ne 0) { Exit-Install 2 "cannot read the processor architecture: uname -m failed (exit $LASTEXITCODE)" }
  }
  switch ($raw.ToLowerInvariant()) {
    { $_ -in 'x86_64', 'amd64', 'x64' } { $arch = 'amd64'; break }
    { $_ -in 'aarch64', 'arm64' } { $arch = 'arm64'; break }
    default { Exit-Install 2 "no buenzli binary for $os/$raw" }
  }
  $asset = "buenzli-$os-$arch"
  $destName = 'buenzli'
  if ($os -eq 'windows') { $asset = "$asset.exe"; $destName = 'buenzli.exe' }

  # --- the target folder ---------------------------------------------------------------------------------------
  if ($Dir -eq '') {
    if ($onWindows) {
      if ([string]::IsNullOrEmpty($env:LOCALAPPDATA)) { Exit-Install 2 'no -Dir given and LOCALAPPDATA is not set' }
      $Dir = Join-Path (Join-Path $env:LOCALAPPDATA 'Programs') 'buenzli'
    } elseif (-not [string]::IsNullOrEmpty($env:XDG_BIN_HOME)) {
      $Dir = $env:XDG_BIN_HOME
    } elseif (-not [string]::IsNullOrEmpty($env:HOME)) {
      $Dir = Join-Path (Join-Path $env:HOME '.local') 'bin'
    } else {
      Exit-Install 2 'no -Dir given and neither XDG_BIN_HOME nor HOME is set'
    }
  }
  # Every path below goes through -LiteralPath, so a folder that starts with "-" or holds [ ] is just a name.
  $Dir = Get-FullPath $Dir

  # --- tools ---------------------------------------------------------------------------------------------------
  $tempBase = ''
  if ($onWindows) {
    if (-not [string]::IsNullOrEmpty($env:TEMP)) { $tempBase = $env:TEMP } else { $tempBase = $env:TMP }
  } elseif (-not [string]::IsNullOrEmpty($env:TMPDIR)) { $tempBase = $env:TMPDIR }
  else { $tempBase = '/tmp' }
  if ([string]::IsNullOrEmpty($tempBase)) { Exit-Install 2 'cannot create a temp folder' }
  # absolute: Invoke-InFolder reads the files from another folder
  $work = Join-Path (Get-FullPath $tempBase) ('buenzli-install-' + [guid]::NewGuid().ToString('N'))
  try {
    New-Folder $work
  } catch {
    Exit-Install 2 'cannot create a temp folder'
  }

  # Test seam: a folder that stands in for both download URLs (SHA256SUMS too, unless -Sums is given). Never set
  # it in production: say so on every run where it is active.
  if (-not [string]::IsNullOrEmpty($env:BUENZLI_TEST_DOWNLOAD_DIR)) {
    Write-Err "install.ps1: BUENZLI_TEST_DOWNLOAD_DIR is set (test seam): downloads come from $($env:BUENZLI_TEST_DOWNLOAD_DIR)"
  }

  if (-not [string]::IsNullOrEmpty($env:BUENZLI_TEST_CURL)) {
    Write-Err "install.ps1: BUENZLI_TEST_CURL is set (test seam): Windows PowerShell 5.1 downloads with $($env:BUENZLI_TEST_CURL)"
  }

  function Get-Remote([string]$Url, [string]$Out) {
    $seam = $env:BUENZLI_TEST_DOWNLOAD_DIR
    if (-not [string]::IsNullOrEmpty($seam)) { $seam = Get-FullPath $seam }
    if (-not [string]::IsNullOrEmpty($seam)) {
      Add-Content -LiteralPath (Join-Path $seam 'urls.log') -Value $Url
      $src = Join-Path $seam $Url.Substring($Url.LastIndexOf('/') + 1)
      if (-not (Test-Path -LiteralPath $src -PathType Leaf)) { throw "not found: $Url" }
      Invoke-InFolder $Out 'copy' $src
      return
    }
    $curl = ''
    if ($onWindows -and $PSVersionTable.PSVersion.Major -lt 6) {
      # Test seam BUENZLI_TEST_CURL (tests only, announced on stderr at the start): the curl.exe to run instead of the system one.
      if (-not [string]::IsNullOrEmpty($env:BUENZLI_TEST_CURL)) { $curl = $env:BUENZLI_TEST_CURL }
      elseif (-not [string]::IsNullOrEmpty($env:SystemRoot)) { $curl = Join-Path (Join-Path $env:SystemRoot 'System32') 'curl.exe' }
    }
    if ($curl -ne '') {
      if (Test-Path -LiteralPath $curl -PathType Leaf) {
        $got = Invoke-Native $curl @('-fL', '--proto', '=https', '--proto-redir', '=https', '--tlsv1.2', '--connect-timeout', '30',
          '--max-time', '300', '--max-filesize', '104857600', '-sS', '-o', $Out, $Url)
        if ($got.Code -ne 0) { throw "curl.exe failed ($($got.Code)): $($got.Output)" }
        return
      }
    }
    $full = ($ExecutionContext.SessionState.LanguageMode -eq 'FullLanguage')
    if ($full -and $PSVersionTable.PSVersion.Major -lt 6) {
      # Windows PowerShell 5.1 without curl.exe (Server 2016, Windows 10 before 1803): offer TLS 1.2. Only in
      # FullLanguage; CLM forbids the assignment (the branch never runs there).
      [Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12
    }
    try {
      Push-Location -LiteralPath (Split-Path -Parent $Out)
      try {
        $resp = Invoke-WebRequest -UseBasicParsing -Uri $Url -OutFile (Split-Path -Leaf $Out) -TimeoutSec 300 -PassThru
      } finally {
        Pop-Location
      }
    } catch {
      if (-not $full -and $PSVersionTable.PSVersion.Major -lt 6) {
        Write-Err 'install.ps1: Invoke-WebRequest failed; Windows PowerShell 5.1 under Constrained Language Mode cannot enable TLS 1.2 (needs %SystemRoot%\System32\curl.exe, Windows 10 1803 or later, or PowerShell 7)'
      }
      throw
    }
    # The size cap is in bytes (INPUT-03), the one curl gets above: a larger file is refused and removed.
    if ((Get-Item -LiteralPath $Out).Length -gt 104857600) {
      Remove-Item -LiteralPath $Out -Force -ErrorAction SilentlyContinue
      throw "refusing a download over 104857600 bytes: $Url"
    }
    # 5.1 follows https -> http redirects: refuse a final address that is not https (the body is discarded).
    $final = $null
    $base = $resp.BaseResponse
    if ($null -ne $base.ResponseUri) { $final = $base.ResponseUri }
    elseif ($null -ne $base.RequestMessage) { $final = $base.RequestMessage.RequestUri }
    if ($null -eq $final -or $final.Scheme -ne 'https') {
      Remove-Item -LiteralPath $Out -Force -ErrorAction SilentlyContinue
      throw "refusing a non-https final address for $Url"
    }
  }

  function Invoke-Native([string]$Path, [string[]]$Arguments) {
    # Windows PowerShell 5.1 turns native stderr into error records; with Stop that would throw.
    $ErrorActionPreference = 'Continue'
    $lines = & $Path @Arguments 2>&1 | ForEach-Object { "$_" }
    $code = $LASTEXITCODE
    return @{ Code = $code; Output = (@($lines) -join "`n") }
  }

  # --- SHA256SUMS ----------------------------------------------------------------------------------------------
  $sumsLabel = $Sums
  if ($Sums -eq '') {
    $sumsUrl = "https://raw.githubusercontent.com/$Repo/v$Version/SHA256SUMS"
    $Sums = Join-Path $work 'SHA256SUMS'
    $sumsLabel = $sumsUrl
    try {
      Get-Remote $sumsUrl $Sums
    } catch {
      Exit-Install 2 "cannot fetch $sumsUrl (tag v$Version missing, or no network; $($_.Exception.Message)); pass -Sums FILE to use a local copy"
    }
  } else {
    $Sums = Get-FullPath $Sums
  }
  if (-not (Test-Path -LiteralPath $Sums -PathType Leaf)) { Exit-Install 2 "sums file not found: $Sums" }

  # Strict parse, line by line; the first bad line stops (INPUT-02). expected = the digest of our asset.
  $nameRe = '^buenzli-((linux|darwin)-(amd64|arm64)|windows-(amd64|arm64)\.exe)\z'
  $lineRe = '^(?<digest>[0-9a-f]{64})(  | \*)(?<name>.+)\z'
  # The raw first bytes: a byte order mark (UTF-8, UTF-16, UTF-32) makes line 1 bad, and reading as text would drop or
  # decode it. Byte reading is -AsByteStream on PowerShell 7 and -Encoding Byte on Windows PowerShell 5.1.
  try {
    if ($PSVersionTable.PSVersion.Major -ge 6) { $head = @(Get-Content -LiteralPath $Sums -AsByteStream -TotalCount 4) }
    else { $head = @(Get-Content -LiteralPath $Sums -Encoding Byte -TotalCount 4) }
    $text = Get-Content -LiteralPath $Sums -Raw -Encoding UTF8
  } catch {
    Exit-Install 2 "cannot read $Sums"
  }
  if ($null -eq $text) { $text = '' }
  $bom = $false
  if ($head.Count -ge 3 -and $head[0] -eq 239 -and $head[1] -eq 187 -and $head[2] -eq 191) { $bom = $true }
  if ($head.Count -ge 2 -and (($head[0] -eq 254 -and $head[1] -eq 255) -or ($head[0] -eq 255 -and $head[1] -eq 254))) { $bom = $true }
  if ($head.Count -ge 4 -and $head[0] -eq 0 -and $head[1] -eq 0 -and $head[2] -eq 254 -and $head[3] -eq 255) { $bom = $true }
  if ($bom) { Exit-Install 2 "${sumsLabel}: line 1 is not '<64 lowercase hex digits>  <release asset name>'" }
  if ($text -match '\x00') { Exit-Install 2 "${sumsLabel}: contains a NUL byte" }
  $lines = @()
  if ($text.Length -gt 0) {
    $lines = $text.Split([char]10)                       # LF only: never CR, form feed or U+2028
    if ($lines[$lines.Length - 1].Length -eq 0) {        # the optional final newline
      $lines = $lines[0..($lines.Length - 2)]
    }
  }
  $seen = @{}
  $expected = $null
  $n = 0
  foreach ($line in $lines) {
    $n++
    if ($line -cmatch '\r\z') { $line = $line.Substring(0, $line.Length - 1) }
    $m = [regex]::Match($line, $lineRe)
    if (-not $m.Success -or -not [regex]::IsMatch($m.Groups['name'].Value, $nameRe)) {
      Exit-Install 2 "${sumsLabel}: line $n is not '<64 lowercase hex digits>  <release asset name>'"
    }
    $name = $m.Groups['name'].Value
    if ($seen.ContainsKey($name)) { Exit-Install 2 "${sumsLabel}: line $n repeats $name" }
    $seen[$name] = $true
    if ($name -ceq $asset) { $expected = $m.Groups['digest'].Value }
  }
  if ($null -eq $expected) { Exit-Install 2 "$sumsLabel does not list $asset" }

  # --- download and check --------------------------------------------------------------------------------------
  $url = "https://github.com/$Repo/releases/download/v$Version/$asset"
  $file = Join-Path $work $asset
  try {
    Get-Remote $url $file
  } catch {
    Exit-Install 2 "cannot download $url (release v$Version not published, no asset for $asset, or no network; $($_.Exception.Message))"
  }
  try {
    # Get-FileHash: CLM forbids the .NET hash classes. (A Windows PowerShell 5.1 child of pwsh 7 inherits PSModulePath and
    # may not load its own Microsoft.PowerShell.Utility: the test resets PSModulePath for 5.1; windows-latest run
    # 48240886768 had "cannot hash the download".)
    $actual = (Get-FileHash -LiteralPath $file -Algorithm SHA256).Hash.ToLowerInvariant()
  } catch {
    $why = $_.Exception.Message
    $actual = $null
    # Windows PowerShell 5.1 under CLM: Get-FileHash (a script function there) fails creating a type. certutil.exe
    # prints the digest on its own line (spaces between byte pairs on old systems); exactly one such line is accepted.
    if ($onWindows -and -not [string]::IsNullOrEmpty($env:SystemRoot) -and $ExecutionContext.SessionState.LanguageMode -ne 'FullLanguage') {
      $certutil = Join-Path (Join-Path $env:SystemRoot 'System32') 'certutil.exe'
      if (Test-Path -LiteralPath $certutil -PathType Leaf) {
        $cu = Invoke-Native $certutil @('-hashfile', $file, 'SHA256')
        $digests = @($cu.Output.Split([char]10) | ForEach-Object { $_ -replace '\s', '' } | Where-Object { $_ -cmatch '^[0-9a-fA-F]{64}\z' })
        if ($cu.Code -eq 0 -and $digests.Count -eq 1) { $actual = $digests[0].ToLowerInvariant() }
      }
    }
    if ($null -eq $actual) { Exit-Install 2 "cannot hash the download: $why" }
  }
  if ($actual -cne $expected) {
    Exit-Install 1 "$asset does not match $sumsLabel (expected $expected, got $actual); nothing installed"
  }

  # --- attestation ---------------------------------------------------------------------------------------------
  # The help of `gh attestation verify` lists both flags the verify below passes (install.sh reads the same help).
  function Test-GhVerifyFlag([string]$Gh) {
    $help = (Invoke-Native $Gh @('attestation', 'verify', '--help')).Output
    return ($help.Contains('--source-ref') -and $help.Contains('--signer-workflow'))
  }
  function Skip-Attestation([string]$Why) {
    if ($RequireAttestation) { Exit-Install 2 "attestation required but not checked: $Why" }
    Write-Line "attestation not checked: $Why"
  }
  if ($NoAttestation) {
    Write-Line 'attestation not checked: -NoAttestation'
  } else {
    $gh = Get-Command gh -CommandType Application -ErrorAction SilentlyContinue | Select-Object -First 1
    if ($null -eq $gh) {
      Skip-Attestation 'gh not found'
    } elseif ((Invoke-Native $gh.Source @('auth', 'status')).Code -ne 0) {
      Skip-Attestation 'gh is not logged in'
    } elseif (-not (Test-GhVerifyFlag $gh.Source)) {
      # an older gh (no attestation command set, or a verify without these flags) is no failed verification
      Skip-Attestation 'gh has no attestation verify with --source-ref and --signer-workflow (update gh)'
    } else {
      $verify = Invoke-Native $gh.Source @('attestation', 'verify', $file, '--repo', $Repo,
        '--source-ref', "refs/tags/v$Version", '--signer-workflow', "$Repo/.github/workflows/release.yml")
      if ($verify.Code -ne 0) {
        if ($verify.Output -ne '') { Write-Err $verify.Output }
        Exit-Install 1 "attestation of $asset failed (gh attestation verify, output above); nothing installed"
      }
      Write-Line "attestation verified: $asset"
    }
  }

  # --- install: random temp name next to the target, then a move -----------------------------------------------
  try {
    New-Folder $Dir
  } catch {
    Exit-Install 2 "cannot create $Dir"
  }
  $target = Join-Path $Dir $destName
  # A stale .<name>.<guid>.old of an earlier run (the old binary was still running then) is removed now.
  foreach ($old in @(Get-ChildItem -LiteralPath $Dir -Force -Filter ".$destName.*.old" -ErrorAction SilentlyContinue)) {
    if ($old.Name -cmatch '^\.[A-Za-z.]+\.[0-9a-f]{32}\.old\z') { Remove-Item -LiteralPath $old.FullName -Force -ErrorAction SilentlyContinue }
  }
  $tmpfile = Join-Path $Dir (".$destName." + [guid]::NewGuid().ToString('N') + '.tmp')
  try {
    Invoke-InFolder $tmpfile 'copy' $file
  } catch {
    Exit-Install 2 "cannot write ${tmpfile}: $($_.Exception.Message)"
  }
  if (-not $onWindows) {
    # chmod from PATH, else from the usual folders (a test PATH may lack it).
    $chmod = Get-Command chmod -CommandType Application -ErrorAction SilentlyContinue | Select-Object -First 1
    $chmodPath = $null
    if ($null -ne $chmod) { $chmodPath = $chmod.Source }
    elseif (Test-Path -LiteralPath '/bin/chmod' -PathType Leaf) { $chmodPath = '/bin/chmod' }
    elseif (Test-Path -LiteralPath '/usr/bin/chmod' -PathType Leaf) { $chmodPath = '/usr/bin/chmod' }
    if ($null -eq $chmodPath -or (Invoke-Native $chmodPath @('755', $tmpfile)).Code -ne 0) {
      Exit-Install 2 "cannot chmod $tmpfile"
    }
  }
  if ($onWindows) {
    # A running buenzli.exe cannot be overwritten but can be renamed: move the old one aside, the new one in.
    $aside = $null
    if (Test-Path -LiteralPath $target) {
      $aside = Join-Path $Dir (".$destName." + [guid]::NewGuid().ToString('N') + '.old')
      try {
        Invoke-InFolder $aside 'move' $target
      } catch {
        Exit-Install 2 "cannot replace $target (is it running?): $($_.Exception.Message)"
      }
    }
    try {
      Invoke-InFolder $target 'move' $tmpfile
    } catch {
      if ($null -ne $aside) { try { Invoke-InFolder $target 'move' $aside } catch { Write-Err "install.ps1: cannot restore $target from $aside" } }
      Exit-Install 2 "cannot move the binary to ${target}: $($_.Exception.Message)"
    }
    if ($null -ne $aside) { Remove-Item -LiteralPath $aside -Force -ErrorAction SilentlyContinue }
  } else {
    # Off Windows the replace is one rename(2) onto the target (mv -f, as install.sh does; the temp name is in the same
    # folder), so DIR/buenzli always exists. No cmdlet is documented as an atomic replace (Move-Item -Force and
    # Rename-Item make no such promise) and CLM forbids the .NET File.Move, so it is the native mv, found like chmod.
    $mv = Get-Command mv -CommandType Application -ErrorAction SilentlyContinue | Select-Object -First 1
    $mvPath = $null
    if ($null -ne $mv) { $mvPath = $mv.Source }
    elseif (Test-Path -LiteralPath '/bin/mv' -PathType Leaf) { $mvPath = '/bin/mv' }
    elseif (Test-Path -LiteralPath '/usr/bin/mv' -PathType Leaf) { $mvPath = '/usr/bin/mv' }
    if ($null -eq $mvPath) { Exit-Install 2 "cannot move the binary to ${target}: mv not found on PATH, /bin or /usr/bin" }
    $moved = Invoke-Native $mvPath @('-f', '--', $tmpfile, $target)
    if ($moved.Code -ne 0) { Exit-Install 2 "cannot move the binary to ${target}: $($moved.Output)" }
  }
  $tmpfile = $null

  $sep = ':'
  if ($onWindows) { $sep = ';' }
  $onPath = $false
  foreach ($p in ([string]$env:PATH).Split($sep)) {
    if ($p.Length -eq 0) { continue }
    $a = $p -replace '[\\/]+$', ''
    $b = $Dir -replace '[\\/]+$', ''
    if ($onWindows) { if ($a -ieq $b) { $onPath = $true } } elseif ($a -ceq $b) { $onPath = $true }
  }
  if (-not $onPath) {
    Write-Line "$Dir is not on PATH; add it yourself (this script does not edit your shell profile)"
  }
  Write-Line "buenzli ${Version}: $target"
} catch {
  Write-Err "install.ps1: unexpected failure: $($_.Exception.Message)"
  exit 2
} finally {
  if ($null -ne $tmpfile) { Remove-Item -LiteralPath $tmpfile -Force -ErrorAction SilentlyContinue }
  if ($null -ne $work) { Remove-Item -LiteralPath $work -Recurse -Force -ErrorAction SilentlyContinue }
}
exit 0
