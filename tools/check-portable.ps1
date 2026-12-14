param(
    [string]$Exe = ""
)
$ErrorActionPreference = 'Stop'
$root = Resolve-Path (Join-Path $PSScriptRoot '..')
if (-not $Exe) {
    $version = (Get-Content (Join-Path $root 'VERSION') -Raw).Trim()
    $Exe = Join-Path $root "release\shanshui-$version-windows-amd64\shanshui.exe"
}
$Exe = (Resolve-Path $Exe).Path
$temp = Join-Path ([System.IO.Path]::GetTempPath()) ("shanshui-portable-" + [Guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Force $temp | Out-Null
$copy = Join-Path $temp 'shanshui.exe'
Copy-Item $Exe $copy

$oldTest = $env:SHANSHUI_TEST
$oldData = $env:SHANSHUI_DATA_DIR
$env:SHANSHUI_TEST = '1'
Remove-Item Env:SHANSHUI_DATA_DIR -ErrorAction SilentlyContinue
try {
    $proc = Start-Process -FilePath $copy -WorkingDirectory $temp -PassThru
    Start-Sleep -Seconds 6
    $dirs = @(
        (Join-Path $temp 'data'),
        (Join-Path $temp 'data\webview2'),
        (Join-Path $temp 'data\webview2-browser'),
        (Join-Path $temp 'data\logs')
    )
    $missing = @($dirs | Where-Object { -not (Test-Path $_) })
    $alive = -not $proc.HasExited
    if (-not $proc.HasExited) { Stop-Process -Id $proc.Id -Force -ErrorAction SilentlyContinue }
    Start-Sleep -Seconds 1
    $marker = Join-Path $temp 'data\upgrade-marker.txt'
    Set-Content $marker -Value 'keep' -Encoding ASCII
    # Simulate replacing the executable while keeping data/ (same build).
    Copy-Item $Exe $copy -Force
    $proc2 = Start-Process -FilePath $copy -WorkingDirectory $temp -PassThru
    Start-Sleep -Seconds 5
    $preserved = Test-Path $marker
    if (-not $proc2.HasExited) { Stop-Process -Id $proc2.Id -Force -ErrorAction SilentlyContinue }
    Start-Sleep -Seconds 1
    $ok = ($missing.Count -eq 0) -and $alive -and $preserved
    Write-Output ("PORTABLE_OK=" + $ok + " dir=" + $temp + " missing=" + ($missing -join ',') + " alive=" + $alive + " preserved=" + $preserved)
    if (-not $ok) { exit 2 }
}
finally {
    if ($null -ne $oldTest) { $env:SHANSHUI_TEST = $oldTest } else { Remove-Item Env:SHANSHUI_TEST -ErrorAction SilentlyContinue }
    if ($null -ne $oldData) { $env:SHANSHUI_DATA_DIR = $oldData } else { Remove-Item Env:SHANSHUI_DATA_DIR -ErrorAction SilentlyContinue }
    Start-Sleep -Seconds 1
    Remove-Item $temp -Recurse -Force -ErrorAction SilentlyContinue
}

