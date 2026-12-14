param(
    [string]$Archive = "",
    [string]$Destination = (Join-Path $PSScriptRoot '..\bin\runtime\mullvad'),
    [string]$SevenZip = ""
)

$ErrorActionPreference = 'Stop'
$release = Get-Content -LiteralPath (Join-Path $PSScriptRoot '..\internal\mullvadruntime\release.json') -Raw | ConvertFrom-Json
$version = $release.version
$sha256 = $release.sha256
$Destination = [IO.Path]::GetFullPath($Destination)
$browserExe = Join-Path $Destination 'Browser\mullvadbrowser.exe'
$versionFile = Join-Path $Destination 'runtime.version'
if ((Test-Path -LiteralPath $browserExe) -and (Test-Path -LiteralPath $versionFile) -and ((Get-Content -LiteralPath $versionFile -Raw).Trim() -eq $version)) {
    Write-Output "Mullvad Browser $version ready"
    return
}

if (-not $SevenZip) {
    $command = Get-Command 7z.exe -ErrorAction SilentlyContinue
    if ($command) { $SevenZip = $command.Source }
    elseif (Test-Path -LiteralPath 'C:\Program Files\7-Zip\7z.exe') { $SevenZip = 'C:\Program Files\7-Zip\7z.exe' }
    else { throw '7-Zip is required to extract the official Mullvad Browser package. Supply -SevenZip with its executable path.' }
}
if (Get-Process mullvadbrowser -ErrorAction SilentlyContinue | Where-Object { $_.Path -eq $browserExe }) {
    throw "Close the Mullvad browser using $browserExe before updating its runtime."
}

$stage = Join-Path ([IO.Path]::GetTempPath()) ('shanshui-mullvad-' + [guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Path $stage | Out-Null
try {
    if (-not $Archive) {
        $Archive = Join-Path $stage "mullvad-browser-$version.exe"
        $url = $release.url
        Invoke-WebRequest -Uri $url -OutFile $Archive
    }
    $Archive = (Resolve-Path -LiteralPath $Archive).Path
    if ((Get-FileHash -LiteralPath $Archive -Algorithm SHA256).Hash.ToLowerInvariant() -ne $sha256) {
        throw 'Mullvad Browser package SHA-256 does not match the pinned official release.'
    }
    & $SevenZip x $Archive "-o$stage" 'Browser\*' -ssc -y -bso0 -bsp0
    if ($LASTEXITCODE -ne 0) { throw "Mullvad Browser extraction failed ($LASTEXITCODE)." }
    if (-not (Test-Path -LiteralPath (Join-Path $stage 'Browser\mullvadbrowser.exe'))) { throw 'The package has no Browser runtime.' }
    New-Item -ItemType Directory -Path $Destination -Force | Out-Null
    Copy-Item -LiteralPath (Join-Path $stage 'Browser') -Destination $Destination -Recurse -Force
    # Executables copied from a low-integrity checkout need Medium integrity for
    # the browser's Windows sandbox. Limit this adjustment to the shipped runtime.
    & icacls $Destination /setintegritylevel '(OI)(CI)M' /T /Q | Out-Null
    if ($LASTEXITCODE -ne 0) { throw 'Setting runtime integrity failed.' }
    Set-Content -LiteralPath $versionFile -Value $version -Encoding ASCII
    Write-Output "Mullvad Browser $version prepared in $Destination"
}
finally {
    $stage = [IO.Path]::GetFullPath($stage)
    $tempRoot = [IO.Path]::GetFullPath([IO.Path]::GetTempPath()).TrimEnd('\') + '\'
    if (-not $stage.StartsWith($tempRoot, [StringComparison]::OrdinalIgnoreCase)) { throw 'Temporary extraction directory is outside the temporary workspace.' }
    Remove-Item -LiteralPath $stage -Recurse -Force
}
