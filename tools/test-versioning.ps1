# Exercise real git commits in an isolated repository.
$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot
$fixture = Join-Path $root ('.cache/test-versioning-' + [guid]::NewGuid().ToString('N'))
$utf8 = New-Object Text.UTF8Encoding($false)
[void][IO.Directory]::CreateDirectory($fixture)

function Invoke-FixtureGit {
    param([string[]]$Arguments, [switch]$ExpectFailure)
    $output = & git -C $fixture @Arguments 2>&1
    if ($ExpectFailure) {
        if ($LASTEXITCODE -eq 0) { throw 'Git operation unexpectedly succeeded.' }
    } elseif ($LASTEXITCODE -ne 0) {
        throw ($output -join "`n")
    }
    return $output
}

function Write-FixtureFile {
    param([string]$Path, [string]$Text)
    [IO.File]::WriteAllText((Join-Path $fixture $Path), $Text, $utf8)
}

function Assert-FixtureVersion {
    param([string]$Expected)
    $committed = (Invoke-FixtureGit -Arguments @('show', 'HEAD:VERSION')) -join "`n"
    if ($committed.Trim() -ne $Expected) { throw "Unexpected committed version $committed" }
    if ([IO.File]::ReadAllText((Join-Path $fixture 'VERSION')).Trim() -ne $Expected) {
        throw 'Working version differs from the committed version.'
    }
    & (Join-Path $fixture 'tools/stamp-winres-info.ps1') -Root $fixture -Check | Out-Null
    $status = @(Invoke-FixtureGit -Arguments @('status', '--porcelain'))
    if ($status.Count) { throw ('Fixture is dirty: ' + ($status -join ' ')) }
}

$files = @('.githooks/pre-commit', '.githooks/post-commit', '.gitattributes', 'tools/prepare-commit.ps1',
    'tools/stamp-winres-info.ps1', 'build/config.yml', 'build/windows/info.json')
foreach ($relativePath in $files) {
    $target = Join-Path $fixture $relativePath
    [void][IO.Directory]::CreateDirectory([IO.Path]::GetDirectoryName($target))
    Copy-Item -LiteralPath (Join-Path $root $relativePath) -Destination $target
}
Write-FixtureFile -Path 'VERSION' -Text "1.0.0`n"
Invoke-FixtureGit -Arguments @('init', '--quiet') | Out-Null
Invoke-FixtureGit -Arguments @('config', 'user.name', 'ShanShui Dev') | Out-Null
Invoke-FixtureGit -Arguments @('config', 'user.email', 'dev@shanshui.local') | Out-Null
Invoke-FixtureGit -Arguments @('config', 'core.hooksPath', '.githooks') | Out-Null
& (Join-Path $fixture 'tools/stamp-winres-info.ps1') -Root $fixture | Out-Null
Invoke-FixtureGit -Arguments @('add', '--all') | Out-Null
Invoke-FixtureGit -Arguments @('update-index', '--chmod=+x', '.githooks/pre-commit', '.githooks/post-commit') | Out-Null
Invoke-FixtureGit -Arguments @('commit', '--quiet', '-m', 'Initial fixture') | Out-Null
Assert-FixtureVersion -Expected '1.0.0'

Write-FixtureFile -Path 'notes.txt' -Text 'first change'
Invoke-FixtureGit -Arguments @('add', '--', 'notes.txt') | Out-Null
Invoke-FixtureGit -Arguments @('commit', '--quiet', '-m', 'First change') | Out-Null
Assert-FixtureVersion -Expected '1.0.1'

# Repeated preparation after a later hook failure keeps the same version.
Write-FixtureFile -Path '.githooks/commit-msg' -Text "#!/bin/sh`nexit 1`n"
Write-FixtureFile -Path 'notes.txt' -Text 'second change'
Invoke-FixtureGit -Arguments @('add', '--', 'notes.txt') | Out-Null
Invoke-FixtureGit -Arguments @('commit', '--quiet', '-m', 'Rejected change') -ExpectFailure | Out-Null
$prepared = (Invoke-FixtureGit -Arguments @('show', ':VERSION')) -join "`n"
if ($prepared.Trim() -ne '1.0.2') { throw 'Failed commit did not prepare 1.0.2.' }
Remove-Item -LiteralPath (Join-Path $fixture '.githooks/commit-msg')
Invoke-FixtureGit -Arguments @('commit', '--quiet', '-m', 'Retried change') | Out-Null
Assert-FixtureVersion -Expected '1.0.2'

# Partial commits retain the unrelated staged file.
Write-FixtureFile -Path 'notes.txt' -Text 'partial change'
Write-FixtureFile -Path 'pending.txt' -Text 'later change'
Invoke-FixtureGit -Arguments @('add', '--', 'pending.txt') | Out-Null
Invoke-FixtureGit -Arguments @('commit', '--quiet', '-m', 'Partial commit', '--', 'notes.txt') | Out-Null
$pending = @(Invoke-FixtureGit -Arguments @('diff', '--cached', '--name-only'))
if ($pending.Count -ne 1 -or $pending[0] -ne 'pending.txt') {
    throw 'Partial commit changed the unrelated staged file.'
}
Invoke-FixtureGit -Arguments @('commit', '--quiet', '-m', 'Commit pending change') | Out-Null
Assert-FixtureVersion -Expected '1.0.4'

Write-FixtureFile -Path 'VERSION' -Text "1.1.0`n"
Invoke-FixtureGit -Arguments @('add', '--', 'VERSION') | Out-Null
Invoke-FixtureGit -Arguments @('commit', '--quiet', '-m', 'Select next minor version') | Out-Null
Assert-FixtureVersion -Expected '1.1.0'

Write-FixtureFile -Path 'VERSION' -Text "1.0.9`n"
Invoke-FixtureGit -Arguments @('add', '--', 'VERSION') | Out-Null
Invoke-FixtureGit -Arguments @('commit', '--quiet', '-m', 'Reject version rollback') -ExpectFailure | Out-Null
Write-FixtureFile -Path 'VERSION' -Text "1.1.0`n"
Invoke-FixtureGit -Arguments @('add', '--', 'VERSION') | Out-Null
Assert-FixtureVersion -Expected '1.1.0'

# Stamping validates all metadata before changing files.
$configPath = Join-Path $fixture 'build/config.yml'
$config = [IO.File]::ReadAllText($configPath)
$broken = $config.Replace('version: "1.1.0"', 'application_version: "1.1.0"')
Write-FixtureFile -Path 'build/config.yml' -Text $broken
$infoPath = Join-Path $fixture 'build/windows/info.json'
$originalInfo = [IO.File]::ReadAllText($infoPath)
$failed = $false
try { & (Join-Path $fixture 'tools/stamp-winres-info.ps1') -Root $fixture | Out-Null } catch { $failed = $true }
if (!$failed -or [IO.File]::ReadAllText($infoPath) -ne $originalInfo) {
    throw 'Invalid metadata was accepted or another file was modified.'
}
Write-FixtureFile -Path 'build/config.yml' -Text $config

# Unstaged version-related edits remain outside the commit.
Write-FixtureFile -Path 'notes.txt' -Text 'third change'
Invoke-FixtureGit -Arguments @('add', '--', 'notes.txt') | Out-Null
Write-FixtureFile -Path 'build/config.yml' -Text ($config + "`n# pending config edit`n")
$versionBefore = [IO.File]::ReadAllText((Join-Path $fixture 'VERSION'))
Invoke-FixtureGit -Arguments @('commit', '--quiet', '-m', 'Preserve pending config') -ExpectFailure | Out-Null
if ([IO.File]::ReadAllText((Join-Path $fixture 'VERSION')) -ne $versionBefore) {
    throw 'Rejected commit changed VERSION.'
}
Invoke-FixtureGit -Arguments @('add', '--', 'build/config.yml') | Out-Null
Invoke-FixtureGit -Arguments @('commit', '--quiet', '-m', 'Include config change') | Out-Null
Assert-FixtureVersion -Expected '1.1.1'

$info = [IO.File]::ReadAllText($infoPath)
Write-FixtureFile -Path 'build/windows/info.json' -Text $info.Replace('1.1.1', '0.0.9')
$drift = [IO.File]::ReadAllText($infoPath)
$failed = $false
try { & (Join-Path $fixture 'tools/stamp-winres-info.ps1') -Root $fixture -Check | Out-Null } catch { $failed = $true }
if (!$failed -or [IO.File]::ReadAllText($infoPath) -ne $drift) {
    throw 'Read-only version check accepted or rewrote mismatched metadata.'
}
& (Join-Path $fixture 'tools/stamp-winres-info.ps1') -Root $fixture | Out-Null
Assert-FixtureVersion -Expected '1.1.1'

Write-FixtureFile -Path 'VERSION' -Text "1.1.65535`n"
Invoke-FixtureGit -Arguments @('add', '--', 'VERSION') | Out-Null
Invoke-FixtureGit -Arguments @('commit', '--quiet', '-m', 'Select maximum patch') | Out-Null
Assert-FixtureVersion -Expected '1.1.65535'
Write-FixtureFile -Path 'notes.txt' -Text 'overflow check'
Invoke-FixtureGit -Arguments @('add', '--', 'notes.txt') | Out-Null
Invoke-FixtureGit -Arguments @('commit', '--quiet', '-m', 'Reject patch overflow') -ExpectFailure | Out-Null
if ([IO.File]::ReadAllText((Join-Path $fixture 'VERSION')).Trim() -ne '1.1.65535') {
    throw 'Patch overflow changed VERSION.'
}

Write-Output 'PASS version commits, retries, partial commits, explicit versions, rollback, metadata checks and overflow'
