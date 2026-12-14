Add-Type -AssemblyName System.Drawing

$ErrorActionPreference = 'Stop'

function Col([int]$r,[int]$g,[int]$b,[int]$a=255) { [System.Drawing.Color]::FromArgb($a,$r,$g,$b) }
function Br([int]$r,[int]$g,[int]$b) { [System.Drawing.SolidBrush]::new([System.Drawing.Color]::FromArgb(255,$r,$g,$b)) }
function Pn([int]$r,[int]$g,[int]$b,[float]$w=1) { [System.Drawing.Pen]::new([System.Drawing.Color]::FromArgb(255,$r,$g,$b),$w) }
function FontPx([string]$name,[float]$size,[string]$style='Regular') {
  $s = [System.Drawing.FontStyle]::Regular
  if ($style -eq 'Bold') { $s = [System.Drawing.FontStyle]::Bold }
  if ($style -eq 'Semibold') { $s = [System.Drawing.FontStyle]::Bold }
  return [System.Drawing.Font]::new($name,$size,$s,[System.Drawing.GraphicsUnit]::Pixel)
}
function RoundRect($g,$b,$x,$y,$w,$h,$r) {
  $p = [System.Drawing.Drawing2D.GraphicsPath]::new()
  $d = $r * 2
  $p.AddArc($x,$y,$d,$d,180,90)
  $p.AddArc($x+$w-$d,$y,$d,$d,270,90)
  $p.AddArc($x+$w-$d,$y+$h-$d,$d,$d,0,90)
  $p.AddArc($x,$y+$h-$d,$d,$d,90,90)
  $p.CloseFigure()
  $g.FillPath($b,$p)
  $p.Dispose()
}
function RoundBorder($g,$pen,$x,$y,$w,$h,$r) {
  $p = [System.Drawing.Drawing2D.GraphicsPath]::new()
  $d = $r * 2
  $p.AddArc($x,$y,$d,$d,180,90)
  $p.AddArc($x+$w-$d,$y,$d,$d,270,90)
  $p.AddArc($x+$w-$d,$y+$h-$d,$d,$d,0,90)
  $p.AddArc($x,$y+$h-$d,$d,$d,90,90)
  $p.CloseFigure()
  $g.DrawPath($pen,$p)
  $p.Dispose()
}
function Txt($g,$text,$font,$brush,$x,$y) { $g.DrawString([string]$text,$font,$brush,[float]$x,[float]$y) }
function TxtC($g,$text,$font,$brush,$x,$y,$w,$h) {
  $sf = [System.Drawing.StringFormat]::new()
  $sf.Alignment = [System.Drawing.StringAlignment]::Center
  $sf.LineAlignment = [System.Drawing.StringAlignment]::Center
  $g.DrawString([string]$text,$font,$brush,[System.Drawing.RectangleF]::new([float]$x,[float]$y,[float]$w,[float]$h),$sf)
  $sf.Dispose()
}
function TxtR($g,$text,$font,$brush,$x,$y,$w,$h) {
  $sf = [System.Drawing.StringFormat]::new()
  $sf.Alignment = [System.Drawing.StringAlignment]::Far
  $sf.LineAlignment = [System.Drawing.StringAlignment]::Center
  $g.DrawString([string]$text,$font,$brush,[System.Drawing.RectangleF]::new([float]$x,[float]$y,[float]$w,[float]$h),$sf)
  $sf.Dispose()
}
function Dot($g,$cx,$cy,$r,$brush) { $g.FillEllipse($brush,[float]($cx-$r),[float]($cy-$r),[float]($r*2),[float]($r*2)) }
function DrawBrandMark($g,$x,$y,$s,$bgBrush) {
  RoundRect $g $bgBrush $x $y $s $s ($s*0.22)
  $pen = [System.Drawing.Pen]::new([System.Drawing.Color]::White,[float][Math]::Max(1.0,$s/14))
  $pen.StartCap = [System.Drawing.Drawing2D.LineCap]::Round
  $pen.EndCap = [System.Drawing.Drawing2D.LineCap]::Round
  $pen.LineJoin = [System.Drawing.Drawing2D.LineJoin]::Round
  $m = @(
    [System.Drawing.PointF]::new($x+$s*0.18,$y+$s*0.70),
    [System.Drawing.PointF]::new($x+$s*0.38,$y+$s*0.40),
    [System.Drawing.PointF]::new($x+$s*0.52,$y+$s*0.58),
    [System.Drawing.PointF]::new($x+$s*0.66,$y+$s*0.34),
    [System.Drawing.PointF]::new($x+$s*0.84,$y+$s*0.70)
  )
  $g.DrawLines($pen,[System.Drawing.PointF[]]$m)
  $wv = @(
    [System.Drawing.PointF]::new($x+$s*0.22,$y+$s*0.81),
    [System.Drawing.PointF]::new($x+$s*0.34,$y+$s*0.76),
    [System.Drawing.PointF]::new($x+$s*0.46,$y+$s*0.81),
    [System.Drawing.PointF]::new($x+$s*0.58,$y+$s*0.76),
    [System.Drawing.PointF]::new($x+$s*0.70,$y+$s*0.81)
  )
  $g.DrawCurve($pen,[System.Drawing.PointF[]]$wv,0.35)
  $pen.Dispose()
}
function Card($g,$x,$y,$w,$h) {
  RoundRect $g $script:brCard $x $y $w $h 10
  RoundBorder $g $script:pnBorder $x $y $w $h 10
}

# ---------- palette ----------
$cBg      = Col 243 243 243
$cContent = Col 250 250 250
$cCard    = Col 255 255 255
$cBorder  = Col 229 229 229
$cBorder2 = Col 214 214 214
$cText    = Col 27 27 27
$cSub     = Col 93 93 93
$cMuted   = Col 138 138 138
$cAccent  = Col 0 103 192
$cAccentBg= Col 239 246 252
$cGreen   = Col 15 123 15
$cGreenBg = Col 232 245 233
$cAmber   = Col 157 93 0
$cAmberBg = Col 255 244 206
$cRed     = Col 196 43 28
$cSel     = Col 255 255 255
$cHover   = Col 245 245 245
$cDivider = Col 236 236 236

$brCard = Br 255 255 255
$brBg = Br 243 243 243
$brContent = Br 250 250 250
$brText = Br 27 27 27
$brSub = Br 93 93 93
$brMuted = Br 138 138 138
$brAccent = Br 0 103 192
$brGreen = Br 15 123 15
$brGreenBg = Br 232 245 233
$brAmber = Br 157 93 0
$brAmberBg = Br 255 244 206
$brAccentBg = Br 239 246 252
$brWhite = Br 255 255 255
$brRed = Br 196 43 28
$brDivider = Br 236 236 236
$pnBorder = Pn 229 229 229 1
$pnBorder2 = Pn 214 214 214 1
$pnDivider = Pn 236 236 236 1
$pnText = Pn 27 27 27 1

$f10 = FontPx 'Microsoft YaHei UI' 10
$f11 = FontPx 'Microsoft YaHei UI' 11
$f12 = FontPx 'Microsoft YaHei UI' 12
$f13 = FontPx 'Microsoft YaHei UI' 13
$f14 = FontPx 'Microsoft YaHei UI' 14
$f15 = FontPx 'Microsoft YaHei UI' 15 'Bold'
$f16 = FontPx 'Microsoft YaHei UI' 16 'Bold'
$f18 = FontPx 'Microsoft YaHei UI' 18 'Bold'
$f20 = FontPx 'Microsoft YaHei UI' 20 'Bold'
$f22 = FontPx 'Microsoft YaHei UI' 22 'Bold'
$f12b = FontPx 'Microsoft YaHei UI' 12 'Bold'
$f13b = FontPx 'Microsoft YaHei UI' 13 'Bold'
$f10b = FontPx 'Microsoft YaHei UI' 10 'Bold'
$ico14 = FontPx 'Segoe MDL2 Assets' 14
$ico16 = FontPx 'Segoe MDL2 Assets' 16
$ico18 = FontPx 'Segoe MDL2 Assets' 18

function DrawTitleBar($g,$w,$title,$iconText='S') {
  $g.Clear($cBg)
  $g.FillRectangle($brBg,0,0,$w,32)
  $g.DrawLine($pnBorder,0,31,$w,31)
  DrawBrandMark $g 12 8 16 $brAccent
  $brand = FontPx 'Microsoft YaHei UI' 12 'Bold'
  $rest = FontPx 'Microsoft YaHei UI' 12
  Txt $g '山水' $brand $brText 36 9
  $bw = $g.MeasureString('山水',$brand).Width
  Txt $g '  ·  SSH 隧道' $rest $brSub (36+$bw-2) 9
  $pen = Pn 27 27 27 1
  $g.DrawLine($pen,1198,16,1210,16)
  $g.DrawRectangle($pen,1234,11,12,10)
  $g.DrawLine($pen,1266,11,1278,22)
  $g.DrawLine($pen,1278,11,1266,22)
  $pen.Dispose()
}

# ============================================================
# Mockup 1: main management window (tunnels)
# ============================================================
$w = 1280; $h = 820
$bmp = [System.Drawing.Bitmap]::new($w,$h)
$g = [System.Drawing.Graphics]::FromImage($bmp)
$g.SmoothingMode = [System.Drawing.Drawing2D.SmoothingMode]::AntiAlias
$g.TextRenderingHint = [System.Drawing.Text.TextRenderingHint]::ClearTypeGridFit
$g.Clear($cBg)

DrawTitleBar $g 1280 'SSH 隧道管理器'

# sidebar
$g.FillRectangle($brBg,0,32,232,788)
$g.DrawLine($pnBorder,231,32,231,820)
DrawBrandMark $g 16 48 28 $brAccent
Txt $g '山水' $f15 $brText 54 50
Txt $g 'SSH 隧道' $f10 $brMuted 54 69
$nav = @(
  @{code=0xE774; label='隧道'; sel=$true},
  @{code=0xE71B; label='链路'; sel=$false},
  @{code=0xE7C3; label='站点'; sel=$false},
  @{code=0xE72E; label='密码库'; sel=$false},
  @{code=0;     label='';     sel=$false},
  @{code=0xE8A5; label='日志'; sel=$false},
  @{code=0xE713; label='设置'; sel=$false}
)
$ny = 100
foreach ($item in $nav) {
  if ($item.code -eq 0) { $g.DrawLine($pnDivider,20,$ny+8,212,$ny+8); $ny += 20; continue }
  if ($item.sel) {
    RoundRect $g $brCard 12 $ny 208 40 6
    RoundBorder $g $pnBorder 12 $ny 208 40 6
    RoundRect $g $brAccent 14 ($ny+12) 3 16 1.5
  }
  Txt $g ([char]$item.code) $ico16 $brSub 28 ($ny+12)
  $nf = if ($item.sel) { $f13b } else { $f13 }
  $nc = if ($item.sel) { $brText } else { $brText }
  Txt $g $item.label $nf $nc 56 ($ny+12)
  $ny += 44
}
Txt $g 'v0.1.0 · 绿色版' $f10 $brMuted 16 778

# content header
$g.FillRectangle($brContent,232,32,1048,84)
$g.DrawLine($pnDivider,232,115,1280,115)
Txt $g '隧道' $f22 $brText 272 48
Txt $g '管理 SSH 连接、入口链与本地端口映射' $f12 $brSub 272 82
RoundRect $g $brCard 784 54 220 32 6
RoundBorder $g $pnBorder 784 54 220 32 6
Txt $g ([char]0xE721) $ico14 $brMuted 798 62
Txt $g '搜索隧道' $f12 $brMuted 822 63
RoundRect $g $brCard 1012 54 36 32 6
RoundBorder $g $pnBorder 1012 54 36 32 6
Txt $g ([char]0xE72C) $ico14 $brSub 1023 62
RoundRect $g $brAccent 1056 54 192 36 6
TxtC $g '＋ 新建隧道' $f13b $brWhite 1056 54 192 36

# left list
$g.FillRectangle($brContent,232,116,360,672)
$g.DrawLine($pnBorder,591,116,591,788)
$rows = @(
  @{name='生产服务器 A'; host='ssh.prod.example.com:22'; auth='SSH 密钥'; color=$cGreen; status='已连接'; chip='入口链'; sel=$true;  retry=''},
  @{name='测试环境 B';   host='10.0.0.21:22';          auth='密码';     color=$cAmber; status='重连中'; chip='入口链'; sel=$false; retry='重试中 · 3s'},
  @{name='跳板机 C';     host='jump.example.com:22';   auth='SSH 密钥'; color=$cMuted; status='已停止'; chip='';       sel=$false; retry=''},
  @{name='备份服务器 D'; host='10.0.0.33:22';          auth='密码';     color=$cGreen; status='已连接'; chip='';       sel=$false; retry=''}
)
$iy = 132
foreach ($r in $rows) {
  if ($r.sel) {
    RoundRect $g $brCard 244 $iy 336 76 8
    RoundBorder $g $pnBorder 244 $iy 336 76 8
    RoundRect $g $brAccent 244 $iy 3 76 1.5
  }
  $dotBrush = $brMuted
  if ($r.color -eq $cGreen) { $dotBrush = $brGreen }
  elseif ($r.color -eq $cAmber) { $dotBrush = $brAmber }
  else { $dotBrush = $brMuted }
  Dot $g 264 ($iy+26) 4 $dotBrush
  Txt $g $r.name $f13b $brText 278 ($iy+12)
  Txt $g ($r.host + '  ·  ' + $r.auth) $f11 $brSub 278 ($iy+34)
  if ($r.chip -ne '') {
    RoundRect $g $brAccentBg 278 ($iy+52) 52 18 4
    TxtC $g $r.chip $f10 $brAccent 278 ($iy+52) 52 18
  }
  if ($r.retry -ne '') { TxtR $g $r.retry $f10 $brAmber 470 ($iy+50) 96 18 }
  Txt $g ([char]0xE76C) $ico14 $brMuted 548 ($iy+30)
  $iy += 84
}

# detail header
Txt $g '生产服务器 A' $f20 $brText 616 126
RoundRect $g $brGreenBg 616 162 164 24 12
Dot $g 630 174 4 $brGreen
Txt $g '已连接 · 02:14:32' $f11 $brGreen 642 166
# buttons
RoundRect $g $brCard 1004 124 78 32 6; RoundBorder $g $pnBorder 1004 124 78 32 6
TxtC $g '断开' $f12 $brText 1004 124 78 32
RoundRect $g $brCard 1090 124 78 32 6; RoundBorder $g $pnBorder 1090 124 78 32 6
TxtC $g '编辑' $f12 $brText 1090 124 78 32
RoundRect $g $brCard 1176 124 36 32 6; RoundBorder $g $pnBorder 1176 124 36 32 6
TxtC $g '⋯' $f14 $brText 1176 124 36 32

# card 1: connection info
Card $g 616 204 640 116
Txt $g '连接信息' $f13b $brText 636 220
Txt $g '服务器' $f10 $brMuted 636 246
Txt $g 'ssh.prod.example.com:22' $f12 $brText 636 262
Txt $g '用户名' $f10 $brMuted 936 246
Txt $g 'ops' $f12 $brText 936 262
Txt $g '认证方式' $f10 $brMuted 636 288
Txt $g 'SSH 密钥（已加密）' $f12 $brText 636 304
Txt $g '主机密钥' $f10 $brMuted 936 288
Txt $g 'SHA256:9xQ2…k7Lm' $f12 $brText 936 304

# card 2: chain
Card $g 616 336 640 100
Txt $g '入口链' $f13b $brText 636 350
RoundRect $g $brAccentBg 636 376 146 24 5
TxtC $g 'SOCKS5 · 公司代理' $f11 $brAccent 636 376 146 24
Txt $g '→' $f13 $brSub 792 377
RoundRect $g $brAccentBg 818 376 128 24 5
TxtC $g '隧道 · 跳板机 C' $f11 $brAccent 818 376 128 24
Txt $g '仅用于建立 SSH 连接' $f10 $brMuted 636 406
TxtR $g '编辑链路' $f12 $brAccent 1088 396 148 24

# card 3: forwards
Card $g 616 452 640 180
Txt $g '本地端口转发' $f13b $brText 636 466
TxtR $g '＋ 添加转发' $f12 $brAccent 1080 462 156 24
Txt $g '本地端口' $f10 $brMuted 636 496
Txt $g '远端目标' $f10 $brMuted 786 496
Txt $g '状态' $f10 $brMuted 1006 496
Txt $g '操作' $f10 $brMuted 1120 496
$g.DrawLine($pnDivider,636,514,1236,514)
Txt $g '127.0.0.1:18080' $f12b $brText 636 526
Txt $g '10.0.0.5:8080' $f12 $brText 786 526
Dot $g 1014 536 4 $brGreen
Txt $g '运行中' $f11 $brSub 1024 527
Txt $g ([char]0xE70F) $ico14 $brSub 1130 527
Txt $g ([char]0xE74D) $ico14 $brSub 1168 527
$g.DrawLine($pnDivider,636,554,1236,554)
Txt $g '127.0.0.1:18081' $f12b $brText 636 566
Txt $g '10.0.0.6:80' $f12 $brText 786 566
Dot $g 1014 576 4 $brGreen
Txt $g '运行中' $f11 $brSub 1024 567
Txt $g ([char]0xE70F) $ico14 $brSub 1130 567
Txt $g ([char]0xE74D) $ico14 $brSub 1168 567
$g.DrawLine($pnDivider,636,594,1236,594)

# card 4: recent events
Card $g 616 648 640 116
Txt $g '最近事件' $f13b $brText 636 662
Dot $g 640 696 3 (Br 85 85 85)
Txt $g '10:24:31' $f10 $brMuted 650 688
Txt $g '已连接 ssh.prod.example.com（SSH 密钥）' $f11 $brText 706 686
Dot $g 640 720 3 $brAccent
Txt $g '10:24:30' $f10 $brMuted 650 712
Txt $g '入口链建立：SOCKS5 公司代理 → 隧道 跳板机 C' $f11 $brText 706 710
Dot $g 640 744 3 $brAmber
Txt $g '10:23:58' $f10 $brMuted 650 736
Txt $g '检测到网络中断，开始重试（第 1 次）' $f11 $brText 706 734

# status bar
$g.FillRectangle($brBg,0,788,1280,32)
$g.DrawLine($pnBorder,0,788,1280,788)
Dot $g 18 804 3.5 $brGreen
Txt $g '2 个隧道已连接' $f10 $brSub 26 797
Dot $g 122 804 3.5 $brAmber
Txt $g '1 个重连中' $f10 $brSub 130 797
Dot $g 202 804 3.5 $brMuted
Txt $g '1 个已停止' $f10 $brSub 210 797
TxtR $g '数据目录 <DATA_DIR> · WebView2 157' $f10 $brMuted 800 797 464 16

$bmp.Save((Join-Path $PSScriptRoot 'main-tunnels.png'),[System.Drawing.Imaging.ImageFormat]::Png)
$g.Dispose(); $bmp.Dispose()

# ============================================================
# Mockup 2: site browser window
# ============================================================
$w2 = 1100; $h2 = 720
$bmp = [System.Drawing.Bitmap]::new($w2,$h2)
$g = [System.Drawing.Graphics]::FromImage($bmp)
$g.SmoothingMode = [System.Drawing.Drawing2D.SmoothingMode]::AntiAlias
$g.TextRenderingHint = [System.Drawing.Text.TextRenderingHint]::ClearTypeGridFit
$g.Clear($cBg)

$g.FillRectangle($brBg,0,0,$w2,32)
$g.DrawLine($pnBorder,0,31,$w2,31)
RoundRect $g $brAccent 12 8 16 16 4
TxtC $g ([char]0xE774) (FontPx 'Segoe MDL2 Assets' 11) $brWhite 12 8 16 16
Txt $g '内部管理系统' $f12 $brText 36 9
$pen = Pn 27 27 27 1
$g.DrawLine($pen,1018,16,1030,16)
$g.DrawRectangle($pen,1054,11,12,10)
$g.DrawLine($pen,1086,11,1098,22)
$g.DrawLine($pen,1098,11,1086,22)
$pen.Dispose()

# toolbar
$g.FillRectangle($brContent,0,32,$w2,40)
$g.DrawLine($pnDivider,0,71,$w2,71)
Txt $g ([char]0xE72B) $ico16 $brMuted 16 44
Txt $g ([char]0xE72A) $ico16 $brMuted 50 44
Txt $g ([char]0xE72C) $ico16 $brSub 84 44
$g.DrawLine($pnDivider,116,42,116,62)
Txt $g '内部管理系统' $f13b $brText 132 43
RoundRect $g $brGreenBg 812 40 160 24 12
Dot $g 826 52 4 $brGreen
Txt $g '隧道 A · 已连接' $f11 $brGreen 838 44
RoundRect $g $brAccentBg 982 40 102 24 12
TxtC $g '独立会话' $f10 $brAccent 982 40 102 24

# site content (mock intranet app)
$brSiteBg = Br 245 247 250
$g.FillRectangle($brSiteBg,0,72,$w2,624)
$g.FillRectangle($brWhite,0,72,$w2,52)
$g.DrawLine($pnDivider,0,123,$w2,123)
Txt $g '内部管理系统' $f14 $brText 24 88
Txt $g '概览' $f12 $brSub 200 89
Txt $g '服务器' $f12 $brSub 256 89
Txt $g '告警' $f12 $brSub 320 89
Txt $g '设置' $f12 $brSub 376 89
Dot $g 1056 96 5 $brAccent
TxtR $g '管理员' $f12 $brText 1000 88 48 20

$g.FillRectangle($brWhite,0,124,200,572)
$g.DrawLine($pnDivider,199,124,199,696)
Txt $g '工作台' $f12 $brText 24 148
Txt $g '服务状态' $f12 $brSub 24 184
Txt $g '资源监控' $f12 $brSub 24 216
Txt $g '任务队列' $f12 $brSub 24 248
Txt $g '日志审计' $f12 $brSub 24 280

Card $g 224 148 252 120
Txt $g '运行中服务' $f11 $brSub 244 166
Txt $g '42' $f22 $brText 244 188
Txt $g '较昨日 +3' $f10 $brGreen 244 224
Card $g 492 148 252 120
Txt $g '今日告警' $f11 $brSub 512 166
Txt $g '3' $f22 $brText 512 188
Txt $g '2 个已处理' $f10 $brSub 512 224
Card $g 760 148 316 120
Txt $g '系统负载' $f11 $brSub 780 166
Txt $g 'CPU 32%  内存 58%  磁盘 41%' $f12 $brText 780 192
$pnSpark = Pn 0 103 192 3
$g.DrawLine($pnSpark,780,226,810,214)
$g.DrawLine($pnSpark,810,214,836,222)
$g.DrawLine($pnSpark,836,222,864,212)
$g.DrawLine($pnSpark,864,212,892,218)
$g.DrawLine($pnSpark,892,218,920,208)
$g.DrawLine($pnSpark,920,208,948,212)
$g.DrawLine($pnSpark,948,212,976,202)
$g.DrawLine($pnSpark,976,202,1004,206)
$pnSpark.Dispose()

Card $g 224 288 852 300
Txt $g '服务器列表' $f13b $brText 244 306
TxtR $g '搜索' $f11 $brMuted 980 303 72 20
Txt $g '主机名' $f10 $brMuted 244 336
Txt $g 'IP 地址' $f10 $brMuted 496 336
Txt $g '状态' $f10 $brMuted 696 336
Txt $g '负载' $f10 $brMuted 836 336
$g.DrawLine($pnDivider,244,354,1056,354)
$serverRows = @(
  @{h='web-prod-01'; ip='10.0.0.5'; load='0.42'},
  @{h='db-prod-01'; ip='10.0.0.6'; load='0.31'},
  @{h='cache-01'; ip='10.0.0.7'; load='0.18'},
  @{h='worker-01'; ip='10.0.0.8'; load='0.55'}
)
$sy = 366
foreach ($s in $serverRows) {
  Txt $g $s.h $f12 $brText 244 $sy
  Txt $g $s.ip $f12 $brSub 496 $sy
  Dot $g 704 ($sy+8) 4 $brGreen
  Txt $g '正常' $f11 $brSub 714 $sy
  Txt $g $s.load $f12 $brSub 836 $sy
  $sy += 44
}
$g.DrawLine($pnDivider,244,366+44*4-8,1056,366+44*4-8)

Card $g 224 608 852 68
Txt $g '提示：此窗口仅允许访问 127.0.0.1:18080 与白名单地址，外部请求已拦截。' $f11 $brSub 244 626

# bottom status
$g.FillRectangle($brBg,0,696,$w2,24)
$g.DrawLine($pnBorder,0,696,$w2,696)
Txt $g '已拦截 3 个外部请求 · WebRTC 已禁用 · 隐私增强开启' $f10 $brMuted 12 701
TxtR $g '独立会话 · 隧道 A' $f10 $brMuted 800 701 288 16

$bmp.Save((Join-Path $PSScriptRoot 'browser-window.png'),[System.Drawing.Imaging.ImageFormat]::Png)
$g.Dispose(); $bmp.Dispose()

# ============================================================
# Mockup 3: new tunnel wizard - entry chain step
# ============================================================
$w3 = 980; $h3 = 700
$bmp = [System.Drawing.Bitmap]::new($w3,$h3)
$g = [System.Drawing.Graphics]::FromImage($bmp)
$g.SmoothingMode = [System.Drawing.Drawing2D.SmoothingMode]::AntiAlias
$g.TextRenderingHint = [System.Drawing.Text.TextRenderingHint]::ClearTypeGridFit
$g.Clear((Col 223 227 232))

# dialog shadow + surface
$shadow = [System.Drawing.SolidBrush]::new([System.Drawing.Color]::FromArgb(36,0,0,0))
RoundRect $g $shadow 78 50 840 620 14
$g.FillRectangle($brBg,0,0,0,0)
RoundRect $g $brCard 70 40 840 620 12
RoundBorder $g $pnBorder 70 40 840 620 12

Txt $g '新建隧道' $f18 $brText 100 62
Txt $g '第 3 步，共 4 步 · 入口链（可选）' $f11 $brSub 100 92
Txt $g ([char]0xE711) $ico14 $brMuted 868 66
$g.DrawLine($pnDivider,100,154,880,154)

# step indicator
$steps = @('服务器','认证','入口链','转发')
$sx = 100
for ($i=0; $i -lt 4; $i++) {
  $active = ($i -eq 2)
  $done = ($i -lt 2)
  if ($active) { RoundRect $g $brAccent $sx 120 18 18 9 }
  elseif ($done) { RoundRect $g (Br 200 225 246) $sx 120 18 18 9 }
  else { RoundRect $g (Br 236 236 236) $sx 120 18 18 9 }
  $numColor = $brSub
  if ($active) { $numColor = $brWhite }
  TxtC $g ([string]($i+1)) $f10b $numColor $sx 120 18 18
  $labelBrush = $brSub
  $labelFont = $f11
  if ($active) { $labelBrush = $brAccent; $labelFont = $f11 }
  Txt $g $steps[$i] $labelFont $labelBrush ($sx+26) 121
  if ($i -lt 3) { $g.DrawLine($pnDivider,($sx+18),129,($sx+180),129) }
  $sx += 195
}

# chain section
Txt $g '建立 SSH 连接时经过的跳' $f13b $brText 100 174
TxtR $g '最多 3 跳' $f10 $brMuted 760 176 120 18
Card $g 100 198 780 190

function HopRow($g,$index,$y,$title,$sub,$accent) {
  RoundRect $g $brAccentBg 118 ($y+10) 22 22 11
  TxtC $g ([string]$index) $f10b $brAccent 118 ($y+10) 22 22
  RoundRect $g (Br 242 242 242) 152 ($y+8) 26 26 6
  TxtC $g ([char]0xE71B) $ico14 $brSub 152 ($y+8) 26 26
  Txt $g $title $f12b $brText 190 ($y+6)
  Txt $g $sub $f10 $brSub 190 ($y+28)
  Txt $g '↑' $f12 $brSub 760 ($y+12)
  Txt $g '↓' $f12 $brSub 792 ($y+12)
  Txt $g ([char]0xE74D) $ico14 $brSub 824 ($y+12)
}
HopRow $g 1 210 'SOCKS5 · 公司代理' '10.1.1.5:1080 · 用户名密码 · 已保存' $cAccent
$g.DrawLine($pnDivider,118,276,862,276)
HopRow $g 2 286 '隧道 · 跳板机 C' 'jump.example.com:22 · SSH 密钥' $cAccent

# add-hop buttons
$addY = 338
$btn1 = @{x=118; w=172; text='选择已有隧道'}
$btn2 = @{x=300; w=190; text='选择已保存 SOCKS5'}
$btn3 = @{x=500; w=160; text='＋ 新增 SOCKS5'}
$btn4 = @{x=670; w=192; text='＋ 新增隧道'}
foreach ($b in @($btn1,$btn2,$btn3,$btn4)) {
  RoundRect $g $brCard $b.x $addY $b.w 30 6
  RoundBorder $g $pnBorder2 $b.x $addY $b.w 30 6
  TxtC $g $b.text $f11 $brText $b.x $addY $b.w 30
}

# note
Txt $g ([char]0xE946) $ico14 $brMuted 100 402
Txt $g '入口链仅用于建立 SSH 连接；链路失败不会直连（fail-closed）。' $f10 $brSub 122 400

# summary
Card $g 100 432 780 108
Txt $g '摘要' $f12b $brText 120 446
Txt $g '隧道终点' $f10 $brMuted 120 470
Txt $g 'ssh.prod.example.com:22 · 用户 ops · SSH 密钥' $f11 $brText 190 469
Txt $g '入口链' $f10 $brMuted 120 494
RoundRect $g $brAccentBg 190 490 140 20 4
TxtC $g 'SOCKS5 · 公司代理' $f10 $brAccent 190 490 140 20
Txt $g '→' $f11 $brSub 340 491
RoundRect $g $brAccentBg 366 490 120 20 4
TxtC $g '隧道 · 跳板机 C' $f10 $brAccent 366 490 120 20
Txt $g '仅在建立 SSH 连接时使用' $f10 $brMuted 500 491

# footer
$g.DrawLine($pnDivider,100,560,880,560)
RoundRect $g $brWhite 100 596 14 14 3
RoundBorder $g $pnBorder2 100 596 14 14 3
Txt $g '保存后自动连接' $f11 $brSub 122 592
$fx = 500
$btns = @(
  @{x=500; w=84; text='取消'; primary=$false},
  @{x=596; w=98; text='测试连接'; primary=$false},
  @{x=706; w=82; text='上一步'; primary=$false},
  @{x=800; w=80; text='下一步'; primary=$true}
)
foreach ($b in $btns) {
  if ($b.primary) { RoundRect $g $brAccent $b.x 584 $b.w 34 6; TxtC $g $b.text $f12b $brWhite $b.x 584 $b.w 34 }
  else { RoundRect $g $brCard $b.x 584 $b.w 34 6; RoundBorder $g $pnBorder2 $b.x 584 $b.w 34 6; TxtC $g $b.text $f12 $brText $b.x 584 $b.w 34 }
}

$bmp.Save((Join-Path $PSScriptRoot 'wizard-chain.png'),[System.Drawing.Imaging.ImageFormat]::Png)
$g.Dispose(); $bmp.Dispose()

# ============================================================
# Mockup 4: tray menu (minimize to tray)
# ============================================================
$w4 = 560; $h4 = 420
$bmp = [System.Drawing.Bitmap]::new($w4,$h4)
$g = [System.Drawing.Graphics]::FromImage($bmp)
$g.SmoothingMode = [System.Drawing.Drawing2D.SmoothingMode]::AntiAlias
$g.TextRenderingHint = [System.Drawing.Text.TextRenderingHint]::ClearTypeGridFit
$g.Clear((Col 214 226 238))

# desktop hint
Txt $g '桌面' $f12 (Br 150 168 184) 24 24

# taskbar
$g.FillRectangle($brBg,0,372,560,48)
$g.DrawLine($pnBorder,0,372,560,372)
# start mark
$g.FillRectangle((Br 47 111 98),16,388,7,7)
$g.FillRectangle((Br 47 111 98),26,388,7,7)
$g.FillRectangle((Br 47 111 98),16,398,7,7)
$g.FillRectangle((Br 47 111 98),26,398,7,7)
# tray icons
Txt $g ([char]0xE774) $ico14 $brSub 388 387
Txt $g ([char]0xE767) $ico14 $brSub 416 387
Txt $g '10:24' $f10 $brSub 448 390
DrawBrandMark $g 512 386 20 $brAccent
Dot $g 528 402 4 $brGreen

# menu shadow + surface
$shadow = [System.Drawing.SolidBrush]::new([System.Drawing.Color]::FromArgb(40,0,0,0))
RoundRect $g $shadow 266 124 280 240 10
RoundRect $g $brCard 260 118 280 240 8
RoundBorder $g $pnBorder 260 118 280 240 8

DrawBrandMark $g 276 132 20 $brAccent
Txt $g '山水' $f12b $brText 304 130
Txt $g '2 个隧道已连接 · 1 个重连中' $f10 $brSub 304 148
$g.DrawLine($pnDivider,272,176,528,176)

# menu items
RoundRect $g (Br 245 245 245) 268 184 264 34 5
Txt $g ([char]0xE80F) $ico14 $brSub 280 193
Txt $g '打开山水' $f12 $brText 306 192

Txt $g ([char]0xE71B) $ico14 $brSub 280 229
Txt $g '隧道' $f12 $brText 306 228
Txt $g ([char]0xE76C) $ico14 $brMuted 512 228

Txt $g ([char]0xE7C3) $ico14 $brSub 280 263
Txt $g '站点' $f12 $brText 306 262
Txt $g ([char]0xE76C) $ico14 $brMuted 512 262

$g.DrawLine($pnDivider,272,292,528,292)
Txt $g ([char]0xE71A) $ico14 $brSub 280 301
Txt $g '停止全部隧道' $f12 $brText 306 300

$g.DrawLine($pnDivider,272,326,528,326)
Txt $g ([char]0xE711) $ico14 $brSub 280 335
Txt $g '退出山水' $f12 $brText 306 334

$bmp.Save((Join-Path $PSScriptRoot 'tray-menu.png'),[System.Drawing.Imaging.ImageFormat]::Png)
$g.Dispose(); $bmp.Dispose()

Write-Output 'MOCKUPS OK'
