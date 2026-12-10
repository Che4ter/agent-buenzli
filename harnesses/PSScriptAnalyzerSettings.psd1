# PSScriptAnalyzer settings of the repo's own PowerShell (P6b-5). The file list comes only from
# `scripts/lint-files powershell`. No rule is excluded: the scripts never call Write-Host.
@{
    # The same set the gate passes (scripts/lint-powershell.ps1 -Severity), so a run with this file alone keeps parse errors.
    Severity = @('Error', 'Warning', 'ParseError')
    Rules    = @{
        # The installer runs on Windows PowerShell 5.1 and on PowerShell 7.
        PSUseCompatibleSyntax = @{
            Enable         = $true
            TargetVersions = @('5.1', '7.0')
        }
        # A cmdlet of the rule's reference (Windows PowerShell 5.1) must also exist in PowerShell (Core) on the three
        # OSes. The profiles are the ones PSScriptAnalyzer ships for this rule; 6.1.0 is its newest Core profile. A
        # cmdlet that only PowerShell 7 has is not caught here: the 5.1 runs of install-ps1-test.ps1 catch it.
        PSUseCompatibleCmdlets = @{
            compatibility = @('desktop-5.1.14393.206-windows', 'core-6.1.0-windows', 'core-6.1.0-linux',
                'core-6.1.0-macos')
        }
    }
}
