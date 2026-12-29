package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

type windowsSelfUpdateSpec struct {
	ParentPID      int
	TargetExe      string
	StagedExe      string
	ExpectedSHA256 string
	BundleDir      string
	StagedDir      string
	RelaunchArgs   []string
}

func escapePowerShellSingleQuote(s string) string {
	return strings.ReplaceAll(s, "'", "''")
}

func buildWindowsSelfUpdateScript(spec windowsSelfUpdateSpec) string {
	targetExe := escapePowerShellSingleQuote(spec.TargetExe)
	stagedExe := escapePowerShellSingleQuote(spec.StagedExe)
	expectedHash := escapePowerShellSingleQuote(strings.ToLower(strings.TrimSpace(spec.ExpectedSHA256)))
	bundleDir := escapePowerShellSingleQuote(spec.BundleDir)
	stagedDir := escapePowerShellSingleQuote(spec.StagedDir)

	var argLiterals []string
	for _, a := range spec.RelaunchArgs {
		argLiterals = append(argLiterals, "'"+escapePowerShellSingleQuote(a)+"'")
	}
	relaunchExpr := ""
	if len(argLiterals) > 0 {
		relaunchExpr = " -ArgumentList @(" + strings.Join(argLiterals, ", ") + ")"
	}

	return fmt.Sprintf(`$ErrorActionPreference = 'Stop'
$parentPid = %d
$targetExe = '%s'
$stagedExe = '%s'
$expectedHash = '%s'
$bundleDir = '%s'
$stagedDir = '%s'
$targetDir = Split-Path -Parent $targetExe
$backupExe = "$targetExe.bak"

for ($i = 0; $i -lt 120; $i++) {
    if (-not (Get-Process -Id $parentPid -ErrorAction SilentlyContinue)) { break }
    Start-Sleep -Milliseconds 250
}

if (-not (Test-Path -LiteralPath $stagedExe)) {
    throw "Staged update binary missing"
}
$actualHash = (Get-FileHash -LiteralPath $stagedExe -Algorithm SHA256).Hash.ToLowerInvariant()
if ($expectedHash -and $actualHash -ne $expectedHash) {
    throw "Staged update SHA-256 mismatch"
}

if (Test-Path -LiteralPath $backupExe) {
    Remove-Item -LiteralPath $backupExe -Force -ErrorAction SilentlyContinue
}

$movedOld = $false
for ($attempt = 0; $attempt -lt 12; $attempt++) {
    try {
        Move-Item -LiteralPath $targetExe -Destination $backupExe -Force
        $movedOld = $true
        break
    } catch {
        Start-Sleep -Milliseconds 300
    }
}
if (-not $movedOld) {
    throw "Failed to move existing executable aside"
}

try {
    Move-Item -LiteralPath $stagedExe -Destination $targetExe -Force
} catch {
    if (Test-Path -LiteralPath $backupExe) {
        Move-Item -LiteralPath $backupExe -Destination $targetExe -Force -ErrorAction SilentlyContinue
    }
    Start-Process -FilePath $targetExe -WorkingDirectory $targetDir%s -ErrorAction SilentlyContinue
    throw
}

$complianceFiles = @('LICENSE', 'NOTICE', 'THIRD-PARTY-NOTICES.md', 'SOURCE.txt', 'README.txt', 'sbom.json', 'SHA256SUMS.txt')
if ($bundleDir -and (Test-Path -LiteralPath $bundleDir)) {
    foreach ($f in $complianceFiles) {
        $src = Join-Path $bundleDir $f
        if (Test-Path -LiteralPath $src) {
            Copy-Item -LiteralPath $src -Destination (Join-Path $targetDir $f) -Force -ErrorAction SilentlyContinue
        }
    }
}

Start-Process -FilePath $targetExe -WorkingDirectory $targetDir%s

if ($stagedDir -and (Test-Path -LiteralPath $stagedDir)) {
    Remove-Item -LiteralPath $stagedDir -Recurse -Force -ErrorAction SilentlyContinue
}
if ($PSCommandPath -and (Test-Path -LiteralPath $PSCommandPath)) {
    Remove-Item -LiteralPath $PSCommandPath -Force -ErrorAction SilentlyContinue
}
`, spec.ParentPID, targetExe, stagedExe, expectedHash, bundleDir, stagedDir, relaunchExpr, relaunchExpr)
}

func checkDirWritable(dir string) error {
	clean := strings.TrimSpace(dir)
	if clean == "" {
		return os.ErrInvalid
	}
	f, err := os.CreateTemp(clean, ".rockpan-write-probe-*")
	if err != nil {
		return err
	}
	probePath := f.Name()
	_ = f.Close()
	_ = os.Remove(probePath)
	return nil
}

func cleanupPreviousExeBackup(exePath string) {
	clean := strings.TrimSpace(exePath)
	if clean == "" {
		return
	}
	_ = os.Remove(clean + ".bak")
}

func buildSelfUpdateRelaunchArgs(dataDir, defaultDataDir string) []string {
	d1 := filepath.Clean(strings.TrimSpace(dataDir))
	d2 := filepath.Clean(strings.TrimSpace(defaultDataDir))
	if d1 == "" || strings.EqualFold(d1, d2) {
		return nil
	}
	return []string{"--data-dir", dataDir}
}
