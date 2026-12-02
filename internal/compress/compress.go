package compress

import (
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/klauspost/compress/zstd"
	"github.com/klauspost/pgzip"

	"piwinshrink/internal/tools"
)

// Format identifies a supported compression algorithm.
type Format string

const (
	FormatNone Format = ""
	FormatGzip Format = "gzip" // .gz
	FormatXZ   Format = "xz"   // .xz
	FormatZstd Format = "zstd" // .zst
)

// Extension returns the file suffix (including dot) for a compression format.
func (f Format) Extension() string {
	switch f {
	case FormatGzip:
		return ".gz"
	case FormatXZ:
		return ".xz"
	case FormatZstd:
		return ".zst"
	default:
		return ""
	}
}

// ProgressFunc receives bytes processed out of totalBytes and current throughput in MB/s.
type ProgressFunc func(processedBytes, totalBytes int64, mbPerSec float64)

type progressReader struct {
	r         io.Reader
	total     int64
	read      int64
	startTime time.Time
	lastEmit  time.Time
	cb        ProgressFunc
	ctx       context.Context
}

func (p *progressReader) Read(buf []byte) (int, error) {
	if err := p.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := p.r.Read(buf)
	if n > 0 {
		p.read += int64(n)
		now := time.Now()
		if p.cb != nil && (now.Sub(p.lastEmit) >= 120*time.Millisecond || err == io.EOF) {
			p.lastEmit = now
			elapsed := now.Sub(p.startTime).Seconds()
			var mbps float64
			if elapsed > 0 {
				mbps = (float64(p.read) / (1024 * 1024)) / elapsed
			}
			p.cb(p.read, p.total, mbps)
		}
	}
	return n, err
}

// CopyFileWithProgress copies srcPath to dstPath using an 8 MiB buffer and emits live progress.
func CopyFileWithProgress(ctx context.Context, srcPath, dstPath string, cb ProgressFunc) error {
	in, err := os.Open(srcPath)
	if err != nil {
		return err
	}
	defer in.Close()

	st, err := in.Stat()
	if err != nil {
		return err
	}

	if err := os.MkdirAll(filepath.Dir(dstPath), 0o755); err != nil {
		return err
	}
	out, err := os.OpenFile(dstPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	defer func() {
		out.Close()
		if ctx.Err() != nil {
			_ = os.Remove(dstPath)
		}
	}()

	now := time.Now()
	pr := &progressReader{
		r:         in,
		total:     st.Size(),
		startTime: now,
		cb:        cb,
		ctx:       ctx,
	}
	buf := make([]byte, 8*1024*1024)
	if _, err := io.CopyBuffer(out, pr, buf); err != nil {
		return err
	}
	if cb != nil {
		elapsed := time.Since(now).Seconds()
		var mbps float64
		if elapsed > 0 {
			mbps = (float64(st.Size()) / (1024 * 1024)) / elapsed
		}
		cb(st.Size(), st.Size(), mbps)
	}
	return out.Sync()
}

// DecompressFile unpacks a .img.gz, .img.xz, or .img.zst file into rawDstPath.
func DecompressFile(ctx context.Context, srcPath, rawDstPath string, format string, mgr *tools.Manager, cb ProgressFunc) error {
	in, err := os.Open(srcPath)
	if err != nil {
		return err
	}
	defer in.Close()

	st, err := in.Stat()
	if err != nil {
		return err
	}

	if err := os.MkdirAll(filepath.Dir(rawDstPath), 0o755); err != nil {
		return err
	}
	out, err := os.OpenFile(rawDstPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	defer out.Close()

	now := time.Now()
	pr := &progressReader{
		r:         in,
		total:     st.Size(),
		startTime: now,
		cb:        cb,
		ctx:       ctx,
	}
	buf := make([]byte, 4*1024*1024)

	switch strings.ToLower(format) {
	case "gzip", "gz":
		gr, err := pgzip.NewReader(pr)
		if err != nil {
			stdGr, err2 := gzip.NewReader(pr)
			if err2 != nil {
				return err
			}
			defer stdGr.Close()
			_, err = io.CopyBuffer(out, stdGr, buf)
			return err
		}
		defer gr.Close()
		_, err = io.CopyBuffer(out, gr, buf)
		return err

	case "zstd", "zst":
		zr, err := zstd.NewReader(pr)
		if err != nil {
			return err
		}
		defer zr.Close()
		_, err = io.CopyBuffer(out, zr, buf)
		return err

	case "xz":
		xzExe, err := mgr.ResolveBinary("xz")
		if err != nil {
			return err
		}
		cmd := exec.CommandContext(ctx, xzExe, "-d", "-T0", "-c")
		cmd.Dir = filepath.Dir(xzExe)
		configureHiddenCmd(cmd)
		cmd.Stdin = pr
		cmd.Stdout = out
		var errBuf strings.Builder
		cmd.Stderr = &errBuf
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("xz Entpacken fehlgeschlagen: %w (%s)", err, strings.TrimSpace(errBuf.String()))
		}
		return out.Sync()

	default:
		return fmt.Errorf("nicht unterstuetztes Archivformat: %s", format)
	}
}

// CompressFile compresses srcImgPath into dstArchivePath using multi-core compression if parallel=true.
func CompressFile(ctx context.Context, srcImgPath, dstArchivePath string, format Format, parallel bool, level int, mgr *tools.Manager, cb ProgressFunc) error {
	if format == FormatNone {
		return nil
	}

	in, err := os.Open(srcImgPath)
	if err != nil {
		return err
	}
	defer in.Close()

	st, err := in.Stat()
	if err != nil {
		return err
	}

	out, err := os.OpenFile(dstArchivePath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	success := false
	defer func() {
		out.Close()
		if !success {
			_ = os.Remove(dstArchivePath)
		}
	}()

	now := time.Now()
	pr := &progressReader{
		r:         in,
		total:     st.Size(),
		startTime: now,
		cb:        cb,
		ctx:       ctx,
	}
	buf := make([]byte, 4*1024*1024)
	threads := 1
	if parallel {
		threads = runtime.NumCPU()
		if threads < 1 {
			threads = 1
		}
	}

	switch format {
	case FormatGzip:
		if level <= 0 || level > 9 {
			level = 6
		}
		gw, err := pgzip.NewWriterLevel(out, level)
		if err != nil {
			return err
		}
		_ = gw.SetConcurrency(1024*1024, threads)
		if _, err := io.CopyBuffer(gw, pr, buf); err != nil {
			_ = gw.Close()
			return err
		}
		if err := gw.Close(); err != nil {
			return err
		}

	case FormatZstd:
		encLevel := zstd.SpeedDefault
		if level >= 7 {
			encLevel = zstd.SpeedBetterCompression
		}
		zw, err := zstd.NewWriter(out,
			zstd.WithEncoderConcurrency(threads),
			zstd.WithEncoderLevel(encLevel),
		)
		if err != nil {
			return err
		}
		if _, err := io.CopyBuffer(zw, pr, buf); err != nil {
			_ = zw.Close()
			return err
		}
		if err := zw.Close(); err != nil {
			return err
		}

	case FormatXZ:
		xzExe, err := mgr.ResolveBinary("xz")
		if err != nil {
			return errors.New("xz im Toolkit oder System-PATH nicht gefunden")
		}
		args := []string{"-c"}
		if parallel {
			args = append(args, "-T0")
		} else {
			args = append(args, "-T1")
		}
		if level >= 1 && level <= 9 {
			args = append(args, fmt.Sprintf("-%d", level))
		} else {
			args = append(args, "-6")
		}
		cmd := exec.CommandContext(ctx, xzExe, args...)
		cmd.Dir = filepath.Dir(xzExe)
		configureHiddenCmd(cmd)
		cmd.Stdin = pr
		cmd.Stdout = out
		var errBuf strings.Builder
		cmd.Stderr = &errBuf
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("xz Komprimierung fehlgeschlagen: %w (%s)", err, strings.TrimSpace(errBuf.String()))
		}

	default:
		return fmt.Errorf("unbekanntes Kompressionsformat: %s", format)
	}

	if err := out.Sync(); err != nil {
		return err
	}
	if cb != nil {
		elapsed := time.Since(now).Seconds()
		var mbps float64
		if elapsed > 0 {
			mbps = (float64(st.Size()) / (1024 * 1024)) / elapsed
		}
		cb(st.Size(), st.Size(), mbps)
	}
	success = true
	return nil
}
