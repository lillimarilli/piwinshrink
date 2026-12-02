package shrink

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"piwinshrink/internal/bootfat"
	"piwinshrink/internal/cleanup"
	"piwinshrink/internal/compress"
	"piwinshrink/internal/customize"
	"piwinshrink/internal/disk"
	"piwinshrink/internal/image"
	"piwinshrink/internal/partition"
	"piwinshrink/internal/tools"
)

// Config defines all options for a PiWinShrink execution run.
type Config struct {
	InputPath         string              `json:"inputPath"`
	OutputPath        string              `json:"outputPath"`        // Empty or equal to InputPath => in-place shrink
	InPlace           bool                `json:"inPlace"`           // Modify InputPath directly without copying
	SkipAutoExpand    bool                `json:"skipAutoExpand"`    // -s
	CleanLogsAndCache bool                `json:"cleanLogsAndCache"` // -p
	AnonymizeImage    bool                `json:"anonymizeImage"`    // Reset bash_history & SSH host keys (if regen service exists)
	AdvancedRepair    bool                `json:"advancedRepair"`    // -r
	ZeroFreeSpace     bool                `json:"zeroFreeSpace"`     // Zero unallocated ext4 blocks before truncating/compressing
	Customisation     *customize.Settings `json:"customisation,omitempty"`
	Compression       compress.Format     `json:"compression"`      // "", "gzip", "xz", "zstd"
	ParallelCompress  bool                `json:"parallelCompress"` // -a (default true in GUI)
	CompressionLevel  int                 `json:"compressionLevel"` // 0 = default (6)
	KeepUncompressed  bool                `json:"keepUncompressed"` // Keep .img alongside .img.zst/.xz/.gz
	DebugLogPath      string              `json:"debugLogPath"`     // -d
	Verbose           bool                `json:"verbose"`          // -v
}

// ProgressEvent reports structured stage updates to CLI or Wails GUI listeners.
type ProgressEvent struct {
	Stage          string  `json:"stage"`
	StepNumber     int     `json:"stepNumber"`
	TotalSteps     int     `json:"totalSteps"`
	Percent        float64 `json:"percent"`
	SpeedMBps      float64 `json:"speedMbps,omitempty"`
	Message        string  `json:"message"`
}

// Result summarizes the completed shrink operation.
type Result struct {
	SourcePath        string        `json:"sourcePath"`
	FinalOutputPath   string        `json:"finalOutputPath"`
	OriginalSizeBytes int64         `json:"originalSizeBytes"`
	ShrunkImgBytes    int64         `json:"shrunkImgBytes"`
	FinalOutputBytes  int64         `json:"finalOutputBytes"`
	SavedBytes        int64         `json:"savedBytes"`
	SavedPercent      float64       `json:"savedPercent"`
	AutoExpandMode    string        `json:"autoExpandMode"`
	CleanedFilesCount int           `json:"cleanedFilesCount"`
	PartUUID          string        `json:"partUuid"`
	PartitionScheme   string        `json:"partitionScheme"`
	Elapsed           time.Duration `json:"elapsed"`
	ElapsedFormatted  string        `json:"elapsedFormatted"`
}

// Callbacks connects the shrink pipeline to UI or CLI output handlers.
type Callbacks struct {
	OnProgress func(ProgressEvent)
	OnLog      func(line string)
}

// Run executes the complete standalone Windows PiShrink pipeline in userspace.
func Run(ctx context.Context, cfg Config, cb Callbacks) (*Result, error) {
	startTime := time.Now()
	mgr := tools.Default()

	var logFile *os.File
	if cfg.DebugLogPath != "" {
		lf, err := os.OpenFile(cfg.DebugLogPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
		if err == nil {
			logFile = lf
			defer logFile.Close()
		}
	}

	logLine := func(msg string) {
		if logFile != nil {
			_, _ = fmt.Fprintf(logFile, "[%s] %s\n", time.Now().Format("15:04:05.000"), msg)
		}
		if cb.OnLog != nil {
			cb.OnLog(msg)
		}
	}

	totalSteps := 6
	if cfg.Compression != compress.FormatNone {
		totalSteps = 7
	}

	emit := func(step int, stage string, pct float64, mbps float64, msg string) {
		if cb.OnProgress != nil {
			cb.OnProgress(ProgressEvent{
				Stage:      stage,
				StepNumber: step,
				TotalSteps: totalSteps,
				Percent:    pct,
				SpeedMBps:  mbps,
				Message:    msg,
			})
		}
	}

	// Ensure toolkit is ready before doing heavy file copies
	toolDir, err := mgr.EnsureReady()
	if err != nil {
		return nil, err
	}
	logLine(fmt.Sprintf("Userspace-Toolkit bereit: %s", toolDir))

	srcStat, err := os.Stat(cfg.InputPath)
	if err != nil {
		return nil, fmt.Errorf("Quelldatei ungültig: %w", err)
	}
	origBytes := srcStat.Size()

	// Determine working .img path
	isCompIn, inFmt := image.DetectCompression(cfg.InputPath)
	workImgPath := cfg.OutputPath
	inPlace := cfg.InPlace || (workImgPath == "" && !isCompIn)

	if isCompIn && inPlace {
		// Compressed input cannot be modified in-place; unpack to stripped .img name
		workImgPath = stripCompressionExt(cfg.InputPath)
		inPlace = false
	}
	if inPlace {
		workImgPath = cfg.InputPath
	} else if workImgPath == "" {
		ext := filepath.Ext(cfg.InputPath)
		base := strings.TrimSuffix(cfg.InputPath, ext)
		workImgPath = base + "-shrunk.img"
	} else {
		// Strip trailing .gz / .xz / .zst if user typed archive name as OutputPath
		workImgPath = stripCompressionExt(workImgPath)
	}

	absIn, _ := filepath.Abs(cfg.InputPath)
	absWork, _ := filepath.Abs(workImgPath)
	if absIn == absWork {
		inPlace = true
	}

	if spCheck, spErr := disk.CheckShrinkSpace(cfg.InputPath, workImgPath, inPlace, string(cfg.Compression)); spErr == nil && !spCheck.Fits {
		return nil, errors.New(spCheck.Summary)
	}

	// STEP 1: Prepare working image (copy or decompress)
	if isCompIn {
		emit(1, "decompress", 2, 0, fmt.Sprintf("Entpacke %s-Archiv nach %s ...", strings.ToUpper(inFmt), filepath.Base(workImgPath)))
		logLine(fmt.Sprintf("Entpacke komprimiertes Quell-Image (%s) -> %s", inFmt, workImgPath))
		err := compress.DecompressFile(ctx, cfg.InputPath, workImgPath, inFmt, mgr, func(done, total int64, mbps float64) {
			p := 2.0
			if total > 0 {
				p = 2.0 + (float64(done)/float64(total))*13.0
			}
			emit(1, "decompress", p, mbps, fmt.Sprintf("Entpacke Quell-Archiv (%.0f%%)", float64(done)*100/float64(max64(total, 1))))
		})
		if err != nil {
			return nil, err
		}
		if st, err := os.Stat(workImgPath); err == nil {
			origBytes = st.Size()
		}
	} else if !inPlace {
		emit(1, "copy", 2, 0, fmt.Sprintf("Erstelle Arbeitskopie %s ...", filepath.Base(workImgPath)))
		logLine(fmt.Sprintf("Kopiere %s -> %s", cfg.InputPath, workImgPath))
		err := compress.CopyFileWithProgress(ctx, cfg.InputPath, workImgPath, func(done, total int64, mbps float64) {
			p := 2.0 + (float64(done)/float64(max64(total, 1)))*13.0
			emit(1, "copy", p, mbps, fmt.Sprintf("Kopiere Image-Datei (%.0f%%)", float64(done)*100/float64(max64(total, 1))))
		})
		if err != nil {
			return nil, fmt.Errorf("Arbeitskopie konnte nicht erstellt werden: %w", err)
		}
	} else {
		emit(1, "prepare", 15, 0, "In-Place Modus aktiv (arbeite direkt auf Quell-Image)")
		logLine("Arbeite direkt auf Image-Datei (In-Place): " + workImgPath)
	}

	// STEP 2: Inspect partition table & root ext4 partition
	emit(2, "inspect", 18, 0, "Analysiere Partitionstabelle (MBR/GPT) und ext4-Superblock...")
	imgFile, err := os.OpenFile(workImgPath, os.O_RDWR, 0)
	if err != nil {
		return nil, fmt.Errorf("konnte Arbeits-Image nicht oeffnen: %w", err)
	}
	tbl, err := partition.ReadTable(imgFile)
	if err != nil {
		imgFile.Close()
		return nil, err
	}
	lastPart, err := tbl.LastPartition()
	if err != nil {
		imgFile.Close()
		return nil, err
	}
	if lastPart.IsLogical {
		imgFile.Close()
		return nil, errors.New("logische EBR-Partitionen werden nicht unterstuetzt")
	}
	_, err = image.ReadExt4Superblock(imgFile, lastPart.StartByte)
	imgFile.Close()
	if err != nil {
		return nil, fmt.Errorf("letzte Partition (Nr. %d, Offset %d) ist kein gueltiges ext2/3/4-Dateisystem: %w",
			lastPart.Number, lastPart.StartByte, err)
	}

	pt, err := mgr.OpenPartitionTarget(ctx, workImgPath, lastPart.Number, lastPart.StartByte, lastPart.SizeBytes)
	if err != nil {
		return nil, err
	}
	defer func() { _ = pt.Close(0) }()
	spec := pt.Spec
	logLine(fmt.Sprintf("Gefundenes Schema: %s | Letzte Partition #%d | StartByte: %d | PARTUUID: %s | Target: %s",
		tbl.Scheme, lastPart.Number, lastPart.StartByte, lastPart.PartUUID, spec))

	// Read tune2fs geometry
	tuneRes, err := mgr.Run(ctx, "tune2fs", []string{"-l", spec}, nil, nil)
	if err != nil || tuneRes.ExitCode != 0 {
		return nil, fmt.Errorf("tune2fs fehlgeschlagen: %v (%s)", err, safeOutput(tuneRes))
	}
	currentBlocks, blockSize, err := tools.ParseTune2fsGeometry(tuneRes.Output)
	if err != nil {
		return nil, err
	}
	logLine(fmt.Sprintf("Aktuelles ext4-Dateisystem: %d Bloecke x %d Bytes (%.2f GiB)",
		currentBlocks, blockSize, float64(currentBlocks*blockSize)/(1024*1024*1024)))

	// STEP 3: Pre-check filesystem integrity (`e2fsck`)
	emit(3, "fsck", 24, 0, "Pruefe ext4-Dateisystemintegritaet (e2fsck)...")
	if err := runFsck(ctx, mgr, spec, cfg.AdvancedRepair, logLine); err != nil {
		return nil, err
	}

	// STEP 4: Optional system cleanup (-p) & Auto-Expand configuration
	editor := &cleanup.Ext4Editor{
		Mgr:           mgr,
		ImagePath:     workImgPath,
		PartStartByte: lastPart.StartByte,
		ExplicitSpec:  spec,
	}

	cleanedCount := 0
	if cfg.CleanLogsAndCache || cfg.AnonymizeImage {
		emit(4, "cleanup", 32, 0, "Bereinige temporaere Dateien, Logs und APT-Cache...")
		n, cErr := editor.RunPreparation(ctx, cleanup.Options{
			CleanLogsAndCache: cfg.CleanLogsAndCache,
			AnonymizeImage:    cfg.AnonymizeImage,
		}, logLine)
		if cErr != nil {
			logLine(fmt.Sprintf("WARNUNG: Bereinigung teilweise uebersprungen: %v", cErr))
		} else {
			cleanedCount = n
			logLine(fmt.Sprintf("Bereinigung abgeschlossen: %d Dateien entfernt.", cleanedCount))
		}
	}

	autoExpandMode := "disabled"
	if !cfg.SkipAutoExpand {
		emit(4, "autoexpand", 38, 0, "Konfiguriere automatisches Vergroessern beim ersten Booten (Auto-Expand)...")
		autoExpandMode = configureAutoExpand(ctx, workImgPath, tbl, editor, logLine)
	} else {
		logLine("Auto-Expand wurde auf Benutzerwunsch (-s) uebersprungen.")
	}

	// Re-verify filesystem cleanly after any debugfs writes before resizing
	if cleanedCount > 0 || autoExpandMode == "rc.local" {
		if err := runFsck(ctx, mgr, spec, cfg.AdvancedRepair, logLine); err != nil {
			return nil, fmt.Errorf("Dateisystempruefung nach Auto-Expand/Cleanup fehlgeschlagen: %w", err)
		}
	}

	// STEP 5: Compute minimum size (`resize2fs -P`) & shrink (`resize2fs -p`)
	emit(5, "resize", 45, 0, "Berechne minimale ext4-Dateisystemgroesse (resize2fs -P)...")
	minRes, err := mgr.Run(ctx, "resize2fs", []string{"-P", spec}, nil, nil)
	if err != nil || minRes.ExitCode != 0 {
		return nil, fmt.Errorf("resize2fs -P fehlgeschlagen: %v (%s)", err, safeOutput(minRes))
	}
	minBlocks, err := tools.ParseResize2fsMinBlocks(minRes.Output)
	if err != nil {
		return nil, err
	}
	logLine(fmt.Sprintf("Berechnetes Dateisystem-Minimum: %d Bloecke (aktuell: %d Bloecke)", minBlocks, currentBlocks))

	targetBlocks := currentBlocks
	if minBlocks < currentBlocks {
		// Add safety headroom matching PiShrink's proven heuristic (5000 / 1000 / 100 blocks)
		extraSpace := currentBlocks - minBlocks
		targetBlocks = minBlocks
		for _, pad := range []uint64{5000, 1000, 100} {
			if extraSpace > pad {
				targetBlocks = minBlocks + pad
				break
			}
		}

		emit(5, "resize", 50, 0, fmt.Sprintf("Verkleinere ext4-Dateisystem von %d auf %d Bloecke...", currentBlocks, targetBlocks))
		logLine(fmt.Sprintf("Starte resize2fs -p auf %d Bloecke (%.2f MiB)...",
			targetBlocks, float64(targetBlocks*blockSize)/(1024*1024)))

		res, err := mgr.Run(ctx, "resize2fs", []string{"-p", spec, fmt.Sprintf("%d", targetBlocks)}, nil, func(line string) {
			if cfg.Verbose {
				logLine("[resize2fs] " + line)
			}
			// Count 'X' progress markers in resize2fs -p output (40 chars wide)
			xs := strings.Count(line, "X")
			if xs > 0 && xs <= 40 {
				pct := 50.0 + (float64(xs)/40.0)*22.0
				emit(5, "resize", pct, 0, "Verkleinere ext4-Dateisystem und verschiebe Datenbloecke...")
			}
		})
		if err != nil || res.ExitCode != 0 {
			return nil, fmt.Errorf("resize2fs Verkleinerung fehlgeschlagen (Code %d): %s", exitCodeOf(res), safeOutput(res))
		}
		logLine("resize2fs erfolgreich abgeschlossen.")
	} else {
		logLine("Dateisystem befindet sich bereits auf Minimalgroesse – ueberspringe resize2fs.")
	}

	if cfg.ZeroFreeSpace {
		emit(5, "zerofree", 74, 0, "Nulle freie Datenbloecke fuer optimale Komprimierung (zerofree)...")
		if _, zBinErr := mgr.ResolveBinary("zerofree"); zBinErr == nil {
			zfRes, zfErr := mgr.Run(ctx, "zerofree", []string{"-v", spec}, nil, func(l string) {
				logLine("[zerofree] " + l)
			})
			if zfErr != nil || (zfRes != nil && zfRes.ExitCode != 0) {
				logLine(fmt.Sprintf("WARNUNG: zerofree uebersprungen: %v (%s)", zfErr, safeOutput(zfRes)))
			}
		} else {
			zeroedN, goZfErr := ZeroFreeSpaceExt4(ctx, pt.FilePath, pt.Offset)
			if goZfErr != nil {
				logLine(fmt.Sprintf("WARNUNG: Pure-Go zerofree uebersprungen: %v", goZfErr))
			} else {
				logLine(fmt.Sprintf("Pure-Go zerofree: %d ungenutzte Bloecke genullt.", zeroedN))
			}
		}
	}

	// Verify shrunk filesystem integrity before touching partition table
	emit(6, "verify", 78, 0, "Verifiziere verkleinertes Dateisystem (e2fsck)...")
	if err := runFsck(ctx, mgr, spec, false, logLine); err != nil {
		return nil, fmt.Errorf("Abschlusspruefung des verkleinerten Dateisystems fehlgeschlagen: %w", err)
	}

	// Flush/detach partition target (writes back shrunk slice or detaches hdiutil/losetup cleanly)
	newPartBytes := targetBlocks * blockSize
	if err := pt.Close(newPartBytes); err != nil {
		return nil, fmt.Errorf("Fehler beim Abschliessen der Partitions-Session: %w", err)
	}

	// STEP 6: Shrink MBR/GPT partition in-place & truncate .img file
	emit(6, "truncate", 82, 0, fmt.Sprintf("Passe %s-Partitionstabelle an und kuerze Image-Datei...", tbl.Scheme))
	fEdit, err := os.OpenFile(workImgPath, os.O_RDWR, 0)
	if err != nil {
		return nil, err
	}
	shrunkImgBytes, err := partition.ResizeLastPartition(fEdit, newPartBytes)
	fEdit.Close()
	if err != nil {
		return nil, err
	}
	logLine(fmt.Sprintf("Partitionstabelle (%s) aktualisiert und Image gekuerzt auf %d Bytes (%.2f MiB).",
		tbl.Scheme, shrunkImgBytes, float64(shrunkImgBytes)/(1024*1024)))

	if cfg.Customisation != nil && cfg.Customisation.Enabled {
		fCust, cErr := os.OpenFile(workImgPath, os.O_RDWR, 0)
		if cErr == nil {
			appliedFmt, aErr := customize.ApplyToDiskOrImage(fCust, *cfg.Customisation, "", logLine)
			_ = fCust.Sync()
			fCust.Close()
			if aErr != nil {
				return nil, fmt.Errorf("OS-Customisation fehlgeschlagen: %w", aErr)
			}
			logLine(fmt.Sprintf("OS-Customisation (%s) erfolgreich angewendet.", appliedFmt))
		}
	}

	finalOutPath := workImgPath
	finalOutBytes := shrunkImgBytes

	// STEP 7: Optional Multi-Core Compression (.img.zst / .img.xz / .img.gz)
	if cfg.Compression != compress.FormatNone {
		archivePath := workImgPath + cfg.Compression.Extension()
		emit(7, "compress", 85, 0, fmt.Sprintf("Komprimiere Image nach %s (%s)...",
			filepath.Base(archivePath), strings.ToUpper(string(cfg.Compression))))
		logLine(fmt.Sprintf("Starte Komprimierung (%s, Parallel=%v) -> %s",
			cfg.Compression, cfg.ParallelCompress, archivePath))

		err := compress.CompressFile(ctx, workImgPath, archivePath, cfg.Compression, cfg.ParallelCompress, cfg.CompressionLevel, mgr,
			func(done, total int64, mbps float64) {
				p := 85.0 + (float64(done)/float64(max64(total, 1)))*14.0
				emit(7, "compress", p, mbps, fmt.Sprintf("Komprimiere nach %s (%.0f%%)",
					cfg.Compression.Extension(), float64(done)*100/float64(max64(total, 1))))
			})
		if err != nil {
			return nil, err
		}

		if st, err := os.Stat(archivePath); err == nil {
			finalOutBytes = st.Size()
		}
		finalOutPath = archivePath

		if !cfg.KeepUncompressed {
			_ = os.Remove(workImgPath)
		}
		logLine(fmt.Sprintf("Komprimierung abgeschlossen: %s (%.2f MiB)", finalOutPath, float64(finalOutBytes)/(1024*1024)))
	}

	elapsed := time.Since(startTime)
	saved := origBytes - finalOutBytes
	var savedPct float64
	if origBytes > 0 && saved > 0 {
		savedPct = (float64(saved) / float64(origBytes)) * 100.0
	}

	emit(totalSteps, "done", 100, 0, fmt.Sprintf("Fertig! Gespart: %.1f%% in %s", savedPct, formatDuration(elapsed)))

	return &Result{
		SourcePath:        cfg.InputPath,
		FinalOutputPath:   finalOutPath,
		OriginalSizeBytes: origBytes,
		ShrunkImgBytes:    shrunkImgBytes,
		FinalOutputBytes:  finalOutBytes,
		SavedBytes:        saved,
		SavedPercent:      savedPct,
		AutoExpandMode:    autoExpandMode,
		CleanedFilesCount: cleanedCount,
		PartUUID:          lastPart.PartUUID,
		PartitionScheme:   tbl.Scheme,
		Elapsed:           elapsed,
		ElapsedFormatted:  formatDuration(elapsed),
	}, nil
}

func runFsck(ctx context.Context, mgr *tools.Manager, spec string, advancedRepair bool, logLine func(string)) error {
	res, err := mgr.Run(ctx, "e2fsck", []string{"-pf", spec}, nil, nil)
	if err == nil && res.ExitCode < 4 {
		logLine(fmt.Sprintf("e2fsck -pf erfolgreich (Code %d).", res.ExitCode))
		return nil
	}
	logLine(fmt.Sprintf("e2fsck meldete Fehler (Code %d) – starte automatische Reparatur (e2fsck -fy)...", exitCodeOf(res)))
	res2, err2 := mgr.Run(ctx, "e2fsck", []string{"-fy", spec}, nil, nil)
	if err2 == nil && res2.ExitCode < 4 {
		logLine("Dateisystem erfolgreich repariert (e2fsck -fy).")
		return nil
	}
	if advancedRepair {
		logLine("Starte erweiterte Superblock-Reparatur (e2fsck -fy -b 32768)...")
		res3, err3 := mgr.Run(ctx, "e2fsck", []string{"-fy", "-b", "32768", spec}, nil, nil)
		if err3 == nil && res3.ExitCode < 4 {
			logLine("Erweiterte Dateisystemreparatur erfolgreich.")
			return nil
		}
	}
	return fmt.Errorf("ext4-Dateisystem beschaedigt und konnte nicht repariert werden: %s", safeOutput(res2))
}

func configureAutoExpand(ctx context.Context, imgPath string, tbl *partition.Table, editor *cleanup.Ext4Editor, logLine func(string)) string {
	// Strategy 1: Official Raspberry Pi OS init_resize.sh in FAT boot cmdline.txt (Bookworm / Trixie / Bullseye)
	hasInitResize := editor.FileExists(ctx, "/usr/lib/raspi-config/init_resize.sh")
	if hasInitResize && len(tbl.Partitions) >= 2 {
		bootPart := tbl.Partitions[0]
		f, err := os.OpenFile(imgPath, os.O_RDWR, 0)
		if err == nil {
			modified, fatErr := bootfat.EnsureInitResizeInCmdline(f, bootPart.StartByte)
			f.Close()
			if fatErr == nil {
				if modified {
					logLine("Auto-Expand aktiviert via FAT cmdline.txt (init=/usr/lib/raspi-config/init_resize.sh).")
				} else {
					logLine("Auto-Expand (init_resize.sh) war bereits in cmdline.txt aktiv.")
				}
				return "cmdline.txt (init_resize.sh)"
			}
			logLine(fmt.Sprintf("Hinweis: cmdline.txt Auto-Expand nicht anwendbar (%v) – nutze /etc/rc.local Fallback.", fatErr))
		}
	}

	// Strategy 2: Classic PiShrink /etc/rc.local injection via debugfs -w
	if err := editor.InjectRcLocalAutoExpand(ctx); err != nil {
		logLine(fmt.Sprintf("WARNUNG: Auto-Expand konnte nicht eingerichtet werden: %v", err))
		return "skipped"
	}
	logLine("Auto-Expand aktiviert via /etc/rc.local (Mode 0755).")
	return "rc.local"
}

func stripCompressionExt(p string) string {
	lower := strings.ToLower(p)
	for _, ext := range []string{".gz", ".xz", ".zst", ".zstd"} {
		if strings.HasSuffix(lower, ext) {
			return p[:len(p)-len(ext)]
		}
	}
	return p
}

func safeOutput(r *tools.RunResult) string {
	if r == nil {
		return ""
	}
	return strings.TrimSpace(r.Output)
}

func exitCodeOf(r *tools.RunResult) int {
	if r == nil {
		return -1
	}
	return r.ExitCode
}

func max64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

func formatDuration(d time.Duration) string {
	secs := int(d.Round(time.Second).Seconds())
	if secs < 60 {
		return fmt.Sprintf("%ds", secs)
	}
	return fmt.Sprintf("%dm %02ds", secs/60, secs%60)
}
