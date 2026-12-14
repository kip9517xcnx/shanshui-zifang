param(
    [string]$Root,
    [switch]$AfterCommit
)

$ErrorActionPreference = 'Stop'
if (-not $Root) {
    $Root = Split-Path -Parent $PSScriptRoot
}
$Root = [IO.Path]::GetFullPath($Root)
$versionFiles = @('VERSION', 'build/config.yml', 'build/windows/info.json')
$utf8 = New-Object System.Text.UTF8Encoding($false)

function Invoke-VersionGit {
    param([string[]]$Arguments)
    $output = & git -C $Root @Arguments
    if ($LASTEXITCODE -ne 0) {
        throw "Git operation failed with exit code $LASTEXITCODE"
    }
    return $output
}

function Read-CommitVersion {
    param([string]$Text)
    if ($Text -cnotmatch '^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$') {
        throw "Invalid application version '$Text'. Use major.minor.patch."
    }
    $parsed = [version]$Text
    if ($parsed.Major -gt 65535 -or $parsed.Minor -gt 65535 -or $parsed.Build -gt 65535) {
        throw 'Application version exceeds the Windows resource limit of 65535 per component.'
    }
    return $parsed
}

if ($AfterCommit) {
    # Git uses a temporary index for commits restricted to named paths.
    # Reconcile only committed metadata with the regular worktree index.
    Remove-Item Env:GIT_INDEX_FILE -ErrorAction SilentlyContinue
    $committedPaths = @()
    foreach ($relativePath in $versionFiles) {
        & git -C $Root diff HEAD --quiet -- $relativePath
        if ($LASTEXITCODE -eq 0) {
            $committedPaths += $relativePath
        } elseif ($LASTEXITCODE -ne 1) {
            throw "Could not inspect committed metadata in $relativePath."
        }
    }
    if ($committedPaths.Count) {
        Invoke-VersionGit -Arguments (@('add', '--') + $committedPaths) | Out-Null
    }
    return
}

$pending = @(Invoke-VersionGit -Arguments @('diff', '--cached', '--name-only'))
if ($pending.Count -eq 0) {
    return
}

# These files are updated together. Refuse to absorb unstaged edits into a commit.
foreach ($relativePath in $versionFiles) {
    & git -C $Root diff --quiet -- $relativePath
    if ($LASTEXITCODE -eq 1) {
        throw "Stage or resolve the unstaged edits in $relativePath before committing."
    }
    if ($LASTEXITCODE -ne 0) {
        throw "Could not inspect $relativePath."
    }
}

$currentText = (Invoke-VersionGit -Arguments @('show', ':VERSION')) -join "`n"
$currentText = $currentText.Trim()
$current = Read-CommitVersion -Text $currentText
$target = $currentText
& git -C $Root rev-parse --verify --quiet HEAD | Out-Null
if ($LASTEXITCODE -eq 0) {
    $previousText = (Invoke-VersionGit -Arguments @('show', 'HEAD:VERSION')) -join "`n"
    $previous = Read-CommitVersion -Text $previousText.Trim()
    if ($current -lt $previous) {
        throw "Application version $currentText is older than HEAD version $previous."
    }
    if ($current -eq $previous) {
        if ($current.Build -eq 65535) {
            throw 'Patch version reached 65535. Set the next minor or major version in VERSION.'
        }
        $target = '{0}.{1}.{2}' -f $current.Major, $current.Minor, ($current.Build + 1)
    }
} elseif ($LASTEXITCODE -ne 1) {
    throw 'Could not inspect the current commit.'
}

$originalFiles = @{}
foreach ($relativePath in $versionFiles) {
    $path = Join-Path $Root $relativePath
    $originalFiles[$path] = [IO.File]::ReadAllBytes($path)
}
try {
    $versionPath = Join-Path $Root 'VERSION'
    $contents = [IO.File]::ReadAllText($versionPath, [Text.Encoding]::UTF8)
    $lineEnding = if ($contents.Contains("`r`n")) { "`r`n" } else { "`n" }
    if ($target -ne $currentText) {
        [IO.File]::WriteAllText($versionPath, $target + $lineEnding, $utf8)
    }
    & (Join-Path $PSScriptRoot 'stamp-winres-info.ps1') -Root $Root | Out-Null
    Invoke-VersionGit -Arguments (@('add', '--') + $versionFiles) | Out-Null
} catch {
    foreach ($path in $originalFiles.Keys) {
        [IO.File]::WriteAllBytes($path, $originalFiles[$path])
    }
    throw
}

Write-Output "Prepared application version $target for this commit"
