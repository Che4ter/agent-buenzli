# The gate suite `powershell: PSScriptAnalyzer`: lints the files given as arguments (the list of
# `scripts/lint-files powershell`; the caller refuses an empty or failing list) with the PSScriptAnalyzer version pinned
# in harnesses/toolchains.txt (`psscriptanalyzer <version>`) and the settings harnesses/PSScriptAnalyzerSettings.psd1.
# The module is saved into a fresh temp folder that goes first on PSModulePath (never the user's module folders), with
# Save-PSResource -Version (PSResourceGet, PowerShell 7.4 and later), else Save-Module -RequiredVersion. Needs the network.
# Usage: pwsh -NoProfile -File scripts/lint-powershell.ps1 <file>...   Exit 0 when no file has a record, 1 when one
# has, 2 when the pin, the module (fetch or import) or a file is missing.
$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
$root = Split-Path -Parent $PSScriptRoot
if ($args.Count -eq 0) { [Console]::Error.WriteLine('lint-powershell: no files given'); exit 2 }

$pin = @(Get-Content -LiteralPath (Join-Path (Join-Path $root 'harnesses') 'toolchains.txt') |
    Where-Object { $_ -cmatch '^psscriptanalyzer\s' } | ForEach-Object { ($_ -split '\s+')[1] })
if ($pin.Count -ne 1 -or $pin[0] -cnotmatch '^[0-9]+\.[0-9]+\.[0-9]+\z') {
  [Console]::Error.WriteLine('lint-powershell: no single psscriptanalyzer <version> row in harnesses/toolchains.txt')
  exit 2
}
$version = $pin[0]
$settings = Join-Path (Join-Path $root 'harnesses') 'PSScriptAnalyzerSettings.psd1'

$mods = Join-Path ([System.IO.Path]::GetTempPath()) ('buenzli-pssa-' + [guid]::NewGuid().ToString('N'))
[void][System.IO.Directory]::CreateDirectory($mods)
try {
  # A failed fetch or import is exit 2 (a missing tool), never exit 1 (records found).
  try {
    if (Get-Command Save-PSResource -ErrorAction SilentlyContinue) {
      Save-PSResource -Name PSScriptAnalyzer -Version $version -Repository PSGallery -TrustRepository -Path $mods -Quiet
    } else {
      Save-Module -Name PSScriptAnalyzer -RequiredVersion $version -Repository PSGallery -Path $mods -Force
    }
    $env:PSModulePath = $mods + [System.IO.Path]::PathSeparator + $env:PSModulePath
    Import-Module PSScriptAnalyzer -RequiredVersion $version
  } catch {
    [Console]::Error.WriteLine("lint-powershell: cannot fetch PSScriptAnalyzer ${version}: $($_.Exception.Message)")
    exit 2
  }
  $loaded = (Get-Module PSScriptAnalyzer).Version.ToString()
  if ($loaded -ne $version) { [Console]::Error.WriteLine("lint-powershell: loaded PSScriptAnalyzer $loaded, pinned $version"); exit 2 }

  $records = 0
  foreach ($f in $args) {
    $path = Join-Path $root ([string]$f)
    if (-not (Test-Path -LiteralPath $path -PathType Leaf)) { [Console]::Error.WriteLine("lint-powershell: not a file: $f"); exit 2 }
    # -Severity Warning alone would drop the Error and ParseError records (a file that does not parse gives no other).
    foreach ($r in @(Invoke-ScriptAnalyzer -Path $path -Settings $settings -Severity Warning, Error, ParseError)) {
      $records++
      [Console]::Out.WriteLine("${f}:$($r.Line):$($r.Column): $($r.Severity) $($r.RuleName): $($r.Message)")
    }
  }
  [Console]::Out.WriteLine("lint-powershell: PSScriptAnalyzer $version, $($args.Count) files, $records records")
  if ($records -gt 0) { exit 1 }
  exit 0
} finally {
  Remove-Item -LiteralPath $mods -Recurse -Force -ErrorAction SilentlyContinue
}
