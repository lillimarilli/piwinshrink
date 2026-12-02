//go:build ignore

package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"reflect"

	"github.com/akavel/rsrc/binutil"
	"github.com/akavel/rsrc/coff"
	"github.com/akavel/rsrc/ico"
)

type grpIconDir struct {
	ico.ICONDIR
	Entries []grpIconDirEntry
}

type grpIconDirEntry struct {
	ico.IconDirEntryCommon
	ID uint16
}

func main() {
	if len(os.Args) < 4 {
		panic("usage: go run gen_syso.go <manifest.xml> <icon.ico> <out.syso>")
	}
	manifestPath := os.Args[1]
	icoPath := os.Args[2]
	outPath := os.Args[3]

	out := coff.NewRSRC()
	if err := out.Arch("amd64"); err != nil {
		panic(err)
	}

	// 1. RT_MANIFEST at ID 1 (CREATEPROCESS_MANIFEST_RESOURCE_ID)
	mf, err := binutil.SizedOpen(manifestPath)
	if err != nil {
		panic(err)
	}
	defer mf.Close()
	out.AddResource(coff.RT_MANIFEST, 1, mf)

	// 2. RT_ICON frames (IDs 10..14) + RT_GROUP_ICON at BOTH ID 1 (Explorer) and ID 3 (Wails AppIconID=3)!
	icof, err := os.Open(icoPath)
	if err != nil {
		panic(err)
	}
	defer icof.Close()

	icons, err := ico.DecodeHeaders(icof)
	if err != nil {
		panic(err)
	}

	group := grpIconDir{
		ICONDIR: ico.ICONDIR{
			Reserved: 0,
			Type:     1,
			Count:    uint16(len(icons)),
		},
	}
	nextIconFrameID := uint16(10)
	for _, ic := range icons {
		frameID := nextIconFrameID
		nextIconFrameID++
		r := io.NewSectionReader(icof, int64(ic.ImageOffset), int64(ic.BytesInRes))
		out.AddResource(coff.RT_ICON, frameID, r)
		group.Entries = append(group.Entries, grpIconDirEntry{
			IconDirEntryCommon: ic.IconDirEntryCommon,
			ID:                 frameID,
		})
	}

	var grpBuf bytes.Buffer
	_ = binary.Write(&grpBuf, binary.LittleEndian, group.ICONDIR)
	for _, ent := range group.Entries {
		_ = binary.Write(&grpBuf, binary.LittleEndian, ent)
	}
	grpBytes := grpBuf.Bytes()

	out.AddResource(coff.RT_GROUP_ICON, 1, io.NewSectionReader(bytes.NewReader(grpBytes), 0, int64(len(grpBytes))))
	out.AddResource(coff.RT_GROUP_ICON, 3, io.NewSectionReader(bytes.NewReader(grpBytes), 0, int64(len(grpBytes))))

	out.Freeze()

	outFile, err := os.Create(outPath)
	if err != nil {
		panic(err)
	}
	defer outFile.Close()

	w := binutil.Writer{W: outFile}
	binutil.Walk(out, func(v reflect.Value, path string) error {
		if binutil.Plain(v.Kind()) {
			w.WriteLE(v.Interface())
			return nil
		}
		if vv, ok := v.Interface().(binutil.SizedReader); ok {
			w.WriteFromSized(vv)
			return binutil.WALK_SKIP
		}
		return nil
	})
	if w.Err != nil {
		panic(w.Err)
	}
	fmt.Printf("Generated %s (RT_MANIFEST=1, RT_GROUP_ICON=1 & 3 with %d frames)\n", outPath, len(icons))
}
