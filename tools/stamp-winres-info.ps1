param(
    [string]$Root,
    [switch]$Check
)

# Keep the Windows resource version (build/windows/info.json) and the Wails
# config version (build/config.yml) identical to VERSION. Called from the
# generate:syso task so the exe metadata never lags the application version.
# Files are read and written as UTF-8 explicitly: Windows PowerShell 5.1
# otherwise reads UTF-8 without a BOM as ANSI and mangles Chinese text.
$ErrorActionPreference = "Stop"
if (-not $Root) {
    $Root = Split-Path -Parent (Split-Path -Parent $PSCommandPath)
}
$versionPath = Join-Path $Root "VERSION"
if (-not (Test-Path $versionPath)) {
    throw "VERSION not found: $versionPath"
}
$utf8 = New-Object System.Text.UTF8Encoding($false)
$version = [System.IO.File]::ReadAllText($versionPath, [System.Text.Encoding]::UTF8).Trim()
if ($version -cnotmatch '^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$') {
    throw "VERSION is not x.y.z: '$version'"
}

$parsedVersion = [version]$version
if ($parsedVersion.Major -gt 65535 -or $parsedVersion.Minor -gt 65535 -or $parsedVersion.Build -gt 65535) {
    throw 'VERSION exceeds the Windows resource limit of 65535 per component.'
}
$updates = @{}

$infoPath = Join-Path $Root "build/windows/info.json"
if (Test-Path $infoPath) {
    $info = [System.IO.File]::ReadAllText($infoPath, [System.Text.Encoding]::UTF8)
    $null = $info | ConvertFrom-Json
    foreach ($field in @('file_version', 'product_version', 'FileVersion', 'ProductVersion')) {
        $pattern = '("' + $field + '"\s*:\s*")[^"]*(")'
        if ([regex]::Matches($info, $pattern).Count -eq 0) {
            throw "Missing Windows version field $field."
        }
        $info = [regex]::Replace($info, $pattern, ('${1}' + $version + '${2}'))
    }
    $updates[$infoPath] = $info
}

$configPath = Join-Path $Root "build/config.yml"
if (Test-Path $configPath) {
    $config = [System.IO.File]::ReadAllText($configPath, [System.Text.Encoding]::UTF8)
    $pattern = '(?m)^([ \t]*version:[ \t]*")[^"\r\n]*(".*)$'
    if ([regex]::Matches($config, $pattern).Count -eq 0) {
        throw 'Missing application version in build/config.yml.'
    }
    $config = [regex]::Replace($config, $pattern, ('${1}' + $version + '${2}'))
    $updates[$configPath] = $config
}

foreach ($path in $updates.Keys) {
    if ([IO.File]::ReadAllText($path, [Text.Encoding]::UTF8) -ne $updates[$path]) {
        if ($Check) {
            throw "Version metadata in $path differs from VERSION $version."
        }
        [IO.File]::WriteAllText($path, $updates[$path], $utf8)
    }
}

Write-Output "Windows version metadata matches $version"
