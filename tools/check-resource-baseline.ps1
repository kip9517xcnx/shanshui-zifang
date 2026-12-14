<#
.SYNOPSIS
  Runs the browserhost self-test repeatedly and records a portable resource baseline.
.DESCRIPTION
  Builds a GUI-subsystem browserhost spike, runs it with isolated data folders,
  and checks that no WebView2/browserhost child processes survive each run.
  It never shows a console window (windowsgui build) or focuses a window.
#>
param(
    [int]$Runs = 3
)

$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot
$go = (Get-Command go.exe -ErrorAction SilentlyContinue).Source
if (-not $go) { $go = 'C:\Program Files\Go\bin\go.exe' }
if (-not (Test-Path $go)) { throw "go.exe not found" }

if (Test-Path (Join-Path $root '.cache\gomod')) {
    $env:GOMODCACHE = Join-Path $root '.cache\gomod'
    $env:GOCACHE = Join-Path $root '.cache\gobuild'
    $env:GOTMPDIR = Join-Path $root '.cache\gotmp'
    $env:GOPATH = Join-Path $root '.cache\gopath'
}
$env:GOTELEMETRY = 'off'

$work = Join-Path $root '.tmp_resource_baseline'
Remove-Item $work -Recurse -Force -ErrorAction SilentlyContinue
New-Item -ItemType Directory -Force $work | Out-Null
$exe = Join-Path $root 'bin\browserhost-spike.exe'
New-Item -ItemType Directory -Force (Split-Path -Parent $exe) | Out-Null

$buildOut = Join-Path $work 'build.out.txt'
$buildErr = Join-Path $work 'build.err.txt'
$build = Start-Process -FilePath $go -ArgumentList @(
    'build', '-ldflags=-H=windowsgui', '-o', $exe, './cmd/browserhost-spike'
) -WorkingDirectory $root -NoNewWindow -Wait -PassThru -RedirectStandardOutput $buildOut -RedirectStandardError $buildErr
if ($build.ExitCode -ne 0) {
    Get-Content $buildErr -ErrorAction SilentlyContinue | Select-Object -First 40
    throw "browserhost build failed with exit code $($build.ExitCode)"
}
$exeHash = (Get-FileHash $exe -Algorithm SHA256).Hash

$runsResult = @()
for ($i = 1; $i -le $Runs; $i++) {
    $runDir = Join-Path $work "run$i"
    New-Item -ItemType Directory -Force $runDir | Out-Null
    $udf = Join-Path $runDir 'udf'
    $resultPath = Join-Path $runDir 'result.json'
    $outPath = Join-Path $runDir 'stdout.txt'
    $errPath = Join-Path $runDir 'stderr.txt'
    $started = Get-Date
    $proc = Start-Process -FilePath $exe -ArgumentList @('-user-data', $udf, '-result', $resultPath) `
        -WorkingDirectory $root -PassThru -WindowStyle Hidden `
        -RedirectStandardOutput $outPath -RedirectStandardError $errPath
    $exited = $proc.WaitForExit(90000)
    if (-not $exited) {
        try { $proc.Kill() } catch {}
        throw "browserhost run $i did not exit within 90s"
    }
    $elapsed = [math]::Round(((Get-Date) - $started).TotalSeconds, 2)
    $result = $null
    if (Test-Path $resultPath) { $result = Get-Content $resultPath -Raw | ConvertFrom-Json }

    Start-Sleep -Milliseconds 500
    $orphans = @(Get-CimInstance Win32_Process -Filter "name='msedgewebview2.exe'" -ErrorAction SilentlyContinue |
        Where-Object { $_.CommandLine -and $_.CommandLine.Contains($udf) })
    $immediateOrphans = $orphans.Count
    $settleStarted = Get-Date
    while ($orphans.Count -gt 0 -and ((Get-Date) - $settleStarted).TotalSeconds -lt 10) {
        Start-Sleep -Milliseconds 250
        $orphans = @(Get-CimInstance Win32_Process -Filter "name='msedgewebview2.exe'" -ErrorAction SilentlyContinue |
            Where-Object { $_.CommandLine -and $_.CommandLine.Contains($udf) })
    }
    $settleMs = [math]::Round(((Get-Date) - $settleStarted).TotalMilliseconds)
    $runsResult += [ordered]@{
        run                     = $i
        exitCode                = $proc.ExitCode
        elapsedSeconds          = $elapsed
        selftestOK              = if ($result) { [bool]$result.ok } else { $false }
        checks                  = if ($result) { @($result.checks).Count } else { 0 }
        orphanWebview2Immediate = $immediateOrphans
        orphanWebview2Settled   = $orphans.Count
        settleMilliseconds      = $settleMs
        udf                     = $udf
    }
    if (-not $result -or -not $result.ok) {
        Get-Content $errPath -ErrorAction SilentlyContinue | Select-Object -First 40
        throw "browserhost selftest run $i failed"
    }
    if ($orphans.Count -ne 0) {
        throw "browserhost run $i left $($orphans.Count) WebView2 processes after 10s"
    }
}

Start-Sleep -Milliseconds 500
$remainingBrowserhost = @(Get-Process -Name 'browserhost-spike' -ErrorAction SilentlyContinue)
$remainingWebview = @(Get-CimInstance Win32_Process -Filter "name='msedgewebview2.exe'" -ErrorAction SilentlyContinue |
    Where-Object { $_.CommandLine -and $_.CommandLine.Contains($work) })

$report = [ordered]@{
    timestamp           = (Get-Date).ToString('o')
    runs                = $Runs
    exeSha256           = $exeHash
    exeBytes            = (Get-Item $exe).Length
    selftestRuns        = $runsResult
    remainingBrowserhost = $remainingBrowserhost.Count
    remainingWebview2   = $remainingWebview.Count
    notes               = 'Each browserhost selftest opens two off-screen WebView2 windows, then exits.'
}
$reportPath = Join-Path $root 'docs\m0d\resource-baseline.json'
New-Item -ItemType Directory -Force (Split-Path -Parent $reportPath) | Out-Null
$report | ConvertTo-Json -Depth 8 | Set-Content -Path $reportPath -Encoding UTF8
$report | ConvertTo-Json -Depth 8
if ($remainingBrowserhost.Count -ne 0 -or $remainingWebview.Count -ne 0) {
    throw "resource baseline found surviving processes: browserhost=$($remainingBrowserhost.Count) webview2=$($remainingWebview.Count)"
}
