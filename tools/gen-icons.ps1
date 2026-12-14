Add-Type -AssemblyName System.Drawing

$ErrorActionPreference = 'Stop'
$root = (Resolve-Path -LiteralPath (Join-Path $PSScriptRoot '..')).Path
New-Item -ItemType Directory -Path "$root\assets" -Force | Out-Null

function BrandIcon([int]$size, [string]$outPath) {
    $bmp = [System.Drawing.Bitmap]::new($size, $size)
    $g = [System.Drawing.Graphics]::FromImage($bmp)
    $g.SmoothingMode = [System.Drawing.Drawing2D.SmoothingMode]::AntiAlias
    $g.TextRenderingHint = [System.Drawing.Text.TextRenderingHint]::ClearTypeGridFit
    $g.Clear([System.Drawing.Color]::Transparent)

    $blue = [System.Drawing.SolidBrush]::new([System.Drawing.Color]::FromArgb(255, 0, 103, 192))
    $path = [System.Drawing.Drawing2D.GraphicsPath]::new()
    $r = [math]::Max(6, [int]($size * 0.22))
    $d = $r * 2
    $path.AddArc(0, 0, $d, $d, 180, 90)
    $path.AddArc($size - $d, 0, $d, $d, 270, 90)
    $path.AddArc($size - $d, $size - $d, $d, $d, 0, 90)
    $path.AddArc(0, $size - $d, $d, $d, 90, 90)
    $path.CloseFigure()
    $g.FillPath($blue, $path)
    $path.Dispose()

    $penWidth = [float][math]::Max(1.4, $size * 0.035)
    $pen = [System.Drawing.Pen]::new([System.Drawing.Color]::White, $penWidth)
    $pen.StartCap = [System.Drawing.Drawing2D.LineCap]::Round
    $pen.EndCap = [System.Drawing.Drawing2D.LineCap]::Round
    $pen.LineJoin = [System.Drawing.Drawing2D.LineJoin]::Round

    $s = [float]$size
    $m = @(
        [System.Drawing.PointF]::new($s * 0.18, $s * 0.66),
        [System.Drawing.PointF]::new($s * 0.38, $s * 0.36),
        [System.Drawing.PointF]::new($s * 0.52, $s * 0.54),
        [System.Drawing.PointF]::new($s * 0.66, $s * 0.30),
        [System.Drawing.PointF]::new($s * 0.84, $s * 0.66)
    )
    $g.DrawLines($pen, [System.Drawing.PointF[]]$m)

    $w = @(
        [System.Drawing.PointF]::new($s * 0.22, $s * 0.775),
        [System.Drawing.PointF]::new($s * 0.34, $s * 0.725),
        [System.Drawing.PointF]::new($s * 0.46, $s * 0.775),
        [System.Drawing.PointF]::new($s * 0.58, $s * 0.725),
        [System.Drawing.PointF]::new($s * 0.70, $s * 0.775)
    )
    $g.DrawCurve($pen, [System.Drawing.PointF[]]$w, 0.35)

    $pen.Dispose()
    $blue.Dispose()
    $bmp.Save($outPath, [System.Drawing.Imaging.ImageFormat]::Png)
    $g.Dispose()
    $bmp.Dispose()
}

BrandIcon 512 "$root\build\appicon.png"
BrandIcon 64 "$root\assets\tray.png"
BrandIcon 32 "$root\assets\tray-32.png"
Write-Output 'ICONS OK'
