param(
    [string]$Version = "",
    [switch]$SkipBuild
)

$ErrorActionPreference = 'Stop'
$root = Resolve-Path (Join-Path $PSScriptRoot '..')
$versionFile = Join-Path $root 'VERSION'
$sourceVersion = (Get-Content -LiteralPath $versionFile -Raw).Trim()
if ($Version -and $Version -ne $sourceVersion) {
    throw "Package version $Version differs from VERSION $sourceVersion."
}
$Version = $sourceVersion
if (-not ($Version -match '^\d+\.\d+\.\d+$')) {
    throw "invalid version: $Version"
}

$env:GOMODCACHE = Join-Path $root '.cache\gomod'
$env:GOCACHE = Join-Path $root '.cache\gobuild'
$env:GOTMPDIR = Join-Path $root '.cache\gotmp'
$env:GOBIN = Join-Path $root '.bin'
$env:GOPATH = Join-Path $root '.cache\gopath'
$env:GOTELEMETRY = 'off'
$env:npm_config_cache = Join-Path $root '.cache\npm'
$env:PATH = (Join-Path $root '.bin') + ';' + $env:PATH

$exe = Join-Path $root 'bin\shanshui.exe'

$browserRelease = Get-Content -LiteralPath (Join-Path $root 'internal\mullvadruntime\release.json') -Raw | ConvertFrom-Json

$releaseRoot = Join-Path $root 'release'
New-Item -ItemType Directory -Force $releaseRoot | Out-Null
$releaseRoot = (Resolve-Path $releaseRoot).Path
$packageName = "shanshui-$Version-windows-amd64"
$packageDir = Join-Path $releaseRoot $packageName
$zipPath = Join-Path $releaseRoot "$packageName.zip"

function Assert-ReleasePath([string]$path) {
    $current = [IO.Path]::GetFullPath($path)
    $prefix = $releaseRoot + [IO.Path]::DirectorySeparatorChar
    if ($current -ne $releaseRoot -and !$current.StartsWith($prefix, [StringComparison]::OrdinalIgnoreCase)) {
        throw "Path outside release directory: $path"
    }
    while ($true) {
        $item = Get-Item -LiteralPath $current -Force -ErrorAction SilentlyContinue
        if ($item -and ($item.Attributes -band [IO.FileAttributes]::ReparsePoint)) {
            throw "Linked release path: $current"
        }
        if ($current -eq $releaseRoot) { break }
        $current = [IO.Path]::GetDirectoryName($current)
    }
}

function Publish-ReleaseFile([string]$source, [string]$target, [string]$backup = '') {
    Assert-ReleasePath $target
    if ([IO.File]::Exists($target)) {
        if ($backup) { [IO.File]::Replace($source, $target, $backup) }
        else { [IO.File]::Replace($source, $target, [NullString]::Value) }
    } else {
        [IO.File]::Move($source, $target)
    }
}

function Write-ReleasePayload([string]$packageDir) {
    $targetExe = Join-Path $packageDir 'shanshui.exe'
    Copy-Item -LiteralPath $exe -Destination $targetExe
    Copy-Item -LiteralPath (Join-Path $root 'LICENSE') -Destination (Join-Path $packageDir 'LICENSE')
    $licenses = Join-Path $packageDir 'licenses\7zip'
    New-Item -ItemType Directory -Path $licenses -Force | Out-Null
    Copy-Item -LiteralPath (Join-Path $root 'internal\mullvadruntime\extractor\License.txt'), (Join-Path $root 'internal\mullvadruntime\extractor\README.md') -Destination $licenses
    $grabLicense = Join-Path $packageDir 'licenses\grab'
    New-Item -ItemType Directory -Path $grabLicense -Force | Out-Null
    Copy-Item -LiteralPath (Join-Path $root 'internal\mullvadruntime\licenses\grab-LICENSE.txt') -Destination $grabLicense
    $downloadLicense = Join-Path $packageDir 'licenses\go-download'
    New-Item -ItemType Directory -Path $downloadLicense -Force | Out-Null
    Copy-Item -LiteralPath (Join-Path $root 'internal\mullvadruntime\licenses\go-download-LICENSE.txt') -Destination $downloadLicense
    $bineLicense = Join-Path $packageDir 'licenses\bine'
    New-Item -ItemType Directory -Path $bineLicense -Force | Out-Null
    Copy-Item -LiteralPath (Join-Path $root 'internal\torruntime\licenses\bine-LICENSE.txt') -Destination $bineLicense
    $walletLicense = Join-Path $packageDir 'licenses\wallet'
    New-Item -ItemType Directory -Path $walletLicense -Force | Out-Null
    Copy-Item -LiteralPath (Join-Path $root 'internal\wallet\licenses\THIRD-PARTY.txt') -Destination $walletLicense
    $wailsLicense = Join-Path $packageDir 'licenses\wails'
    New-Item -ItemType Directory -Path $wailsLicense -Force | Out-Null
    Copy-Item -LiteralPath (Join-Path $root 'internal\webview2\LICENSE-wails'), (Join-Path $root 'internal\webview2\NOTICE.md') -Destination $wailsLicense
    Copy-Item -LiteralPath (Join-Path $root 'build\licenses\THIRD-PARTY-GO.txt'), (Join-Path $root 'build\licenses\THIRD-PARTY-FRONTEND.txt') -Destination (Join-Path $packageDir 'licenses')
    $hash = (Get-FileHash -LiteralPath $targetExe -Algorithm SHA256).Hash.ToLowerInvariant()
    $size = (Get-Item -LiteralPath $targetExe).Length
    # -SkipBuild can package a binary built before the current checkout.
    # Use its own Windows metadata and Go build information for attribution.
    $productVersion = (Get-Item -LiteralPath $targetExe).VersionInfo.ProductVersion
    if ($productVersion -and $productVersion -ne $Version) {
        throw "Executable version $productVersion differs from package version $Version"
    }
    $commit = 'unknown'
    $modified = $null
    if ($productVersion -and (Get-Command go -ErrorAction SilentlyContinue)) {
        $buildInfo = & go version -m -json $targetExe 2>$null
        if ($LASTEXITCODE -eq 0 -and $buildInfo) {
            $settings = ($buildInfo | ConvertFrom-Json).Settings
            foreach ($setting in $settings) {
                if ($setting.Key -eq 'vcs.revision') { $commit = $setting.Value }
                if ($setting.Key -eq 'vcs.modified') { $modified = $setting.Value -eq 'true' }
            }
        }
    }

    $readme = @"
山水·子房 v$Version 绿色版（Windows 10/11 x64）

启动
  双击 shanshui.exe。首次启动会在 exe 同级创建 data/ 目录。
  在山水·子房中选择浏览器打开，程序会自动在 runtime/browser/<SHA-256>/ 创建浏览器控制程序。
  首次打开浏览器时会询问是否下载 Mullvad Browser $($browserRelease.version)，确认后窗口会显示下载与安装进度。

数据
  data/profiles.dpapi     隧道/站点/凭据/known_hosts；默认 DPAPI，可开启可移植主密码加密
  data/webview2/          管理窗口 WebView2 数据
  data/webview2-browser/  浏览器独立资料
  runtime/browser/        自动生成的浏览器控制程序（按主程序 SHA-256 分目录）
  runtime/mullvad/        首次使用时下载的 Mullvad Browser 组件及上游许可证
  LICENSE                 项目许可与原仓库地址
  licenses/7zip/         内置解包工具的许可证和来源
  licenses/grab/          旧版下载缓存续传库的许可证
  licenses/go-download/   分段下载库的许可证
  licenses/bine/          Tor 控制协议库的许可证
  runtime/tor/            首次使用时下载的 Tor 组件及上游许可证
  data/tor/               Tor 线路状态
  data/wallets/           独立加密的本地钱包
  licenses/wallet/        钱包依赖的第三方许可证
  data/logs/              日志目录

绿色版说明
  - 默认不写系统目录；仅在用户主动开启“开机自启”时写 HKCU Run；删除整个目录即可卸载。
  - 默认加密数据绑定当前 Windows 用户；可在“设置 → 加密与凭据”开启可移植主密码加密，此时启动需要先解锁。
  - 可移植模式会显示一次恢复密钥，请离线保存；主密码和恢复密钥都丢失后无法解密。
  - 需要 WebView2 Evergreen Runtime 157 或更新版本。

校验
  SHA-256: $hash
  版本清单: VERSION.json
"@
    Set-Content -LiteralPath (Join-Path $packageDir 'README.txt') -Value $readme -Encoding UTF8

    $manifest = [ordered]@{
        name = '山水·子房'
        version = $Version
        channel = 'portable'
        os = 'windows'
        arch = 'amd64'
        gitCommit = $commit
        gitModified = $modified
        builtAt = (Get-Date).ToUniversalTime().ToString('o')
        executable = 'shanshui.exe'
        executableSha256 = $hash
        executableBytes = $size
        browserExecutable = "runtime/browser/$hash/shanshui-browser.exe"
        browserExecutableSha256 = $hash
        browserDelivery = 'created from main executable on first use'
        dataLayout = 'data/ next to executable'
        webView2 = 'Evergreen Runtime 157+'
        mullvadBrowser = $browserRelease.version
        mullvadDelivery = 'download on first use'
    }
    $manifest | ConvertTo-Json -Depth 4 | Set-Content -LiteralPath (Join-Path $packageDir 'VERSION.json') -Encoding UTF8
    "$hash *shanshui.exe" | Set-Content -LiteralPath (Join-Path $packageDir 'SHA256SUMS.txt') -Encoding ASCII

    return $hash
}

# The expanded release can already contain a running installation and its data.
# Build the archive from our own clean payload and publish its files individually.
$lockPath = Join-Path $releaseRoot ".pack-$packageName.lock"
Assert-ReleasePath $lockPath
$lock = [IO.FileStream]::new($lockPath, [IO.FileMode]::CreateNew, [IO.FileAccess]::Write, [IO.FileShare]::None, 4096, [IO.FileOptions]::DeleteOnClose)
try {
    if (-not $SkipBuild) {
        $wails = Join-Path $root '.bin\wails3.exe'
        if (-not (Test-Path -LiteralPath $wails)) { throw "wails3 not found: $wails" }
        & $wails build
        if ($LASTEXITCODE -ne 0) { throw "wails3 build failed: $LASTEXITCODE" }
    }
    if (-not [IO.File]::Exists($exe)) { throw "built executable not found: $exe" }
    $work = (New-Item -ItemType Directory -Path (Join-Path $releaseRoot ('.pack-' + [guid]::NewGuid().ToString('N')))).FullName
    $keepBackups = $false
    try {
        $stage = (New-Item -ItemType Directory -Path (Join-Path $work 'payload')).FullName
        $hash = Write-ReleasePayload $stage
        $stagedZip = Join-Path $work 'release.zip'
        Add-Type -AssemblyName System.IO.Compression.FileSystem
        [IO.Compression.ZipFile]::CreateFromDirectory($stage, $stagedZip, [IO.Compression.CompressionLevel]::Optimal, $false)
        $archive = [IO.Compression.ZipFile]::OpenRead($stagedZip)
        try {
            $executables = @($archive.Entries | Where-Object { $_.FullName -like '*.exe' })
            if ($executables.Count -ne 1 -or $executables[0].FullName -ne 'shanshui.exe') {
                throw 'Unexpected executable layout in portable ZIP'
            }
            $stream = $executables[0].Open()
            try { $packedHash = (Get-FileHash -InputStream $stream -Algorithm SHA256).Hash }
            finally { $stream.Dispose() }
            if ($packedHash -ne $hash) { throw 'ZIP executable does not match the staged build' }
        } finally { $archive.Dispose() }
        $zipHash = (Get-FileHash -LiteralPath $stagedZip -Algorithm SHA256).Hash.ToLowerInvariant()

        Assert-ReleasePath $packageDir
        Assert-ReleasePath $zipPath
        $backupRoot = Join-Path $work 'previous'
        $published = [Collections.Generic.Stack[object]]::new()
        $createdDirs = [Collections.Generic.Stack[string]]::new()
        $files = Get-ChildItem -LiteralPath $stage -File -Recurse | Sort-Object { $_.Name -eq 'VERSION.json' }
        $plan = foreach ($file in $files) {
            $relative = $file.FullName.Substring($stage.Length + 1)
            $target = Join-Path $packageDir $relative
            Assert-ReleasePath $target
            if ([IO.Directory]::Exists($target)) { throw "Expected a file at: $target" }
            [pscustomobject]@{ Source = $file.FullName; Target = $target; Backup = (Join-Path $backupRoot $relative) }
        }
        try {
            $directories = @($stage) + @(Get-ChildItem -LiteralPath $stage -Directory -Recurse | Select-Object -ExpandProperty FullName | Sort-Object Length)
            foreach ($dir in $directories) {
                $target = $packageDir + $dir.Substring($stage.Length)
                if (![IO.Directory]::Exists($target)) {
                    [void][IO.Directory]::CreateDirectory($target)
                    $createdDirs.Push($target)
                }
            }
            foreach ($entry in $plan) {
                [void][IO.Directory]::CreateDirectory([IO.Path]::GetDirectoryName($entry.Backup))
                Publish-ReleaseFile $entry.Source $entry.Target $entry.Backup
                $published.Push($entry)
            }
            $publishedExe = Join-Path $packageDir 'shanshui.exe'
            foreach ($file in @($exe, $publishedExe)) {
                if ((Get-FileHash -LiteralPath $file -Algorithm SHA256).Hash -ne $hash) {
                    throw "Executable changed while publishing: $file"
                }
            }
            # This is the final mutation. A locked old ZIP triggers the same rollback.
            Publish-ReleaseFile $stagedZip $zipPath (Join-Path $backupRoot 'release.zip')
        } catch {
            $failure = $_
            while ($published.Count) {
                $entry = $published.Pop()
                try {
                    Assert-ReleasePath $entry.Target
                    if ([IO.File]::Exists($entry.Backup)) {
                        Publish-ReleaseFile $entry.Backup $entry.Target
                    } else {
                        [IO.File]::Delete($entry.Target)
                    }
                } catch {
                    $keepBackups = $true
                    Write-Warning "Could not roll back $($entry.Target): $_"
                }
            }
            while ($createdDirs.Count) {
                $dir = $createdDirs.Pop()
                try { Assert-ReleasePath $dir; [IO.Directory]::Delete($dir, $false) }
                catch { Write-Verbose "Retained release directory $dir ($_)" }
            }
            if ($keepBackups) { throw "Publish failed: $failure. Rollback incomplete. Retained previous files: $backupRoot" }
            throw $failure
        }
    } finally {
        if (!$keepBackups -and [IO.Path]::GetDirectoryName([IO.Path]::GetFullPath($work)) -eq $releaseRoot) {
            Assert-ReleasePath $work
            Remove-Item -LiteralPath $work -Recurse -Force
        }
    }
} finally {
    $lock.Dispose()
}

Write-Output "RELEASE_OK version=$Version dir=$packageDir zip=$zipPath exeSha256=$hash zipSha256=$zipHash"
