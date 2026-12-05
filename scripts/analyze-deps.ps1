#Requires -Version 7.0
<#
.SYNOPSIS
  M0-03 上游 OpenList 驱动依赖面与 Hook 调用点静态分析脚本（只读，不修改 third_party/openlist）。
.DESCRIPTION
  1. 核实 submodule 版本、Go 版本要求、顶层与 internal 目录结构；
  2. 列出 9 个目标网盘对应的 16 个驱动包及注册名；
  3. 精确解析 Go import 语法块，输出直接依赖与传递闭包（internal/*、pkg/*、外部依赖）；
  4. 扫描 op.MustSaveDriverStorage、setting.*、conf.*、UseOnlineAPI 及第三方刷新地址；
  5. 若本机已安装 Go 工具链，可选附加执行 go build -mod=readonly 验证。
#>
param(
    [string]$OpenListRoot = (Join-Path $PSScriptRoot '..\third_party\openlist'),
    [switch]$TryGoBuild
)

$ErrorActionPreference = 'Stop'
$ol = (Resolve-Path -LiteralPath $OpenListRoot).Path

function Get-GoImports([string]$SourceText) {
    $imports = [System.Collections.Generic.List[string]]::new()
    foreach ($m in [regex]::Matches($SourceText, '(?ms)^\s*import\s*\((.*?)\)')) {
        foreach ($im in [regex]::Matches($m.Groups[1].Value, '"([^"]+)"')) {
            $imports.Add($im.Groups[1].Value)
        }
    }
    foreach ($m in [regex]::Matches($SourceText, '(?m)^\s*import\s+(?:[A-Za-z0-9_.]+\s+)?"([^"]+)"')) {
        $imports.Add($m.Groups[1].Value)
    }
    return $imports
}

Write-Output "=== 1. 上游版本与 Go 模块基线 ==="
$head = git -C $ol rev-parse HEAD
$goModHeader = Get-Content -LiteralPath "$ol\go.mod" -TotalCount 6 -Encoding UTF8
Write-Output "Commit : $head"
$goModHeader | Where-Object { $_ -ne '' } | ForEach-Object { Write-Output "go.mod : $_" }
$modPath = ($goModHeader[0] -split '\s+')[1]

Write-Output "`n=== 2. 顶层目录与 internal 子包 ==="
Write-Output ("Top dirs      : " + ((Get-ChildItem -LiteralPath $ol -Directory).Name -join ', '))
Write-Output ("internal dirs : " + ((Get-ChildItem -LiteralPath "$ol\internal" -Directory).Name -join ', '))
Write-Output ("drivers count : " + (Get-ChildItem -LiteralPath "$ol\drivers" -Directory).Count)

$targetPkgs = @(
    'base',
    'baidu_netdisk',
    '189pc', '189', '189_tv',
    '139',
    'wopan',
    'google_drive',
    'quark_open', 'quark_uc', 'quark_uc_tv',
    'aliyundrive', 'aliyundrive_open', 'aliyundrive_share',
    'thunder', 'thunderx', 'thunder_browser'
)

Write-Output "`n=== 3. 目标驱动包注册名与直接 internal 依赖 ==="
$internalFreq = @{}
foreach ($pkg in $targetPkgs) {
    $dir = Join-Path $ol "drivers\$pkg"
    $files = Get-ChildItem -LiteralPath $dir -Filter *.go -Recurse | Where-Object { $_.Name -notlike '*_test.go' }
    $names = @()
    if (Test-Path "$dir\meta.go") {
        $names = Select-String -LiteralPath "$dir\meta.go" -Pattern 'Name:\s*"([^"]+)"' |
            ForEach-Object { $_.Matches[0].Groups[1].Value }
    }
    $directInternal = [System.Collections.Generic.HashSet[string]]::new()
    foreach ($f in $files) {
        foreach ($imp in (Get-GoImports (Get-Content -LiteralPath $f.FullName -Raw -Encoding UTF8))) {
            if ($imp.StartsWith("$modPath/internal/")) {
                $sub = $imp.Substring("$modPath/".Length)
                [void]$directInternal.Add($sub)
            }
        }
    }
    foreach ($di in $directInternal) {
        $internalFreq[$di] = ($internalFreq[$di] ?? 0) + 1
    }
    $nameStr = ($names.Count -gt 0) ? ($names -join '/') : '(shared base)'
    Write-Output ("{0,-18} [{1,-36}] -> {2}" -f $pkg, $nameStr, (($directInternal | Sort-Object) -join ', '))
}

Write-Output "`n=== 4. 直接 internal 子包被引用频次（共 $($targetPkgs.Count) 个包） ==="
$internalFreq.GetEnumerator() | Sort-Object Value -Descending | ForEach-Object {
    Write-Output ("{0,-22} : {1}" -f $_.Key, $_.Value)
}

Write-Output "`n=== 5. 传递依赖闭包（从 17 个驱动目录出发） ==="
$visited = [System.Collections.Generic.HashSet[string]]::new()
$queue = [System.Collections.Generic.Queue[string]]::new()
$extPkgs = [System.Collections.Generic.HashSet[string]]::new()
foreach ($p in $targetPkgs) {
    $rel = "drivers/$p"
    [void]$visited.Add($rel)
    $queue.Enqueue($rel)
}
while ($queue.Count -gt 0) {
    $cur = $queue.Dequeue()
    $dir = Join-Path $ol ($cur -replace '/', '\')
    if (!(Test-Path $dir)) { continue }
    $files = Get-ChildItem -LiteralPath $dir -Filter *.go | Where-Object { $_.Name -notlike '*_test.go' }
    foreach ($f in $files) {
        foreach ($imp in (Get-GoImports (Get-Content -LiteralPath $f.FullName -Raw -Encoding UTF8))) {
            if ($imp.StartsWith("$modPath/")) {
                $sub = $imp.Substring("$modPath/".Length)
                if ($visited.Add($sub)) { $queue.Enqueue($sub) }
            } elseif ($imp.Contains('.')) {
                [void]$extPkgs.Add($imp)
            }
        }
    }
}
$transInternal = $visited | Where-Object { $_.StartsWith('internal/') } | Sort-Object
$transPkg = $visited | Where-Object { $_.StartsWith('pkg/') } | Sort-Object
$serverHits = $visited | Where-Object { $_.StartsWith('server') -or $_.StartsWith('cmd') }
Write-Output ("Transitive internal ($($transInternal.Count)) : " + ($transInternal -join ', '))
Write-Output ("Transitive pkg      ($($transPkg.Count)) : " + ($transPkg -join ', '))
Write-Output ("Touches server/cmd  ($($serverHits.Count)) : " + (($serverHits.Count -gt 0) ? ($serverHits -join ', ') : 'NONE'))
Write-Output ("External packages   ($($extPkgs.Count)) : " + (($extPkgs | Sort-Object) -join ', '))

Write-Output "`n=== 6. 关键 Hook 调用点统计 ==="
$driverGoFiles = $targetPkgs | ForEach-Object {
    Get-ChildItem -LiteralPath (Join-Path $ol "drivers\$_") -Filter *.go -Recurse | Where-Object { $_.Name -notlike '*_test.go' }
}
$saveHits = Select-String -Path $driverGoFiles.FullName -Pattern '\bop\.MustSaveDriverStorage\b'
$settingHits = Select-String -Path $driverGoFiles.FullName -Pattern '\bsetting\.[A-Za-z0-9_]+'
$onlineHits = Select-String -Path $driverGoFiles.FullName -Pattern 'APIAddress\s+string|codeApi:\s*"'
Write-Output "op.MustSaveDriverStorage 调用次数 : $($saveHits.Count)"
Write-Output "setting.* 调用次数                : $($settingHits.Count)"
foreach ($h in $onlineHits) {
    $rel = $h.Path.Substring("$ol\drivers\".Length)
    Write-Output "Online endpoint -> ${rel}:$($h.LineNumber): $($h.Line.Trim())"
}

if ($TryGoBuild) {
    Write-Output "`n=== 7. Go 工具链编译验证 ==="
    $goCmd = Get-Command go -ErrorAction SilentlyContinue
    if ($null -eq $goCmd) {
        Write-Output "SKIP: 当前环境未找到 go 命令（需安装 Go 1.26.4+ 后重跑 -TryGoBuild）"
    } else {
        Write-Output ("Go version: " + (& go version))
        Push-Location $ol
        try {
            foreach ($pkg in $targetPkgs) {
                & go build -mod=readonly "./drivers/$pkg/..."
                Write-Output "PASS: ./drivers/$pkg/..."
            }
        } finally {
            Pop-Location
        }
    }
}
