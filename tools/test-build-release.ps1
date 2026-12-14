# Exercise the actual Windows packaging script with an isolated package tree.
$ErrorActionPreference = 'Stop'
$root = (Resolve-Path (Join-Path $PSScriptRoot '..')).Path
$cache = [IO.Directory]::CreateDirectory((Join-Path $root '.cache')).FullName
$fixture = (New-Item -ItemType Directory -Path (Join-Path $cache ('test-package-' + [guid]::NewGuid().ToString('N')))).FullName
$package = Join-Path $fixture 'release/shanshui-0.0.1-windows-amd64'
$archive = "$package.zip"
$exe = Join-Path $fixture 'bin/shanshui.exe'
$script = Join-Path $fixture 'tools/build-release.ps1'
function Build-Fixture { & $script -Version '0.0.1' -SkipBuild | Out-Null }
function Get-PackageState {
    $files = Get-ChildItem -LiteralPath $package -File -Recurse -Force | Sort-Object FullName
    ($files | ForEach-Object { $_.FullName + ' ' + (Get-FileHash -LiteralPath $_.FullName).Hash }) -join "|"
}
try {
    $inputs = @('LICENSE', 'tools/build-release.ps1', 'internal/mullvadruntime/release.json',
        'internal/mullvadruntime/extractor/License.txt', 'internal/mullvadruntime/extractor/README.md',
        'internal/mullvadruntime/licenses/grab-LICENSE.txt', 'internal/mullvadruntime/licenses/go-download-LICENSE.txt',
        'internal/torruntime/licenses/bine-LICENSE.txt', 'internal/wallet/licenses/THIRD-PARTY.txt',
        'internal/webview2/LICENSE-wails', 'internal/webview2/NOTICE.md',
        'build/licenses/THIRD-PARTY-GO.txt', 'build/licenses/THIRD-PARTY-FRONTEND.txt')
    foreach ($inputFile in $inputs) {
        $target = Join-Path $fixture $inputFile
        [void][IO.Directory]::CreateDirectory([IO.Path]::GetDirectoryName($target))
        Copy-Item -LiteralPath (Join-Path $root $inputFile) -Destination $target
    }
    [void][IO.Directory]::CreateDirectory([IO.Path]::GetDirectoryName($exe))
    [IO.File]::WriteAllText($exe, 'first build')
    [IO.File]::WriteAllText((Join-Path $fixture 'VERSION'), '0.0.1')
    $failed = $false
    try { & $script -Version '0.0.2' -SkipBuild | Out-Null } catch { $failed = $true }
    if (!$failed) { throw 'Packaging accepted a version different from VERSION' }
    if (Test-Path -LiteralPath $archive) { throw 'Version rejection created a package' }
    Build-Fixture
    $metadata = Get-Content -LiteralPath (Join-Path $package 'VERSION.json') -Raw | ConvertFrom-Json
    if ($metadata.name -ne '山水·子房') { throw 'Manifest product name differs from the current brand' }
    if ($metadata.gitCommit -ne 'unknown' -or $metadata.executableSha256 -ne (Get-FileHash -LiteralPath $exe).Hash) {
        throw 'Manifest attributed a fixture to the current checkout or recorded the wrong hash'
    }
    $firstZip = [IO.Compression.ZipFile]::OpenRead($archive)
    try {
        $expectedEntries = @($firstZip.Entries.FullName | Sort-Object)
        $sourceLicense = Join-Path $root 'LICENSE'
        if (![IO.File]::ReadAllText($sourceLicense).Contains('https://github.com/shanshuiapi/shanshui-zifang')) {
            throw 'Project license is missing the original repository URL'
        }
        $licenseEntry = $firstZip.GetEntry('LICENSE')
        if (!$licenseEntry) { throw 'Missing LICENSE at portable ZIP root' }
        $licenseStream = $licenseEntry.Open()
        try { $archivedLicenseHash = (Get-FileHash -InputStream $licenseStream).Hash }
        finally { $licenseStream.Dispose() }
        $sourceLicenseHash = (Get-FileHash -LiteralPath $sourceLicense).Hash
        if ($archivedLicenseHash -ne $sourceLicenseHash -or
            (Get-FileHash -LiteralPath (Join-Path $package 'LICENSE')).Hash -ne $sourceLicenseHash) {
            throw 'Packaged LICENSE differs from the original project license'
        }
        foreach ($license in @('licenses/wails/LICENSE-wails', 'licenses/wails/NOTICE.md',
                'licenses/THIRD-PARTY-GO.txt', 'licenses/THIRD-PARTY-FRONTEND.txt')) {
            $entry = $firstZip.GetEntry($license)
            if (!$entry -or !$entry.Length) { throw "Missing packaged third-party notice: $license" }
        }
    } finally { $firstZip.Dispose() }

    $markers = @('data/wallets/private', 'runtime/installed', 'licenses/notes.txt')
    foreach ($marker in $markers) {
        $target = Join-Path $package $marker
        [void][IO.Directory]::CreateDirectory([IO.Path]::GetDirectoryName($target))
        [IO.File]::WriteAllText($target, 'private marker')
    }
    # Simulate an older expanded installation without the new root license.
    Remove-Item -LiteralPath (Join-Path $package 'LICENSE')
    $oldState = Get-PackageState
    $oldZipHash = (Get-FileHash -LiteralPath $archive).Hash
    [IO.File]::WriteAllText($exe, 'updated build')
    foreach ($lateTarget in @((Join-Path $package 'VERSION.json'), $archive)) {
        $held = [IO.File]::OpenRead($lateTarget)
        try {
            $failed = $false
            try { Build-Fixture } catch { $failed = $true }
            if (!$failed) { throw "Unexpected publish while target is locked: $lateTarget" }
        } finally { $held.Dispose() }
        if ((Get-PackageState) -ne $oldState -or (Get-FileHash -LiteralPath $archive).Hash -ne $oldZipHash) {
            throw "Old package was changed by a failed publish: $lateTarget"
        }
    }
    Build-Fixture
    foreach ($marker in $markers) {
        if ([IO.File]::ReadAllText((Join-Path $package $marker)) -ne 'private marker') { throw "Lost $marker" }
    }
    if ((Get-FileHash -LiteralPath (Join-Path $package 'LICENSE')).Hash -ne $sourceLicenseHash) {
        throw 'Retry did not install the original LICENSE in the existing directory'
    }
    $zip = [IO.Compression.ZipFile]::OpenRead($archive)
    try {
        if (Compare-Object $expectedEntries @($zip.Entries.FullName | Sort-Object)) { throw 'Archive payload changed' }
        $stream = $zip.GetEntry('shanshui.exe').Open()
        try { $hash = (Get-FileHash -InputStream $stream).Hash } finally { $stream.Dispose() }
        if ($hash -ne (Get-FileHash -LiteralPath $exe).Hash -or $hash -ne (Get-FileHash -LiteralPath (Join-Path $package 'shanshui.exe')).Hash) {
            throw 'Retry did not publish the new executable in both formats'
        }
    } finally { $zip.Dispose() }
    Write-Output 'Release publication and rollback passed.'
} finally {
    if ([IO.Path]::GetDirectoryName([IO.Path]::GetFullPath($fixture)) -eq $cache) {
        Remove-Item -LiteralPath $fixture -Recurse -Force
    }
}
