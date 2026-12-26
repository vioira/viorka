# Parse the actual Panel clipboard text and run it offline in Windows PowerShell
# and PowerShell 7. Only the Windows system paths and download are substituted.
$ErrorActionPreference = 'Stop'
Push-Location (Join-Path $PSScriptRoot '..')
try {
    $json = @'
import {buildInstallScript as install, buildUninstallScript as uninstall} from "./src/components/registration/install-script.ts";
const panel = 'https://[::1]:8143', token = 'a'.repeat(64);
console.log(JSON.stringify({
    single: install(panel, token),
    batch: install(panel, token, undefined, true, 'https://proxy.test/gh/'),
    replace: install(panel, token, 'b'.repeat(64), false, 'https://ghfast.top'),
    longProxy: install(panel, token, undefined, false, 'https://proxy.test/' + 'x'.repeat(1200)),
    header: install(panel, token, undefined, false, 'https://proxy.test/' + 'x'.repeat(420), false, 'A'.repeat(192)),
    interactive: install(panel),
    uninstall: uninstall(),
}));
'@ | node --experimental-strip-types --input-type=module -
    if ($LASTEXITCODE) { throw 'Generating commands failed' }
    $commands = $json | ConvertFrom-Json
} finally { Pop-Location }

$dir = Join-Path ([IO.Path]::GetTempPath()) ("Viorka tests " + [guid]::NewGuid())
$null = New-Item -ItemType Directory -Path $dir
$fixture = @'
param($Action,$Url,$GitHubProxy,[switch]$Registration,$ReenrollNode,[switch]$TokenStdin)
if ($args.Count) { throw 'Unexpected installer arguments' }
if ($case -eq 'uninstall') {
    if ($Action -ne 'uninstall' -or $PSBoundParameters.Count -ne 1) { throw 'Unsafe uninstall' }
} else {
    if ($Action -ne 'install' -or $Url -ne 'https://[::1]:8143') { throw 'Wrong origin' }
    if ($Registration.IsPresent -ne ($case -eq 'batch')) { throw 'Wrong registration mode' }
    if ($GitHubProxy -ne $expectedProxy) { throw 'Wrong proxy' }
    if ($ReenrollNode -ne $expectedNode) { throw 'Wrong node' }
    if ($TokenStdin.IsPresent -ne ($case -ne 'interactive')) { throw 'Wrong input mode' }
    $expectedInput = 'a' * 64
    if ($case -eq 'header') { $expectedInput += '.' + ('41' * 192) }
    if ($TokenStdin -and ($input -join '') -cne $expectedInput) { throw 'Wrong stdin' }
}
if ($case -eq 'installError') { throw 'Fixture failed' }
'installed'
'@
function Test-Download {
    $url = 'https://raw.githubusercontent.com/vioira/viorka-agent/main/install.ps1'
    if ($expectedProxy) { $url = "$expectedProxy/$url" }
    if ($args[-1] -cne $url -or $args[-3] -ne '-o' -or ($args -join ' ') -match 'a{64}') {
        throw 'Unexpected download arguments'
    }
    Set-Content -LiteralPath $args[-2] -Value $fixture -Encoding ASCII
    $global:LASTEXITCODE = if ($case -eq 'downloadError') { 22 } else { 0 }
}
try {
    foreach ($case in 'single','batch','replace','longProxy','header','interactive','uninstall','downloadError','installError') {
        $expectedProxy = switch ($case) {
            'batch' { 'https://proxy.test/gh' }
            'replace' { 'https://ghfast.top' }
            'longProxy' { 'https://proxy.test/' + ('x' * 1200) }
            'header' { 'https://proxy.test/' + ('x' * 420) }
        }
        $expectedNode = if ($case -eq 'replace') { 'b' * 64 }
        $line = if ($case.EndsWith('Error')) { $commands.single } else { $commands.$case }
        # Interactive PowerShell must wait for the last line of a pasted command.
        foreach ($break in [regex]::Matches($line, "\n")) {
            $errors = $null
            [void][System.Management.Automation.Language.Parser]::ParseInput(
                $line.Substring(0, $break.Index), [ref]$null, [ref]$errors)
            if (!($errors | Where-Object IncompleteInput)) { throw "Premature execution: $case" }
        }
        [void][scriptblock]::Create($line)
        $offline = $line.Replace('[Environment]::GetFolderPath("ProgramFiles")', '$dir')
        $offline = $offline.Replace('"$([Environment]::SystemDirectory)\curl.exe"', 'Test-Download')
        if ($offline.Contains('curl.exe') -or $offline.Contains('GetFolderPath') -or !$offline.Contains('Test-Download')) {
            throw 'Unrecognized bootstrap'
        }
        try {
            $output = & ([scriptblock]::Create($offline))
            if ($case.EndsWith('Error') -or ($output -join '') -cne 'installed') { throw "Wrong result: $case" }
        } catch {
            if (!(($case -eq 'downloadError' -and $_.Exception.Message -eq 'Download failed') -or
                  ($case -eq 'installError' -and $_.Exception.Message -eq 'Fixture failed'))) { throw }
        }
        if (Get-ChildItem -LiteralPath $dir -Force) { throw 'Installer was not cleaned up' }
        Write-Host "Passed: $case"
    }
} finally {
    Remove-Item -LiteralPath $dir -Force -Recurse
}
