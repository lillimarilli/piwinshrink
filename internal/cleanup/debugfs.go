package cleanup

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"piwinshrink/internal/tools"
)

const pishrinkMarker = "## PiShrink https://github.com/Drewsif/PiShrink ##"

// RcLocalAutoExpandScript mirrors PiShrink's proven first-boot expansion script
// while also supporting NVMe/USB/SD root block devices cleanly.
const RcLocalAutoExpandScript = `#!/bin/bash
## PiShrink https://github.com/Drewsif/PiShrink ##
do_expand_rootfs() {
  ROOT_PART=$(mount | sed -n 's|^/dev/\(.*\) on / .*|\1|p')
  PART_NUM=${ROOT_PART#mmcblk0p}
  DISK_DEV="/dev/mmcblk0"
  if [ "$PART_NUM" = "$ROOT_PART" ]; then
    PART_NUM=$(echo "$ROOT_PART" | sed -n 's|^.*[^0-9]\([0-9]\+\)$|\1|p')
    DISK_DEV="/dev/$(echo "$ROOT_PART" | sed 's|p\?[0-9]\+$||')"
  fi
  [ "$PART_NUM" ] || return 1
  PART_START=$(parted "$DISK_DEV" -ms unit s p | grep "^${PART_NUM}" | cut -f 2 -d: | sed 's/[^0-9]//g')
  [ "$PART_START" ] || return 1
  fdisk "$DISK_DEV" <<EOF
p
d
$PART_NUM
n
p
$PART_NUM
$PART_START

p
w
EOF

cat <<EOF > /etc/rc.local &&
#!/bin/sh
echo "Expanding /dev/$ROOT_PART"
resize2fs /dev/$ROOT_PART
rm -f /etc/rc.local; cp -fp /etc/rc.local.bak /etc/rc.local && /etc/rc.local
EOF
chmod +x /etc/rc.local
reboot
exit
}

raspi_config_expand() {
  /usr/bin/env raspi-config --expand-rootfs
  if [[ $? != 0 ]]; then
    return 1
  else
    rm -f /etc/rc.local
    if [[ -f /etc/rc.local.bak ]]; then
      cp -fp /etc/rc.local.bak /etc/rc.local && /etc/rc.local
    fi
    reboot
    exit
  fi
}

raspi_config_expand
sleep 2
do_expand_rootfs
if [[ -f /etc/rc.local.bak ]]; then
  cp -fp /etc/rc.local.bak /etc/rc.local
  /etc/rc.local
fi
exit 0
`

// Options configures optional userspace cleanup inside the ext4 root partition.
type Options struct {
	CleanLogsAndCache bool // Clear /var/cache/apt/archives/*.deb, rotated /var/log/*, /tmp/*, /var/tmp/*
	AnonymizeImage    bool // Clear .bash_history and SSH host keys (only if regeneration hook exists)
}

// Ext4Editor performs zero-mount inspection and modification of an ext4 filesystem via debugfs.
type Ext4Editor struct {
	Mgr           *tools.Manager
	ImagePath     string
	PartStartByte uint64
	ExplicitSpec  string // Optional pre-opened PartitionTarget.Spec (e.g. /dev/diskXs2 or /dev/loopX on macOS/Linux)
}

func (e *Ext4Editor) spec() (string, error) {
	if e.ExplicitSpec != "" {
		return e.ExplicitSpec, nil
	}
	return tools.DeviceSpec(e.ImagePath, e.PartStartByte)
}

// FileExists checks whether a given absolute path exists inside the ext4 partition.
func (e *Ext4Editor) FileExists(ctx context.Context, extPath string) bool {
	spec, err := e.spec()
	if err != nil {
		return false
	}
	res, err := e.Mgr.Run(ctx, "debugfs.exe", []string{"-R", fmt.Sprintf("stat %s", quoteDebugfs(extPath)), spec}, nil, nil)
	if err != nil || res.ExitCode != 0 {
		return false
	}
	return strings.Contains(res.Output, "Inode:") && !strings.Contains(res.Output, "File not found")
}

// ReadFile reads a small text file from inside the ext4 partition via `debugfs dump`.
func (e *Ext4Editor) ReadFile(ctx context.Context, extPath string) ([]byte, error) {
	spec, err := e.spec()
	if err != nil {
		return nil, err
	}
	tmpOut, err := os.CreateTemp("", "piwinshrink-dump-*")
	if err != nil {
		return nil, err
	}
	tmpName := tmpOut.Name()
	tmpOut.Close()
	defer os.Remove(tmpName)

	cygTmp, err := tools.ToCygwinPath(tmpName)
	if err != nil {
		return nil, err
	}

	cmdStr := fmt.Sprintf("dump %s %s", quoteDebugfs(extPath), quoteDebugfs(cygTmp))
	res, err := e.Mgr.Run(ctx, "debugfs.exe", []string{"-R", cmdStr, spec}, nil, nil)
	if err != nil {
		return nil, err
	}
	if strings.Contains(res.Output, "File not found") {
		return nil, os.ErrNotExist
	}
	return os.ReadFile(tmpName)
}

// WriteExecutableFile writes data to extPath inside ext4 (replacing if present) and sets mode 0100755.
func (e *Ext4Editor) WriteExecutableFile(ctx context.Context, extPath string, content []byte) error {
	spec, err := e.spec()
	if err != nil {
		return err
	}
	tmpIn, err := os.CreateTemp("", "piwinshrink-write-*")
	if err != nil {
		return err
	}
	tmpName := tmpIn.Name()
	if _, err := tmpIn.Write(content); err != nil {
		tmpIn.Close()
		os.Remove(tmpName)
		return err
	}
	tmpIn.Close()
	defer os.Remove(tmpName)

	cygTmp, err := tools.ToCygwinPath(tmpName)
	if err != nil {
		return err
	}

	var script bytes.Buffer
	fmt.Fprintf(&script, "rm %s\n", quoteDebugfs(extPath))
	fmt.Fprintf(&script, "write %s %s\n", quoteDebugfs(cygTmp), quoteDebugfs(extPath))
	fmt.Fprintf(&script, "set_inode_field %s mode 0100755\n", quoteDebugfs(extPath))
	fmt.Fprintf(&script, "set_inode_field %s uid 0\n", quoteDebugfs(extPath))
	fmt.Fprintf(&script, "set_inode_field %s gid 0\n", quoteDebugfs(extPath))

	res, err := e.Mgr.Run(ctx, "debugfs.exe", []string{"-w", spec}, &script, nil)
	if err != nil {
		return err
	}
	if res.ExitCode != 0 {
		return fmt.Errorf("debugfs Schreibfehler (%d): %s", res.ExitCode, res.Output)
	}
	return nil
}

// InjectRcLocalAutoExpand backs up any existing /etc/rc.local to /etc/rc.local.bak and writes PiShrink's auto-expand hook.
func (e *Ext4Editor) InjectRcLocalAutoExpand(ctx context.Context) error {
	if !e.FileExists(ctx, "/etc") {
		return fmt.Errorf("/etc Verzeichnis auf Root-Partition nicht gefunden")
	}

	if existing, err := e.ReadFile(ctx, "/etc/rc.local"); err == nil {
		if strings.Contains(string(existing), pishrinkMarker) {
			return nil // Already injected
		}
		if err := e.WriteExecutableFile(ctx, "/etc/rc.local.bak", existing); err != nil {
			return fmt.Errorf("Backup von /etc/rc.local fehlgeschlagen: %w", err)
		}
	}

	cleanScript := strings.ReplaceAll(RcLocalAutoExpandScript, "\r\n", "\n")
	return e.WriteExecutableFile(ctx, "/etc/rc.local", []byte(cleanScript))
}

// RunPreparation executes userspace cleanup (-p) inside the ext4 filesystem without mounting.
func (e *Ext4Editor) RunPreparation(ctx context.Context, opts Options, logFn func(string)) (int, error) {
	spec, err := e.spec()
	if err != nil {
		return 0, err
	}

	var filesToRemove []string

	if opts.CleanLogsAndCache {
		// 1. APT downloaded .deb packages
		aptFiles := e.listRegularFiles(ctx, "/var/cache/apt/archives")
		for _, f := range aptFiles {
			if strings.HasSuffix(f, ".deb") {
				filesToRemove = append(filesToRemove, "/var/cache/apt/archives/"+f)
			}
		}
		for _, cacheFile := range []string{"/var/cache/apt/pkgcache.bin", "/var/cache/apt/srcpkgcache.bin"} {
			if e.FileExists(ctx, cacheFile) {
				filesToRemove = append(filesToRemove, cacheFile)
			}
		}

		// 2. Rotated/compressed logs in /var/log
		logFiles := e.listRegularFiles(ctx, "/var/log")
		for _, f := range logFiles {
			if strings.HasSuffix(f, ".gz") || strings.HasSuffix(f, ".xz") || strings.HasSuffix(f, ".1") ||
				strings.HasSuffix(f, ".old") || strings.HasPrefix(f, "syslog.") || strings.HasPrefix(f, "messages.") {
				filesToRemove = append(filesToRemove, "/var/log/"+f)
			}
		}

		// 3. Top-level regular files in /tmp and /var/tmp
		for _, dir := range []string{"/tmp", "/var/tmp"} {
			for _, f := range e.listRegularFiles(ctx, dir) {
				filesToRemove = append(filesToRemove, filepath.ToSlash(dir+"/"+f))
			}
		}
	}

	if opts.AnonymizeImage {
		if e.FileExists(ctx, "/root/.bash_history") {
			filesToRemove = append(filesToRemove, "/root/.bash_history")
		}
		for _, userDir := range e.listSubdirs(ctx, "/home") {
			hist := "/home/" + userDir + "/.bash_history"
			if e.FileExists(ctx, hist) {
				filesToRemove = append(filesToRemove, hist)
			}
		}
		// Only remove SSH host keys if Raspberry Pi OS regenerate_ssh_host_keys service exists
		if e.FileExists(ctx, "/lib/systemd/system/regenerate_ssh_host_keys.service") ||
			e.FileExists(ctx, "/usr/lib/systemd/system/regenerate_ssh_host_keys.service") {
			for _, f := range e.listRegularFiles(ctx, "/etc/ssh") {
				if strings.HasPrefix(f, "ssh_host_") {
					filesToRemove = append(filesToRemove, "/etc/ssh/"+f)
				}
			}
		}
	}

	if len(filesToRemove) == 0 {
		return 0, nil
	}

	var script bytes.Buffer
	for _, p := range filesToRemove {
		fmt.Fprintf(&script, "rm %s\n", quoteDebugfs(p))
	}

	if logFn != nil {
		logFn(fmt.Sprintf("Bereinige %d temporaere/Cache-Dateien im ext4-Dateisystem...", len(filesToRemove)))
	}
	res, err := e.Mgr.Run(ctx, "debugfs.exe", []string{"-w", spec}, &script, nil)
	if err != nil {
		return 0, err
	}
	_ = res
	return len(filesToRemove), nil
}

// listRegularFiles parses `debugfs -R "ls -p <dir>"` where entries look like:
// `/inode/mode/uid/gid/name/size/`
func (e *Ext4Editor) listRegularFiles(ctx context.Context, dir string) []string {
	return e.listEntriesByModePrefix(ctx, dir, "010") // S_IFREG = 0100xxx in octal
}

func (e *Ext4Editor) listSubdirs(ctx context.Context, dir string) []string {
	return e.listEntriesByModePrefix(ctx, dir, "04") // S_IFDIR = 0040xxx / 040xxx in octal
}

func (e *Ext4Editor) listEntriesByModePrefix(ctx context.Context, dir, octalPrefix string) []string {
	spec, err := e.spec()
	if err != nil {
		return nil
	}
	res, err := e.Mgr.Run(ctx, "debugfs.exe", []string{"-R", fmt.Sprintf("ls -p %s", quoteDebugfs(dir)), spec}, nil, nil)
	if err != nil || res.ExitCode != 0 {
		return nil
	}
	var out []string
	for _, line := range strings.Split(res.Output, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "/") {
			continue
		}
		parts := strings.Split(line, "/")
		// parts: ["", inode, mode, uid, gid, name, size, ""]
		if len(parts) < 7 {
			continue
		}
		mode := strings.TrimLeft(parts[2], "0")
		name := parts[5]
		if name == "" || name == "." || name == ".." {
			continue
		}
		trimmedPref := strings.TrimLeft(octalPrefix, "0")
		if strings.HasPrefix(mode, trimmedPref) {
			out = append(out, name)
		}
	}
	return out
}

func quoteDebugfs(p string) string {
	return `"` + strings.ReplaceAll(p, `"`, `\"`) + `"`
}
