//go:build ignore

package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"

	"golang.org/x/image/draw"
)

func main() {
	if len(os.Args) < 3 {
		panic("usage: go run gen_icon.go <source.jpg> <output.ico>")
	}
	srcPath := os.Args[1]
	outIcoPath := os.Args[2]

	f, err := os.Open(srcPath)
	if err != nil {
		panic(err)
	}
	srcImg, err := jpeg.Decode(f)
	f.Close()
	if err != nil {
		panic(err)
	}

	// Make near-white outer background transparent for clean Windows taskbar/explorer icon rendering
	b := srcImg.Bounds()
	rgbaSrc := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			r, g, bl, _ := srcImg.At(x, y).RGBA()
			r8, g8, b8 := uint8(r>>8), uint8(g>>8), uint8(bl>>8)
			if r8 > 246 && g8 > 246 && b8 > 246 {
				rgbaSrc.SetNRGBA(x-b.Min.X, y-b.Min.Y, color.NRGBA{0, 0, 0, 0})
			} else {
				rgbaSrc.SetNRGBA(x-b.Min.X, y-b.Min.Y, color.NRGBA{r8, g8, b8, 255})
			}
		}
	}

	// Tight crop around non-transparent content with 4% padding so icon fills 16x16..256x256 crisply
	minX, minY, maxX, maxY := rgbaSrc.Bounds().Max.X, rgbaSrc.Bounds().Max.Y, 0, 0
	for y := 0; y < rgbaSrc.Bounds().Dy(); y++ {
		for x := 0; x < rgbaSrc.Bounds().Dx(); x++ {
			if rgbaSrc.NRGBAAt(x, y).A > 0 {
				if x < minX {
					minX = x
				}
				if y < minY {
					minY = y
				}
				if x > maxX {
					maxX = x
				}
				if y > maxY {
					maxY = y
				}
			}
		}
	}
	side := maxX - minX
	if maxY-minY > side {
		side = maxY - minY
	}
	pad := side / 18
	cx := (minX + maxX) / 2
	cy := (minY + maxY) / 2
	half := side/2 + pad
	cropped := image.NewNRGBA(image.Rect(0, 0, half*2, half*2))
	draw.Copy(cropped, image.Point{0, 0}, rgbaSrc, image.Rect(cx-half, cy-half, cx+half, cy+half), draw.Src, nil)

	sizes := []int{256, 64, 48, 32, 16}
	pngPayloads := make([][]byte, len(sizes))

	for i, sz := range sizes {
		dst := image.NewNRGBA(image.Rect(0, 0, sz, sz))
		draw.CatmullRom.Scale(dst, dst.Bounds(), cropped, cropped.Bounds(), draw.Over, nil)
		var buf bytes.Buffer
		if err := png.Encode(&buf, dst); err != nil {
			panic(err)
		}
		pngPayloads[i] = buf.Bytes()
		if sz == 256 {
			_ = os.MkdirAll(filepath.Dir(outIcoPath), 0o755)
			_ = os.WriteFile(filepath.Join(filepath.Dir(outIcoPath), "appicon.png"), pngPayloads[i], 0o644)
		}
	}

	// Build Windows .ICO container (ICONDIR + ICONDIRENTRY[] + PNG frames)
	var ico bytes.Buffer
	_ = binary.Write(&ico, binary.LittleEndian, uint16(0))            // Reserved
	_ = binary.Write(&ico, binary.LittleEndian, uint16(1))            // Type 1 = ICO
	_ = binary.Write(&ico, binary.LittleEndian, uint16(len(sizes)))   // Count

	dataOffset := uint32(6 + len(sizes)*16)
	for i, sz := range sizes {
		wByte := uint8(sz)
		if sz == 256 {
			wByte = 0
		}
		ico.WriteByte(wByte) // Width
		ico.WriteByte(wByte) // Height
		ico.WriteByte(0)     // ColorCount
		ico.WriteByte(0)     // Reserved
		_ = binary.Write(&ico, binary.LittleEndian, uint16(1))                    // Planes
		_ = binary.Write(&ico, binary.LittleEndian, uint16(32))                   // BitCount
		_ = binary.Write(&ico, binary.LittleEndian, uint32(len(pngPayloads[i]))) // BytesInRes
		_ = binary.Write(&ico, binary.LittleEndian, dataOffset)                   // ImageOffset
		dataOffset += uint32(len(pngPayloads[i]))
	}
	for _, p := range pngPayloads {
		ico.Write(p)
	}

	if err := os.MkdirAll(filepath.Dir(outIcoPath), 0o755); err != nil {
		panic(err)
	}
	if err := os.WriteFile(outIcoPath, ico.Bytes(), 0o644); err != nil {
		panic(err)
	}
	fmt.Printf("Generated %s (%d bytes, %d resolutions)\n", outIcoPath, ico.Len(), len(sizes))
}
