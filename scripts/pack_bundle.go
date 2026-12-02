//go:build ignore

package main

import (
	"archive/tar"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/klauspost/compress/zstd"
)

func main() {
	platform := "win64"
	if len(os.Args) > 1 && os.Args[1] != "" {
		platform = os.Args[1]
	}

	srcDir := filepath.Join("internal", "tools", "bundle", platform)
	dstFile := filepath.Join("internal", "tools", "bundle", fmt.Sprintf("tools_%s.tar.zst", platform))

	entries, err := os.ReadDir(srcDir)
	if err != nil {
		panic(err)
	}

	out, err := os.Create(dstFile)
	if err != nil {
		panic(err)
	}
	defer out.Close()

	zw, err := zstd.NewWriter(out, zstd.WithEncoderLevel(zstd.SpeedBestCompression))
	if err != nil {
		panic(err)
	}
	tw := tar.NewWriter(zw)

	var totalRaw int64
	count := 0
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		full := filepath.Join(srcDir, e.Name())
		st, err := os.Stat(full)
		if err != nil {
			panic(err)
		}
		hdr := &tar.Header{
			Name: e.Name(),
			Mode: 0o755,
			Size: st.Size(),
		}
		if err := tw.WriteHeader(hdr); err != nil {
			panic(err)
		}
		in, err := os.Open(full)
		if err != nil {
			panic(err)
		}
		n, err := io.Copy(tw, in)
		in.Close()
		if err != nil {
			panic(err)
		}
		totalRaw += n
		count++
	}

	if err := tw.Close(); err != nil {
		panic(err)
	}
	if err := zw.Close(); err != nil {
		panic(err)
	}

	outSt, _ := out.Stat()
	fmt.Printf("Packed %d files (%d KiB raw -> %d KiB zstd) into %s\n",
		count, totalRaw/1024, outSt.Size()/1024, dstFile)
}
