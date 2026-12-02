package tools

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"

	"github.com/klauspost/compress/zstd"
)

// Manager locates or extracts e2fsprogs + xz binaries across Windows, Linux, and macOS.
type Manager struct {
	mu            sync.Mutex
	ready         bool
	offsetPatched bool
	toolDir       string
	binPaths      map[string]string
}

var (
	defaultMgr   = &Manager{}
	minSizeRe    = regexp.MustCompile(`(?i)minimum size of the filesystem:\s*(\d+)`)
	blockCountRe = regexp.MustCompile(`(?i)^Block count:\s*(\d+)`)
	blockSizeRe  = regexp.MustCompile(`(?i)^Block size:\s*(\d+)`)
)

// Default returns the singleton tool manager.
func Default() *Manager {
	return defaultMgr
}

func canonicalToolKey(name string) string {
	base := filepath.Base(strings.TrimSpace(name))
	return strings.TrimSuffix(strings.ToLower(base), ".exe")
}

func osExeName(key string) string {
	if runtime.GOOS == "windows" {
		return key + ".exe"
	}
	return key
}

// IsOffsetPatched returns true when using our patched e2fsprogs 1.47.2 bundle
// (immune to upstream journal.c re-open and resize/main.c ftruncate ?offset= bugs).
func (m *Manager) IsOffsetPatched() bool {
	_, _ = m.EnsureReady()
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.offsetPatched
}

// ResolveBinary returns the absolute path to a tool ("e2fsck", "resize2fs", "debugfs", "tune2fs", "zerofree", "xz").
func (m *Manager) ResolveBinary(name string) (string, error) {
	if _, err := m.EnsureReady(); err != nil {
		return "", err
	}
	key := canonicalToolKey(name)
	m.mu.Lock()
	p := m.binPaths[key]
	m.mu.Unlock()
	if p == "" {
		return "", fmt.Errorf("Werkzeug %q ist auf diesem System nicht verfuegbar", key)
	}
	return p, nil
}

// EnsureReady prepares embedded binaries (if present) or discovers system/Homebrew e2fsprogs on Linux/macOS.
func (m *Manager) EnsureReady() (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.ready && len(m.binPaths) > 0 {
		return m.toolDir, nil
	}

	// 1. Embedded archive (default on Windows, optional standalone bundle on Linux/macOS)
	if len(embeddedArchive) > 64 {
		sum := sha256.Sum256(embeddedArchive)
		shortHash := hex.EncodeToString(sum[:8])
		baseCache, err := os.UserCacheDir()
		if err != nil {
			baseCache = os.TempDir()
		}
		targetDir := filepath.Join(baseCache, "PiWinShrink", "tools", fmt.Sprintf("e2fsprogs-1.47.2-%s-%s", embeddedPlatformTag, shortHash))
		marker := filepath.Join(targetDir, ".ready")
		if _, err := os.Stat(marker); err != nil || verifyBundledDir(targetDir) != nil {
			if err := extractTarZst(embeddedArchive, targetDir); err != nil {
				return "", fmt.Errorf("Fehler beim Entpacken des eingebetteten Toolkits: %w", err)
			}
			if err := verifyBundledDir(targetDir); err != nil {
				return "", err
			}
			_ = os.WriteFile(marker, []byte(shortHash), 0o644)
		}
		m.populateFromDir(targetDir)
		m.toolDir = targetDir
		m.offsetPatched = true
		m.ready = true
		return targetDir, nil
	}

	// 2. Local development bundle folder check
	devSub := "unix"
	if runtime.GOOS == "windows" {
		devSub = "win64"
	}
	candidates := []string{
		filepath.Join("internal", "tools", "bundle", devSub),
		filepath.Join("..", "tools", "bundle", devSub),
		filepath.Join("..", "..", "internal", "tools", "bundle", devSub),
	}
	if exe, err := os.Executable(); err == nil {
		candidates = append(candidates, filepath.Join(filepath.Dir(exe), "tools"))
	}
	for _, c := range candidates {
		abs, err := filepath.Abs(c)
		if err == nil && verifyBundledDir(abs) == nil {
			m.populateFromDir(abs)
			m.toolDir = abs
			m.offsetPatched = true
			m.ready = true
			return abs, nil
		}
	}

	// 3. On Linux & macOS: Discover installed system / Homebrew e2fsprogs + xz
	if runtime.GOOS != "windows" {
		paths, err := discoverSystemToolsUnix()
		if err != nil {
			return "", err
		}
		m.binPaths = paths
		m.toolDir = filepath.Dir(paths["e2fsck"])
		m.offsetPatched = false
		m.ready = true
		return m.toolDir, nil
	}

	return "", errors.New("e2fsprogs Windows-Binaries nicht gefunden (bitte scripts/build-e2fsprogs.ps1 ausfuehren)")
}

func (m *Manager) populateFromDir(dir string) {
	m.binPaths = make(map[string]string)
	for _, key := range []string{"e2fsck", "resize2fs", "debugfs", "tune2fs", "mke2fs", "zerofree", "xz"} {
		full := filepath.Join(dir, osExeName(key))
		if st, err := os.Stat(full); err == nil && !st.IsDir() {
			m.binPaths[key] = full
		}
	}
}

func verifyBundledDir(dir string) error {
	required := []string{"e2fsck", "resize2fs", "debugfs", "tune2fs"}
	for _, key := range required {
		p := filepath.Join(dir, osExeName(key))
		st, err := os.Stat(p)
		if err != nil || st.Size() == 0 {
			return fmt.Errorf("fehlendes Werkzeug im Bundle: %s", p)
		}
	}
	if runtime.GOOS == "windows" {
		if _, err := os.Stat(filepath.Join(dir, "cygwin1.dll")); err != nil {
			return errors.New("cygwin1.dll fehlt im Windows-Bundle")
		}
	}
	return nil
}

func discoverSystemToolsUnix() (map[string]string, error) {
	extraDirs := []string{
		"/opt/homebrew/opt/e2fsprogs/sbin",
		"/opt/homebrew/opt/e2fsprogs/bin",
		"/opt/homebrew/bin",
		"/usr/local/opt/e2fsprogs/sbin",
		"/usr/local/opt/e2fsprogs/bin",
		"/usr/local/sbin",
		"/usr/local/bin",
		"/usr/sbin",
		"/sbin",
		"/usr/bin",
		"/bin",
	}

	findBin := func(name string) string {
		if p, err := exec.LookPath(name); err == nil {
			return p
		}
		for _, d := range extraDirs {
			cand := filepath.Join(d, name)
			if st, err := os.Stat(cand); err == nil && !st.IsDir() && (st.Mode()&0o111) != 0 {
				return cand
			}
		}
		return ""
	}

	found := make(map[string]string)
	var missing []string
	for _, req := range []string{"e2fsck", "resize2fs", "debugfs", "tune2fs"} {
		p := findBin(req)
		if p == "" {
			missing = append(missing, req)
		} else {
			found[req] = p
		}
	}
	if len(missing) > 0 {
		if runtime.GOOS == "darwin" {
			return nil, fmt.Errorf("fehlende ext4-Werkzeuge (%s) – bitte unter macOS 'brew install e2fsprogs xz' ausfuehren", strings.Join(missing, ", "))
		}
		return nil, fmt.Errorf("fehlende ext4-Werkzeuge (%s) – bitte 'sudo apt install e2fsprogs xz-utils' (bzw. dnf/pacman) installieren", strings.Join(missing, ", "))
	}

	for _, opt := range []string{"mke2fs", "zerofree", "xz"} {
		if p := findBin(opt); p != "" {
			found[opt] = p
		}
	}
	return found, nil
}

func extractTarZst(data []byte, destDir string) error {
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return err
	}
	zr, err := zstd.NewReader(bytes.NewReader(data))
	if err != nil {
		return err
	}
	defer zr.Close()

	tr := tar.NewReader(zr)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		if hdr.Typeflag != tar.TypeReg {
			continue
		}
		cleanName := filepath.Base(hdr.Name)
		outPath := filepath.Join(destDir, cleanName)
		outFile, err := os.OpenFile(outPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
		if err != nil {
			return err
		}
		if _, err := io.Copy(outFile, tr); err != nil {
			outFile.Close()
			return err
		}
		outFile.Close()
	}
	return nil
}

// ToCygwinPath converts Windows paths (C:\...) to /cygdrive/c/... on Windows,
// and returns the clean absolute POSIX path natively on Linux and macOS.
func ToCygwinPath(localPath string) (string, error) {
	abs, err := filepath.Abs(localPath)
	if err != nil {
		return "", err
	}
	if runtime.GOOS != "windows" {
		return abs, nil
	}
	slashed := filepath.ToSlash(abs)
	if len(slashed) >= 2 && slashed[1] == ':' {
		drive := strings.ToLower(slashed[0:1])
		rest := slashed[2:]
		if !strings.HasPrefix(rest, "/") {
			rest = "/" + rest
		}
		return "/cygdrive/" + drive + rest, nil
	}
	return slashed, nil
}

// DeviceSpec formats `<path>?offset=<partStartByte>` for patched libext2fs tools.
func DeviceSpec(imgPath string, partStartByte uint64) (string, error) {
	toolPath, err := ToCygwinPath(imgPath)
	if err != nil {
		return "", err
	}
	if partStartByte == 0 {
		return toolPath, nil
	}
	return fmt.Sprintf("%s?offset=%d", toolPath, partStartByte), nil
}

// PartitionTarget provides a safe device/file specifier for e2fsck/resize2fs/debugfs across all OSes,
// even when Linux or macOS uses unpatched system e2fsprogs!
type PartitionTarget struct {
	Spec     string // Specifier passed to e2fsck / resize2fs / debugfs / tune2fs
	FilePath string // Underlying file or device path (for Pure-Go zerofree fallback)
	Offset   uint64 // Byte offset inside FilePath (0 when attached as block device or slice)
	closeFn  func(shrunkBytes uint64) error
}

func (pt *PartitionTarget) Close(shrunkBytes uint64) error {
	if pt.closeFn != nil {
		fn := pt.closeFn
		pt.closeFn = nil
		return fn(shrunkBytes)
	}
	return nil
}

// OpenPartitionTarget opens a partition inside imgPath safely:
// - Patched embedded bundle (Windows / standalone Unix): direct zero-copy `<path>?offset=<bytes>`
// - macOS with unpatched Homebrew e2fsprogs: zero-copy `hdiutil attach -nomount` (`/dev/diskXsN`, no root needed!)
// - Linux as root with unpatched distro e2fsprogs: zero-copy `losetup -f --show -o <offset>` (`/dev/loopX`)
// - Non-root fallback with unpatched e2fsprogs: safe temporary partition slice (`offset=0`)
func (m *Manager) OpenPartitionTarget(ctx context.Context, imgPath string, partNum int, partStartByte, partSizeBytes uint64) (*PartitionTarget, error) {
	if m.IsOffsetPatched() {
		spec, err := DeviceSpec(imgPath, partStartByte)
		if err != nil {
			return nil, err
		}
		return &PartitionTarget{
			Spec:     spec,
			FilePath: imgPath,
			Offset:   partStartByte,
		}, nil
	}

	// macOS non-root zero-copy raw disk attach via hdiutil
	if runtime.GOOS == "darwin" {
		out, err := exec.CommandContext(ctx, "hdiutil", "attach", "-imagekey", "diskimage-class=CRawDiskImage", "-nomount", imgPath).Output()
		if err == nil {
			baseDisk := parseFirstHdiutilDisk(string(out))
			partDev := fmt.Sprintf("%ss%d", baseDisk, partNum)
			if baseDisk != "" {
				if _, sErr := os.Stat(partDev); sErr == nil {
					return &PartitionTarget{
						Spec:     partDev,
						FilePath: partDev,
						Offset:   0,
						closeFn: func(_ uint64) error {
							return exec.Command("hdiutil", "detach", baseDisk).Run()
						},
					}, nil
				}
				_ = exec.Command("hdiutil", "detach", baseDisk).Run()
			}
		}
	}

	// Linux root zero-copy loopback device
	if runtime.GOOS == "linux" && os.Geteuid() == 0 {
		out, err := exec.CommandContext(ctx, "losetup", "-f", "--show", "-o", strconv.FormatUint(partStartByte, 10), imgPath).Output()
		if err == nil {
			loopDev := strings.TrimSpace(string(out))
			if loopDev != "" {
				return &PartitionTarget{
					Spec:     loopDev,
					FilePath: loopDev,
					Offset:   0,
					closeFn: func(_ uint64) error {
						return exec.Command("losetup", "-d", loopDev).Run()
					},
				}, nil
			}
		}
	}

	// Universal non-root safe slice fallback (offset=0 avoids all upstream ?offset= bugs!)
	slicePath := imgPath + ".pws_partslice"
	inF, err := os.Open(imgPath)
	if err != nil {
		return nil, err
	}
	outF, err := os.OpenFile(slicePath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		inF.Close()
		return nil, err
	}
	sr := io.NewSectionReader(inF, int64(partStartByte), int64(partSizeBytes))
	buf := make([]byte, 8*1024*1024)
	if _, err := io.CopyBuffer(outF, sr, buf); err != nil {
		outF.Close()
		inF.Close()
		_ = os.Remove(slicePath)
		return nil, err
	}
	_ = outF.Sync()
	outF.Close()
	inF.Close()

	return &PartitionTarget{
		Spec:     slicePath,
		FilePath: slicePath,
		Offset:   0,
		closeFn: func(shrunkBytes uint64) error {
			defer os.Remove(slicePath)
			sf, err := os.Open(slicePath)
			if err != nil {
				return err
			}
			defer sf.Close()
			st, err := sf.Stat()
			if err != nil {
				return err
			}
			copyLen := st.Size()
			if shrunkBytes > 0 && int64(shrunkBytes) < copyLen {
				copyLen = int64(shrunkBytes)
			}
			dstF, err := os.OpenFile(imgPath, os.O_WRONLY, 0)
			if err != nil {
				return err
			}
			defer dstF.Close()
			if _, err := dstF.Seek(int64(partStartByte), io.SeekStart); err != nil {
				return err
			}
			if _, err := io.CopyBuffer(dstF, io.LimitReader(sf, copyLen), make([]byte, 8*1024*1024)); err != nil {
				return err
			}
			return dstF.Sync()
		},
	}, nil
}

func parseFirstHdiutilDisk(out string) string {
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Fields(line)
		if len(fields) > 0 && strings.HasPrefix(fields[0], "/dev/disk") && !strings.Contains(fields[0][9:], "s") {
			return fields[0]
		}
	}
	return ""
}

type RunResult struct {
	Output   string
	ExitCode int
}

// Run executes an e2fsprogs/xz binary cleanly across Windows, Linux, and macOS.
func (m *Manager) Run(ctx context.Context, binName string, args []string, stdin io.Reader, onLine func(string)) (*RunResult, error) {
	exePath, err := m.ResolveBinary(binName)
	if err != nil {
		return nil, err
	}

	cmd := exec.CommandContext(ctx, exePath, args...)
	if m.toolDir != "" {
		cmd.Dir = m.toolDir
	}
	configureHiddenProcess(cmd)

	env := os.Environ()
	env = append(env,
		"LC_ALL=C",
		"LANG=C",
		"LANGUAGE=C",
		"CYGWIN=nodosfilewarning",
	)
	if m.toolDir != "" {
		mke2Conf := filepath.Join(m.toolDir, "mke2fs.conf")
		if _, err := os.Stat(mke2Conf); err == nil {
			env = append(env, "MKE2FS_CONFIG="+mke2Conf)
		}
		env = append(env, "PATH="+m.toolDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	}
	cmd.Env = env
	if stdin != nil {
		cmd.Stdin = stdin
	}

	var combined bytes.Buffer
	pr, pw := io.Pipe()
	cmd.Stdout = pw
	cmd.Stderr = pw

	if err := cmd.Start(); err != nil {
		pw.Close()
		pr.Close()
		return nil, fmt.Errorf("Start von %s fehlgeschlagen: %w", binName, err)
	}

	doneScan := make(chan struct{})
	go func() {
		defer close(doneScan)
		buf := make([]byte, 4096)
		var lineBuf strings.Builder
		for {
			n, rErr := pr.Read(buf)
			if n > 0 {
				chunk := buf[:n]
				combined.Write(chunk)
				if onLine != nil {
					for _, b := range chunk {
						if b == '\n' || b == '\r' {
							s := strings.TrimSpace(lineBuf.String())
							lineBuf.Reset()
							if s != "" {
								onLine(s)
							}
						} else {
							lineBuf.WriteByte(b)
						}
					}
				}
			}
			if rErr != nil {
				if onLine != nil && lineBuf.Len() > 0 {
					s := strings.TrimSpace(lineBuf.String())
					if s != "" {
						onLine(s)
					}
				}
				break
			}
		}
	}()

	waitErr := cmd.Wait()
	pw.Close()
	<-doneScan
	pr.Close()

	exitCode := 0
	if waitErr != nil {
		var exitErr *exec.ExitError
		if errors.As(waitErr, &exitErr) {
			exitCode = exitErr.ExitCode()
		} else {
			return &RunResult{Output: combined.String(), ExitCode: -1}, waitErr
		}
	}

	return &RunResult{
		Output:   combined.String(),
		ExitCode: exitCode,
	}, nil
}

func ParseResize2fsMinBlocks(output string) (uint64, error) {
	m := minSizeRe.FindStringSubmatch(output)
	if len(m) < 2 {
		return 0, fmt.Errorf("konnte minimale Blockanzahl aus resize2fs -P nicht lesen: %s", strings.TrimSpace(output))
	}
	return strconv.ParseUint(m[1], 10, 64)
}

func ParseTune2fsGeometry(output string) (blocks uint64, blockSize uint64, err error) {
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		if m := blockCountRe.FindStringSubmatch(line); len(m) == 2 {
			blocks, _ = strconv.ParseUint(m[1], 10, 64)
		} else if m := blockSizeRe.FindStringSubmatch(line); len(m) == 2 {
			blockSize, _ = strconv.ParseUint(m[1], 10, 64)
		}
	}
	if blocks == 0 || blockSize == 0 {
		return 0, 0, fmt.Errorf("ungueltige tune2fs Ausgabe (Blocks=%d, BlockSize=%d)", blocks, blockSize)
	}
	return blocks, blockSize, nil
}
