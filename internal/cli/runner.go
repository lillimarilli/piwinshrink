package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/spf13/pflag"

	"piwinshrink/internal/catalog"
	"piwinshrink/internal/compress"
	"piwinshrink/internal/customize"
	"piwinshrink/internal/disk"
	"piwinshrink/internal/image"
	"piwinshrink/internal/shrink"
)

const Version = "2.0.0"

// Execute parses command-line arguments and runs the CLI workflow. Returns process exit code.
func Execute(args []string) int {
	fs := pflag.NewFlagSet("piwinshrink", pflag.ContinueOnError)
	fs.SortFlags = false

	skipAutoExpand := fs.BoolP("skip-autoexpand", "s", false, "Kein Auto-Expand beim ersten Booten einrichten")
	prepareClean := fs.BoolP("prepare", "p", false, "Bereinige Logs, APT-Cache und /tmp vor dem Verkleinern")
	anonymize := fs.Bool("anonymize", false, "Entferne zusaetzlich .bash_history & SSH-Host-Keys (falls Regen-Service existiert)")
	advRepair := fs.BoolP("repair", "r", false, "Erweiterte Dateisystemreparatur (Alternativ-Superblock), falls e2fsck fehlschlaegt")
	gzipFlag := fs.BoolP("gzip", "z", false, "Komprimiere verkleinertes Image mit Gzip (.img.gz)")
	xzFlag := fs.BoolP("xz", "Z", false, "Komprimiere verkleinertes Image mit XZ (.img.xz)")
	zstdFlag := fs.Bool("zstd", false, "Komprimiere verkleinertes Image mit Zstandard (.img.zst)")
	parallelFlag := fs.BoolP("parallel", "a", true, "Mehrkern-Komprimierung verwenden (Standard: aktiv)")
	keepRaw := fs.BoolP("keep", "k", false, "Unkomprimierte .img Datei nach Komprimierung behalten")
	noZerofree := fs.Bool("no-zerofree", false, "Freie ext4-Bloecke vor dem Komprimieren nicht nullen")
	debugFlag := fs.BoolP("debug", "d", false, "Schreibe detailliertes Debug-Log (piwinshrink.log)")
	verboseFlag := fs.BoolP("verbose", "v", false, "Ausfuehrliche Konsolenausgabe")
	noUpdateStub := fs.BoolP("no-update-check", "n", false, "Kompatibilitaets-Flag zu pishrink (ignoriert)")
	inspectFlag := fs.Bool("inspect", false, "Analysiere Image-Partitionen & ext4-Superblock ohne Aenderungen")
	listDrives := fs.Bool("list-drives", false, "Liste erkannte SD-Karten-Laufwerke auf (Festplatten gesperrt)")
	listOS := fs.Bool("list-os", false, "Liste offizielle Raspberry Pi OS Download-Images auf")
	writeDrive := fs.Int("write-drive", -1, "Schreibe Quell-Image sicher auf SD-Karte (PhysicalDriveN)")
	verifyWrite := fs.Bool("verify", true, "Verifiziere geschriebene Sektoren per SHA-256 (bei --write-drive)")
	applySavedCustom := fs.Bool("apply-saved-custom", false, "Wende gespeicherte OS-Customisation (SSH/WLAN/User) an")
	fromDrive := fs.Int("from-drive", -1, "Lese zuerst physische SD-Karte (PhysicalDriveN) in Zieldatei ein")
	fullRead := fs.Bool("full-read", false, "Bei --from-drive gesamte SD-Karte statt Smart-Read bis Partitionsende lesen")
	jsonOut := fs.Bool("json", false, "Ausgabe als JSON (fuer --inspect / --list-drives)")
	versionFlag := fs.BoolP("version", "V", false, "Programmversion anzeigen")
	helpFlag := fs.BoolP("help", "h", false, "Hilfe anzeigen")

	fs.Usage = func() {
		fmt.Fprintf(os.Stderr, "PiWinShrink v%s - Standalone Raspberry Pi Image Shrinker fuer Windows (ohne WSL)\n\n", Version)
		fmt.Fprintf(os.Stderr, "Verwendung:\n")
		fmt.Fprintf(os.Stderr, "  piwinshrink [Optionen] quellimage.img [zielimage.img]\n")
		fmt.Fprintf(os.Stderr, "  piwinshrink --from-drive <Nr> [Optionen] zielimage.img\n")
		fmt.Fprintf(os.Stderr, "  piwinshrink --inspect quellimage.img\n")
		fmt.Fprintf(os.Stderr, "  piwinshrink --list-drives\n\n")
		fmt.Fprintf(os.Stderr, "Optionen:\n")
		fs.PrintDefaults()
	}

	if err := fs.Parse(args); err != nil {
		fmt.Fprintf(os.Stderr, "Fehler: %v\n\n", err)
		fs.Usage()
		return 2
	}
	_ = noUpdateStub

	if *helpFlag {
		fs.Usage()
		return 0
	}
	if *versionFlag {
		fmt.Printf("PiWinShrink v%s (e2fsprogs 1.47.2 Windows Userspace Engine)\n", Version)
		return 0
	}

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	if *listDrives {
		drives, err := disk.ListRemovableDrives(ctx)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Fehler beim Auflisten der Laufwerke: %v\n", err)
			return 1
		}
		if *jsonOut {
			enc := json.NewEncoder(os.Stdout)
			enc.SetIndent("", "  ")
			_ = enc.Encode(drives)
			return 0
		}
		if len(drives) == 0 {
			fmt.Println("Keine echten SD-Karten-Laufwerke gefunden (interne & externe Festplatten sind ausgeblendet).")
			return 0
		}
		fmt.Printf("%-8s %-32s %-18s %-12s %s\n", "DRIVE", "MODELL", "MEDIENTYP", "GROESSE", "BUCHSTABEN")
		for _, d := range drives {
			fmt.Printf("#%-7d %-32s %-18s %-12s %s\n",
				d.Number,
				truncateStr(d.FriendlyName, 32),
				truncateStr(d.MediaType, 18),
				FormatBytes(int64(d.SizeBytes)),
				strings.Join(d.DriveLetters, ", "),
			)
		}
		return 0
	}

	if *listOS {
		items, err := catalog.FetchImages(ctx)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Fehler beim Laden des Raspberry Pi OS Katalogs: %v\n", err)
			return 1
		}
		if *jsonOut {
			enc := json.NewEncoder(os.Stdout)
			enc.SetIndent("", "  ")
			_ = enc.Encode(items)
			return 0
		}
		for i, it := range items {
			if i >= 25 && !*verboseFlag {
				fmt.Printf("... (%d weitere Images, mit -v alle anzeigen)\n", len(items)-25)
				break
			}
			fmt.Printf("%-38s | %-13s | %8s | %s\n",
				truncateStr(it.Name, 38), it.InitFormat, FormatBytes(it.ImageDownloadSize), it.ReleaseDate)
		}
		return 0
	}

	pos := fs.Args()

	if *writeDrive >= 0 {
		if len(pos) < 1 {
			fmt.Fprintln(os.Stderr, "Fehler: Bitte eine Image-Datei fuer --write-drive angeben.")
			return 2
		}
		var hook disk.PostFlashHook
		if *applySavedCustom {
			saved := customize.LoadSaved()
			saved.Enabled = true
			hook = func(rw disk.TargetReadWriter) error {
				_, err := customize.ApplyToDiskOrImage(rw, saved, "", func(m string) { fmt.Println("  >", m) })
				return err
			}
		}
		wRes, err := disk.WriteImageToSDCard(ctx, disk.WriteOptions{
			DriveNumber:      *writeDrive,
			ImagePath:        pos[0],
			VerifyAfterWrite: *verifyWrite,
			PostFlash:        hook,
			OnLog:            func(m string) { fmt.Println(" ", m) },
			OnStageProgress: func(stage string, done, total int64, mbps float64) {
				pct := float64(done) * 100 / float64(maxInt64(total, 1))
				fmt.Printf("\r  [%s] %5.1f%% (%s / %s) @ %.1f MB/s   ",
					strings.ToUpper(stage), pct, FormatBytes(done), FormatBytes(total), mbps)
			},
		})
		fmt.Println()
		if err != nil {
			fmt.Fprintf(os.Stderr, "FEHLER beim Schreiben: %v\n", err)
			return 1
		}
		fmt.Printf("Erfolgreich %s auf %s geschrieben!\n", FormatBytes(wRes.BytesWritten), wRes.DevicePath)
		return 0
	}
	if *inspectFlag {
		if len(pos) < 1 {
			fmt.Fprintln(os.Stderr, "Fehler: Bitte eine Image-Datei fuer --inspect angeben.")
			return 2
		}
		info, err := image.Inspect(pos[0])
		if err != nil {
			fmt.Fprintf(os.Stderr, "Analyse fehlgeschlagen: %v\n", err)
			return 1
		}
		if *jsonOut {
			enc := json.NewEncoder(os.Stdout)
			enc.SetIndent("", "  ")
			_ = enc.Encode(info)
			return 0
		}
		printInspection(info)
		return 0
	}

	var inputPath, outputPath string
	inPlace := false

	if *fromDrive >= 0 {
		if len(pos) < 1 {
			fmt.Fprintln(os.Stderr, "Fehler: Bei --from-drive muss eine Ziel-Image-Datei angegeben werden.")
			return 2
		}
		targetRaw := pos[0]
		fmt.Printf("==> Lese physisches Laufwerk PhysicalDrive%d nach %s ...\n", *fromDrive, targetRaw)
		written, err := disk.ReadPhysicalDriveToImage(ctx, *fromDrive, targetRaw, !*fullRead, func(done, total int64, mbps float64) {
			pct := float64(done) * 100 / float64(maxInt64(total, 1))
			fmt.Printf("\r    SD-Backup: %5.1f%% (%s / %s) @ %.1f MB/s   ", pct, FormatBytes(done), FormatBytes(total), mbps)
		})
		fmt.Println()
		if err != nil {
			fmt.Fprintf(os.Stderr, "SD-Karten-Backup fehlgeschlagen: %v\n", err)
			return 1
		}
		fmt.Printf("==> %s erfolgreich eingelesen. Starte Verkleinerung...\n", FormatBytes(written))
		inputPath = targetRaw
		outputPath = targetRaw
		inPlace = true
	} else {
		if len(pos) < 1 {
			fs.Usage()
			return 2
		}
		inputPath = pos[0]
		if len(pos) >= 2 {
			outputPath = pos[1]
			inPlace = false
		} else {
			inPlace = true
		}
	}

	var compFmt compress.Format
	switch {
	case *zstdFlag:
		compFmt = compress.FormatZstd
	case *xzFlag:
		compFmt = compress.FormatXZ
	case *gzipFlag:
		compFmt = compress.FormatGzip
	}

	debugLog := ""
	if *debugFlag {
		debugLog = "piwinshrink.log"
	}

	cfg := shrink.Config{
		InputPath:         inputPath,
		OutputPath:        outputPath,
		InPlace:           inPlace,
		SkipAutoExpand:    *skipAutoExpand,
		CleanLogsAndCache: *prepareClean,
		AnonymizeImage:    *anonymize,
		AdvancedRepair:    *advRepair,
		ZeroFreeSpace:     !*noZerofree,
		Compression:       compFmt,
		ParallelCompress:  *parallelFlag,
		KeepUncompressed:  *keepRaw,
		DebugLogPath:      debugLog,
		Verbose:           *verboseFlag,
	}

	fmt.Printf("PiWinShrink v%s\n", Version)
	lastStage := ""
	res, err := shrink.Run(ctx, cfg, shrink.Callbacks{
		OnProgress: func(ev shrink.ProgressEvent) {
			if ev.Stage != lastStage {
				if lastStage != "" {
					fmt.Println()
				}
				lastStage = ev.Stage
			}
			if ev.SpeedMBps > 0 {
				fmt.Printf("\r[%d/%d] %5.1f%% | %-58s (%.1f MB/s)",
					ev.StepNumber, ev.TotalSteps, ev.Percent, truncateStr(ev.Message, 58), ev.SpeedMBps)
			} else {
				fmt.Printf("\r[%d/%d] %5.1f%% | %-68s",
					ev.StepNumber, ev.TotalSteps, ev.Percent, truncateStr(ev.Message, 68))
			}
		},
		OnLog: func(line string) {
			if *verboseFlag {
				fmt.Printf("\n  > %s", line)
			}
		},
	})
	fmt.Println()
	if err != nil {
		fmt.Fprintf(os.Stderr, "\nFEHLER: %v\n", err)
		return 1
	}

	fmt.Printf("\nErfolgreich abgeschlossen in %s!\n", res.ElapsedFormatted)
	fmt.Printf("  Ausgabedatei : %s\n", res.FinalOutputPath)
	fmt.Printf("  Vorher       : %s\n", FormatBytes(res.OriginalSizeBytes))
	fmt.Printf("  Nachher      : %s (Ersparnis: %s / %.1f%%)\n",
		FormatBytes(res.FinalOutputBytes), FormatBytes(res.SavedBytes), res.SavedPercent)
	fmt.Printf("  Schema/UUID  : %s (PARTUUID=%s)\n", res.PartitionScheme, res.PartUUID)
	fmt.Printf("  Auto-Expand  : %s\n", res.AutoExpandMode)
	return 0
}

func printInspection(info *image.InspectionResult) {
	fmt.Printf("Datei        : %s (%s)\n", info.FilePath, FormatBytes(info.FileSizeBytes))
	if info.IsCompressedInput {
		fmt.Printf("Archivformat : %s (wird beim Shrinken automatisch entpackt)\n", strings.ToUpper(info.CompressionFormat))
		return
	}
	if !info.Shrinkable {
		fmt.Printf("Status       : Nicht verkleinerbar (%s)\n", info.ReasonIfNotShrinkable)
		return
	}
	fmt.Printf("Schema       : %s (Disk-ID: %s)\n", info.Table.Scheme, info.Table.DiskID)
	fmt.Println("Partitionen  :")
	for _, p := range info.Table.Partitions {
		fmt.Printf("  #%d  %-22s Start=%-12d Groesse=%-10s PARTUUID=%s\n",
			p.Number, p.TypeLabel, p.StartByte, FormatBytes(int64(p.SizeBytes)), p.PartUUID)
	}
	if info.RootExt4 != nil {
		e := info.RootExt4
		fmt.Printf("Root-ext4    : Label=%q | Belegt=%s / %s | Blockgroesse=%d B\n",
			e.VolumeName, FormatBytes(int64(e.UsedBytes)), FormatBytes(int64(e.TotalBytes)), e.BlockSize)
		fmt.Printf("ext4-Features: %s\n", strings.Join(e.Features, ", "))
		fmt.Printf("Prognose     : ~%s nach Verkleinerung (ca. %.1f%% Ersparnis vor Kompression)\n",
			FormatBytes(info.EstimatedShrunkBytes), info.EstimatedSavedPercent)
	}
}

// FormatBytes formats a byte count into human-readable KiB/MiB/GiB.
func FormatBytes(b int64) string {
	const unit = 1024
	if b < unit {
		return fmt.Sprintf("%d B", b)
	}
	div, exp := int64(unit), 0
	for n := b / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.2f %ciB", float64(b)/float64(div), "KMGTPE"[exp])
}

func truncateStr(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	if maxLen <= 3 {
		return s[:maxLen]
	}
	return s[:maxLen-3] + "..."
}

func maxInt64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}
