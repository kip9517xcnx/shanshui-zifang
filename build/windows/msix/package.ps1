param(
    [Parameter(Mandatory)][string]$Executable,
    [Parameter(Mandatory)][string]$Arch,
    [Parameter(Mandatory)][string]$Output,
    [string]$Publisher,
    [string]$Certificate,
    [string]$Installer
)

$ErrorActionPreference = 'Stop'
$root = (Resolve-Path (Join-Path $PSScriptRoot '../../..')).Path
$manager = Get-Item -LiteralPath $Executable
$outputPath = [IO.Path]::GetFullPath($Output)
$outputDir = [IO.Path]::GetDirectoryName($outputPath)
$work = Join-Path $outputDir ('.msix-' + [guid]::NewGuid().ToString('N'))

function Find-SdkTool([string]$name) {
    $found = Get-Command $name -CommandType Application -ErrorAction SilentlyContinue | Select-Object -First 1
    if ($found) { return $found.Source }
    $sdk = Join-Path ${env:ProgramFiles(x86)} 'Windows Kits/10/bin'
    $hostArch = [Runtime.InteropServices.RuntimeInformation]::OSArchitecture.ToString().ToLowerInvariant()
    foreach ($version in (Get-ChildItem -Path $sdk -Directory -Filter '10.*' -ErrorAction SilentlyContinue | Sort-Object { [version]$_.Name } -Descending)) {
        $tool = Join-Path $version.FullName "$hostArch/$name"
        if (Test-Path -LiteralPath $tool -PathType Leaf) { return $tool }
    }
    throw "Cannot find $name in PATH or the Windows SDK."
}

# A conversion can place the executable under VFS. Locate the packaged
# application by name and verify its bytes against the built executable.
function Confirm-Executable([string]$packagePath) {
    Add-Type -AssemblyName System.IO.Compression.FileSystem
    $archive = [IO.Compression.ZipFile]::OpenRead($packagePath)
    try {
        $entries = @{}
        foreach ($entry in $archive.Entries) {
            $path = [Uri]::UnescapeDataString($entry.FullName).Replace('\', '/')
            $entries[$path] = $entry
        }
        $managers = @($entries.Keys | Where-Object { [IO.Path]::GetFileName($_) -eq $manager.Name })
        if ($managers.Count -ne 1) { throw "Expected one $($manager.Name) in the MSIX." }
        $stream = $entries[$managers[0]].Open()
        try { $hash = (Get-FileHash -InputStream $stream -Algorithm SHA256).Hash }
        finally { $stream.Dispose() }
        if ($hash -ne (Get-FileHash -LiteralPath $manager.FullName -Algorithm SHA256).Hash) {
            throw "MSIX payload differs from $($manager.FullName)."
        }
    } finally { $archive.Dispose() }
}

[void][IO.Directory]::CreateDirectory($work)
try {
    $result = Join-Path $work 'result.msix'
    if ($Installer) {
        # The Packaging Tool captures an unattended installer on a packaging machine.
        $template = New-Object Xml.XmlDocument
        $template.Load((Join-Path $PSScriptRoot 'template.xml'))
        $conversion = $template.DocumentElement
        $conversion.Installer.Path = (Get-Item -LiteralPath $Installer).FullName
        $conversion.SaveLocation.PackagePath = $result
        $info = $conversion.PackageInformation
        $info.Version = ([IO.File]::ReadAllText((Join-Path $root 'VERSION')).Trim() + '.0')
        $info.Applications.Application.ExecutableName = $manager.Name
        if ($Publisher) { $info.PublisherName = $Publisher }
        $conversionFile = Join-Path $work 'conversion.xml'
        $template.Save($conversionFile)
        & MsixPackagingTool.exe create-package --template $conversionFile
        if ($LASTEXITCODE) { throw "MsixPackagingTool failed ($LASTEXITCODE)." }
    } else {
        $env:TEMP = $work
        $env:TMP = $work
        $opts = @('--config', (Join-Path $root 'build/config.yml'), '--name', $manager.Name,
                  '--executable', $manager.FullName, '--arch', $Arch, '--out', $result,
                  '--icon', (Join-Path $root 'build/appicon.png'), '--use-makeappx')
        if ($Publisher) { $opts += @('--publisher', $Publisher) }
        & wails3.exe tool msix @opts
        if ($LASTEXITCODE) { throw "Wails MSIX generation failed ($LASTEXITCODE)." }
    }
    Confirm-Executable $result
    if ($Certificate) {
        $signTool = Find-SdkTool 'signtool.exe'
        & $signTool sign /fd SHA256 /a /f $Certificate $result
        if ($LASTEXITCODE) { throw "MSIX signing failed ($LASTEXITCODE)." }
    }
    if ([IO.File]::Exists($outputPath)) {
        [IO.File]::Replace($result, $outputPath, [NullString]::Value)
    } else {
        [IO.File]::Move($result, $outputPath)
    }
    Write-Output "Created $outputPath"
} finally {
    if ([IO.Path]::GetDirectoryName([IO.Path]::GetFullPath($work)) -eq $outputDir) {
        Remove-Item -LiteralPath $work -Recurse -Force
    }
}
