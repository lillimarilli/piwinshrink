package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	"piwinshrink/internal/catalog"
	"piwinshrink/internal/compress"
	"piwinshrink/internal/customize"
	"piwinshrink/internal/disk"
	"piwinshrink/internal/image"
	"piwinshrink/internal/shrink"
	"piwinshrink/internal/sshclient"
)

// App binds backend operations to the Wails v2 desktop frontend.
type App struct {
	ctx        context.Context
	mu         sync.Mutex
	cancelFunc context.CancelFunc
	running    bool

	hostStore *sshclient.Store
	sshMu     sync.Mutex
	sshSess   *sshclient.Session
}

func NewApp() *App {
	return &App{
		hostStore: sshclient.NewStore(""),
	}
}

func (a *App) startup(ctx context.Context) {
	a.ctx = ctx
	runtime.OnFileDrop(ctx, func(x, y int, paths []string) {
		if len(paths) > 0 {
			runtime.EventsEmit(ctx, "file:dropped", paths[0])
		}
	})
}

func (a *App) shutdown(ctx context.Context) {
	a.DisconnectSSH()
}

type AppStatus struct {
	Version       string `json:"version"`
	IsAdmin       bool   `json:"isAdmin"`
	CacheDir      string `json:"cacheDir"`
	LaunchDir     string `json:"launchDir"`
	HostsFilePath string `json:"hostsFilePath"`
}

func (a *App) GetStatus() AppStatus {
	return AppStatus{
		Version:       "2.1.0",
		IsAdmin:       disk.IsRunningAsAdmin(),
		CacheDir:      catalog.CacheDir(),
		LaunchDir:     a.hostStore.BaseDir(),
		HostsFilePath: a.hostStore.FilePath(),
	}
}

// --- Space & Capacity Checkers ---

func (a *App) CheckShrinkSpace(inputPath, outputPath string, inPlace bool, compression string) (*disk.SpaceCheckResult, error) {
	if strings.TrimSpace(inputPath) == "" {
		return nil, nil
	}
	return disk.CheckShrinkSpace(inputPath, outputPath, inPlace, compression)
}

func (a *App) CheckBackupSpace(driveNumber int, smartRead bool, outputPath string, compression string) (*disk.SpaceCheckResult, error) {
	if driveNumber < 0 || strings.TrimSpace(outputPath) == "" {
		return nil, nil
	}
	return disk.CheckSDBackupSpace(a.ctx, driveNumber, smartRead, outputPath, compression)
}

func (a *App) CheckWriteSpace(downloadBytes int64, isCached bool, unpackedBytes int64, sdCardBytes uint64) (*disk.SpaceCheckResult, error) {
	return disk.CheckWriteAndDownloadSpace(catalog.CacheDir(), downloadBytes, isCached, unpackedBytes, sdCardBytes)
}

// --- File Dialogs & Inspection ---

func (a *App) SelectInputImage() (string, error) {
	return runtime.OpenFileDialog(a.ctx, runtime.OpenDialogOptions{
		Title: "Raspberry Pi Image auswaehlen",
		Filters: []runtime.FileFilter{
			{
				DisplayName: "Raspberry Pi Images (*.img, *.img.xz, *.img.gz, *.img.zst)",
				Pattern:     "*.img;*.xz;*.gz;*.zst;*.raw",
			},
			{DisplayName: "Alle Dateien (*.*)", Pattern: "*.*"},
		},
	})
}

func (a *App) SelectSSHPubKeyFile() (string, error) {
	defaultDir := filepath.Join(a.hostStore.BaseDir(), "ssh_keys")
	if _, err := os.Stat(defaultDir); err != nil {
		home, _ := os.UserHomeDir()
		defaultDir = filepath.Join(home, ".ssh")
	}
	chosen, err := runtime.OpenFileDialog(a.ctx, runtime.OpenDialogOptions{
		Title:            "SSH Public-Key (.pub) auswaehlen",
		DefaultDirectory: defaultDir,
		Filters: []runtime.FileFilter{
			{DisplayName: "SSH Public Key (*.pub)", Pattern: "*.pub"},
			{DisplayName: "Alle Dateien (*.*)", Pattern: "*.*"},
		},
	})
	if err != nil || chosen == "" {
		return "", err
	}
	b, err := os.ReadFile(chosen)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(b)), nil
}

func (a *App) SelectSSHPrivateKeyFile() (string, error) {
	defaultDir := filepath.Join(a.hostStore.BaseDir(), "ssh_keys")
	if _, err := os.Stat(defaultDir); err != nil {
		home, _ := os.UserHomeDir()
		defaultDir = filepath.Join(home, ".ssh")
	}
	chosen, err := runtime.OpenFileDialog(a.ctx, runtime.OpenDialogOptions{
		Title:            "SSH Private-Key auswaehlen",
		DefaultDirectory: defaultDir,
		Filters: []runtime.FileFilter{
			{DisplayName: "Alle Dateien (*.*)", Pattern: "*.*"},
		},
	})
	if err != nil || chosen == "" {
		return "", err
	}
	if rel, rErr := filepath.Rel(a.hostStore.BaseDir(), chosen); rErr == nil && !strings.HasPrefix(rel, "..") {
		return rel, nil
	}
	return chosen, nil
}

func (a *App) SelectOutputImage(defaultPath string) (string, error) {
	dir := ""
	name := "raspios-shrunk.img"
	if defaultPath != "" {
		dir = filepath.Dir(defaultPath)
		name = filepath.Base(defaultPath)
	}
	return runtime.SaveFileDialog(a.ctx, runtime.SaveDialogOptions{
		Title:            "Ziel-Image speichern unter",
		DefaultDirectory: dir,
		DefaultFilename:  name,
		Filters: []runtime.FileFilter{
			{DisplayName: "Disk Image (*.img)", Pattern: "*.img"},
		},
	})
}

func (a *App) InspectImage(path string) (*image.InspectionResult, error) {
	if strings.TrimSpace(path) == "" {
		return nil, errors.New("kein Dateipfad angegeben")
	}
	return image.Inspect(path)
}

func (a *App) ListRemovableDrives() ([]disk.DriveInfo, error) {
	return disk.ListRemovableDrives(a.ctx)
}

func (a *App) FetchOSCatalog() ([]catalog.OSImage, error) {
	return catalog.FetchImages(a.ctx)
}

func (a *App) GetCustomisation() customize.Settings {
	return customize.LoadSaved()
}

func (a *App) SaveCustomisation(s customize.Settings) (customize.Settings, error) {
	return customize.Save(s)
}

// --- SSH Key Generator, Portable Host Store & Live PTY Session ---

func (a *App) GenerateSSHKeyPair(label string) (*sshclient.GeneratedKeyPair, error) {
	return sshclient.GenerateEd25519KeyPair(a.hostStore.BaseDir(), label, "")
}

func (a *App) ListSSHHosts() ([]sshclient.HostProfile, error) {
	return a.hostStore.List()
}

func (a *App) SaveSSHHost(prof sshclient.HostProfile) ([]sshclient.HostProfile, error) {
	_, all, err := a.hostStore.Upsert(prof)
	return all, err
}

func (a *App) DeleteSSHHost(id string) ([]sshclient.HostProfile, error) {
	return a.hostStore.Delete(id)
}

func (a *App) ConnectSSH(prof sshclient.HostProfile, cols int, rows int) error {
	a.DisconnectSSH()

	keyPath := a.hostStore.ResolveKeyPath(prof.PrivateKeyPath)
	sess, err := sshclient.Connect(sshclient.ConnectOptions{
		Host:           prof.Host,
		Port:           prof.Port,
		Username:       prof.Username,
		AuthType:       prof.AuthType,
		Password:       prof.Password,
		PrivateKeyPath: keyPath,
		Cols:           cols,
		Rows:           rows,
		OnData: func(chunk string) {
			runtime.EventsEmit(a.ctx, "ssh:data", chunk)
		},
		OnExit: func(reason string) {
			a.sshMu.Lock()
			a.sshSess = nil
			a.sshMu.Unlock()
			runtime.EventsEmit(a.ctx, "ssh:disconnected", reason)
		},
	})
	if err != nil {
		return err
	}

	a.sshMu.Lock()
	a.sshSess = sess
	a.sshMu.Unlock()

	runtime.EventsEmit(a.ctx, "ssh:connected", fmt.Sprintf("%s@%s:%d", prof.Username, prof.Host, ternaryInt(prof.Port > 0, prof.Port, 22)))
	return nil
}

func (a *App) SendSSHInput(data string) error {
	a.sshMu.Lock()
	sess := a.sshSess
	a.sshMu.Unlock()
	if sess == nil {
		return errors.New("nicht verbunden")
	}
	return sess.Write([]byte(data))
}

func (a *App) ResizeSSHTerminal(cols int, rows int) {
	a.sshMu.Lock()
	sess := a.sshSess
	a.sshMu.Unlock()
	if sess != nil {
		_ = sess.Resize(cols, rows)
	}
}

func (a *App) DisconnectSSH() {
	a.sshMu.Lock()
	sess := a.sshSess
	a.sshSess = nil
	a.sshMu.Unlock()
	if sess != nil {
		_ = sess.Close()
		if a.ctx != nil {
			runtime.EventsEmit(a.ctx, "ssh:disconnected", "Verbindung getrennt.")
		}
	}
}

func (a *App) RelaunchAsAdmin() error {
	if err := disk.RelaunchAsAdmin(nil); err != nil {
		return err
	}
	runtime.Quit(a.ctx)
	return nil
}

func (a *App) RevealInExplorer(targetPath string) error {
	return revealFileInFileManager(targetPath)
}

// --- Write & Shrink Job Orchestration ---

type WriteJobRequest struct {
	SourceType       string             `json:"sourceType"`
	LocalPath        string             `json:"localPath"`
	CatalogItem      *catalog.OSImage   `json:"catalogItem,omitempty"`
	DriveNumber      int                `json:"driveNumber"`
	VerifyAfterWrite bool               `json:"verifyAfterWrite"`
	ApplyCustom      bool               `json:"applyCustom"`
	Customisation    customize.Settings `json:"customisation"`
}

func (a *App) StartWriteJob(req WriteJobRequest) error {
	a.mu.Lock()
	if a.running {
		a.mu.Unlock()
		return errors.New("es laeuft bereits ein aktiver Vorgang")
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.cancelFunc = cancel
	a.running = true
	a.mu.Unlock()

	go func() {
		startTime := time.Now()
		defer func() {
			a.mu.Lock()
			a.running = false
			a.cancelFunc = nil
			a.mu.Unlock()
		}()

		imgPath := req.LocalPath
		var estUnpacked int64
		catalogInitFmt := ""

		if req.SourceType == "catalog" {
			if req.CatalogItem == nil || req.CatalogItem.URL == "" {
				runtime.EventsEmit(a.ctx, "job:error", "Bitte ein Raspberry-Pi-Image aus dem Katalog auswaehlen.")
				return
			}
			estUnpacked = req.CatalogItem.ExtractSize
			catalogInitFmt = req.CatalogItem.InitFormat

			runtime.EventsEmit(a.ctx, "job:log", "Pruefe / lade offizielles Image: "+req.CatalogItem.Name)
			downloadedPath, err := catalog.EnsureDownloaded(ctx, *req.CatalogItem, func(done, total int64, mbps float64) {
				pct := 1.0
				if total > 0 {
					pct = 1.0 + (float64(done)/float64(total))*34.0
				}
				runtime.EventsEmit(a.ctx, "job:progress", shrink.ProgressEvent{
					Stage:      "download",
					StepNumber: 1,
					TotalSteps: 3,
					Percent:    pct,
					SpeedMBps:  mbps,
					Message:    fmt.Sprintf("Lade %s herunter (%.0f%%)", req.CatalogItem.Name, float64(done)*100/float64(max64(total, 1))),
				})
			})
			if err != nil {
				a.emitErrOrCancel(ctx, err)
				return
			}
			imgPath = downloadedPath
			runtime.EventsEmit(a.ctx, "job:log", "Lokale Cache-Datei bereit: "+imgPath)
		} else if strings.TrimSpace(imgPath) == "" {
			runtime.EventsEmit(a.ctx, "job:error", "Bitte eine Quell-Image-Datei auswaehlen.")
			return
		}

		var postHook disk.PostFlashHook
		if req.ApplyCustom {
			custCfg := req.Customisation
			custCfg.Enabled = true
			_, _ = customize.Save(custCfg)
			postHook = func(rw disk.TargetReadWriter) error {
				appliedFmt, err := customize.ApplyToDiskOrImage(rw, custCfg, catalogInitFmt, func(m string) {
					runtime.EventsEmit(a.ctx, "job:log", m)
				})
				if err == nil {
					runtime.EventsEmit(a.ctx, "job:log", "OS-Customisation erfolgreich geschrieben ("+appliedFmt+").")
				}
				return err
			}
		}

		basePct := 5.0
		writeSpan := 85.0
		if req.SourceType == "catalog" {
			basePct = 35.0
			writeSpan = 55.0
		}
		if req.VerifyAfterWrite {
			writeSpan *= 0.65
		}

		wRes, err := disk.WriteImageToSDCard(ctx, disk.WriteOptions{
			DriveNumber:        req.DriveNumber,
			ImagePath:          imgPath,
			ExpectedUnpackedSz: estUnpacked,
			VerifyAfterWrite:   req.VerifyAfterWrite,
			PostFlash:          postHook,
			OnLog: func(msg string) {
				runtime.EventsEmit(a.ctx, "job:log", msg)
			},
			OnStageProgress: func(stage string, done, total int64, mbps float64) {
				ratio := float64(done) / float64(max64(total, 1))
				if ratio > 1 {
					ratio = 1
				}
				if stage == "write" {
					runtime.EventsEmit(a.ctx, "job:progress", shrink.ProgressEvent{
						Stage:      "write",
						StepNumber: 2,
						TotalSteps: 3,
						Percent:    basePct + ratio*writeSpan,
						SpeedMBps:  mbps,
						Message:    fmt.Sprintf("Schreibe auf SD-Karte PhysicalDrive%d (%.0f%%)", req.DriveNumber, ratio*100),
					})
				} else if stage == "verify" {
					vStartPct := basePct + writeSpan
					vSpan := 97.0 - vStartPct
					runtime.EventsEmit(a.ctx, "job:progress", shrink.ProgressEvent{
						Stage:      "verify",
						StepNumber: 3,
						TotalSteps: 3,
						Percent:    vStartPct + ratio*vSpan,
						SpeedMBps:  mbps,
						Message:    fmt.Sprintf("Verifiziere geschriebene Sektoren (%.0f%%)", ratio*100),
					})
				}
			},
		})
		if err != nil {
			a.emitErrOrCancel(ctx, err)
			return
		}

		elapsedStr := fmt.Sprintf("%ds", int(time.Since(startTime).Round(time.Second).Seconds()))
		runtime.EventsEmit(a.ctx, "job:completed", map[string]interface{}{
			"kind":            "write",
			"title":           fmt.Sprintf("SD-Karte erfolgreich beschrieben (%s)!", elapsedStr),
			"summary":         fmt.Sprintf("%.2f GiB auf PhysicalDrive%d geschrieben%s. SD-Karte kann jetzt sicher entnommen werden.", float64(wRes.BytesWritten)/(1024*1024*1024), wRes.DriveNumber, ternaryStr(wRes.Verified, " & SHA-256 verifiziert", "")),
			"finalOutputPath": "",
		})
	}()

	return nil
}

type GUIJobRequest struct {
	Mode              string             `json:"mode"`
	DriveNumber       int                `json:"driveNumber"`
	SmartRead         bool               `json:"smartRead"`
	InputPath         string             `json:"inputPath"`
	OutputPath        string             `json:"outputPath"`
	InPlace           bool               `json:"inPlace"`
	AutoExpand        bool               `json:"autoExpand"`
	CleanLogsAndCache bool               `json:"cleanLogsAndCache"`
	AnonymizeImage    bool               `json:"anonymizeImage"`
	AdvancedRepair    bool               `json:"advancedRepair"`
	ZeroFreeSpace     bool               `json:"zeroFreeSpace"`
	ApplyCustom       bool               `json:"applyCustom"`
	Customisation     customize.Settings `json:"customisation"`
	Compression       string             `json:"compression"`
	KeepUncompressed  bool               `json:"keepUncompressed"`
}

func (a *App) StartJob(req GUIJobRequest) error {
	a.mu.Lock()
	if a.running {
		a.mu.Unlock()
		return errors.New("es laeuft bereits ein aktiver Vorgang")
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.cancelFunc = cancel
	a.running = true
	a.mu.Unlock()

	go func() {
		defer func() {
			a.mu.Lock()
			a.running = false
			a.cancelFunc = nil
			a.mu.Unlock()
		}()

		inputPath := req.InputPath
		outputPath := req.OutputPath
		inPlace := req.InPlace

		if req.Mode == "sdcard" {
			if outputPath == "" {
				runtime.EventsEmit(a.ctx, "job:error", "Bitte eine Zieldatei fuer das SD-Karten-Backup auswaehlen.")
				return
			}
			rawImg := stripArchiveSuffix(outputPath)
			runtime.EventsEmit(a.ctx, "job:log", fmt.Sprintf("Starte Read-Only Backup von PhysicalDrive%d -> %s", req.DriveNumber, rawImg))
			runtime.EventsEmit(a.ctx, "job:progress", shrink.ProgressEvent{
				Stage:      "sdcard",
				StepNumber: 1,
				TotalSteps: 7,
				Percent:    1,
				Message:    fmt.Sprintf("Lese SD-Karte (PhysicalDrive%d)...", req.DriveNumber),
			})

			_, err := disk.ReadPhysicalDriveToImage(ctx, req.DriveNumber, rawImg, req.SmartRead, func(done, total int64, mbps float64) {
				pct := 1.0 + (float64(done)/float64(max64(total, 1)))*20.0
				runtime.EventsEmit(a.ctx, "job:progress", shrink.ProgressEvent{
					Stage:      "sdcard",
					StepNumber: 1,
					TotalSteps: 7,
					Percent:    pct,
					SpeedMBps:  mbps,
					Message:    fmt.Sprintf("Lese SD-Karte (%.0f%%)", float64(done)*100/float64(max64(total, 1))),
				})
			})
			if err != nil {
				a.emitErrOrCancel(ctx, err)
				return
			}
			inputPath = rawImg
			outputPath = rawImg
			inPlace = true
		}

		var custPtr *customize.Settings
		if req.ApplyCustom {
			c := req.Customisation
			c.Enabled = true
			_, _ = customize.Save(c)
			custPtr = &c
		}

		cfg := shrink.Config{
			InputPath:         inputPath,
			OutputPath:        outputPath,
			InPlace:           inPlace,
			SkipAutoExpand:    !req.AutoExpand,
			CleanLogsAndCache: req.CleanLogsAndCache,
			AnonymizeImage:    req.AnonymizeImage,
			AdvancedRepair:    req.AdvancedRepair,
			ZeroFreeSpace:     req.ZeroFreeSpace,
			Customisation:     custPtr,
			Compression:       compress.Format(req.Compression),
			ParallelCompress:  true,
			KeepUncompressed:  req.KeepUncompressed,
			Verbose:           true,
		}

		res, err := shrink.Run(ctx, cfg, shrink.Callbacks{
			OnProgress: func(ev shrink.ProgressEvent) {
				runtime.EventsEmit(a.ctx, "job:progress", ev)
			},
			OnLog: func(line string) {
				runtime.EventsEmit(a.ctx, "job:log", line)
			},
		})
		if err != nil {
			a.emitErrOrCancel(ctx, err)
			return
		}

		runtime.EventsEmit(a.ctx, "job:completed", map[string]interface{}{
			"kind":              "shrink",
			"title":             fmt.Sprintf("Verkleinert in %s (-%.1f%%)!", res.ElapsedFormatted, res.SavedPercent),
			"summary":           fmt.Sprintf("%.2f GiB -> %.2f GiB (%s)", float64(res.OriginalSizeBytes)/(1024*1024*1024), float64(res.FinalOutputBytes)/(1024*1024*1024), res.FinalOutputPath),
			"finalOutputPath":   res.FinalOutputPath,
			"originalSizeBytes": res.OriginalSizeBytes,
			"finalOutputBytes":  res.FinalOutputBytes,
			"savedPercent":      res.SavedPercent,
		})
	}()

	return nil
}

func (a *App) emitErrOrCancel(ctx context.Context, err error) {
	if errors.Is(ctx.Err(), context.Canceled) {
		runtime.EventsEmit(a.ctx, "job:canceled", "Vorgang durch Benutzer abgebrochen.")
	} else {
		runtime.EventsEmit(a.ctx, "job:error", err.Error())
	}
}

func (a *App) CancelJob() {
	a.mu.Lock()
	cancel := a.cancelFunc
	a.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func stripArchiveSuffix(p string) string {
	lower := strings.ToLower(p)
	for _, ext := range []string{".gz", ".xz", ".zst", ".zstd"} {
		if strings.HasSuffix(lower, ext) {
			return p[:len(p)-len(ext)]
		}
	}
	return p
}

func ternaryStr(cond bool, t, f string) string {
	if cond {
		return t
	}
	return f
}

func ternaryInt(cond bool, t, f int) int {
	if cond {
		return t
	}
	return f
}

func max64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}
