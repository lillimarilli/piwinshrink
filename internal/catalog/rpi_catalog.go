package catalog

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"piwinshrink/internal/compress"
	"piwinshrink/internal/disk"
)

const OfficialRaspberryPiCatalogURL = "https://downloads.raspberrypi.com/os_list_imagingutility_v4.json"

// OSImage represents a downloadable Raspberry Pi operating system image from the official catalog.
type OSImage struct {
	ID                  string   `json:"id"`
	Category            string   `json:"category"`
	Name                string   `json:"name"`
	Description         string   `json:"description"`
	ReleaseDate         string   `json:"releaseDate"`
	URL                 string   `json:"url"`
	Icon                string   `json:"icon,omitempty"`
	InitFormat          string   `json:"initFormat"`
	ExtractSize         int64    `json:"extractSize"`
	ExtractSHA256       string   `json:"extractSha256,omitempty"`
	ImageDownloadSize   int64    `json:"imageDownloadSize"`
	ImageDownloadSHA256 string   `json:"imageDownloadSha256,omitempty"`
	Devices             []string `json:"devices,omitempty"`
	IsCached            bool     `json:"isCached"`
	CachedPath          string   `json:"cachedPath,omitempty"`
}

type rawManifest struct {
	OSList []rawOSNode `json:"os_list"`
}

type rawOSNode struct {
	Name                string      `json:"name"`
	Description         string      `json:"description"`
	URL                 string      `json:"url"`
	Icon                string      `json:"icon"`
	ReleaseDate         string      `json:"release_date"`
	InitFormat          string      `json:"init_format"`
	ExtractSize         int64       `json:"extract_size"`
	ExtractSHA256       string      `json:"extract_sha256"`
	ImageDownloadSize   int64       `json:"image_download_size"`
	ImageDownloadSHA256 string      `json:"image_download_sha256"`
	Devices             []string    `json:"devices"`
	Subitems            []rawOSNode `json:"subitems"`
	SubitemsURL         string      `json:"subitems_url"`
}

// CacheDir returns the local directory where downloaded OS archives are cached.
func CacheDir() string {
	base, err := os.UserCacheDir()
	if err != nil {
		base = os.TempDir()
	}
	return filepath.Join(base, "PiWinShrink", "downloads")
}

// FetchImages downloads and flattens the official Raspberry Pi Imager v4 OS catalog.
func FetchImages(ctx context.Context) ([]OSImage, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, OfficialRaspberryPiCatalogURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "PiWinShrink/2.0 (+Windows)")

	client := &http.Client{Timeout: 20 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("Katalog-Abruf fehlgeschlagen: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("Katalog-Server antwortete mit HTTP %d", resp.StatusCode)
	}

	var root rawManifest
	if err := json.NewDecoder(resp.Body).Decode(&root); err != nil {
		return nil, fmt.Errorf("ungueltiges Katalog-JSON: %w", err)
	}

	cDir := CacheDir()
	var images []OSImage
	var walk func(nodes []rawOSNode, cat string)
	walk = func(nodes []rawOSNode, cat string) {
		for _, n := range nodes {
			if strings.TrimSpace(n.URL) != "" && !strings.HasSuffix(strings.ToLower(n.URL), ".zip") {
				// Exclude EEPROM bootloader utility .zip items that aren't raw OS disk images
				cachedPath := CachedFilePathForURL(cDir, n.URL)
				isCached := false
				if st, err := os.Stat(cachedPath); err == nil && st.Size() > 0 {
					if n.ImageDownloadSize == 0 || st.Size() == n.ImageDownloadSize {
						isCached = true
					}
				}
				category := cat
				if category == "" {
					category = "Empfohlen (Raspberry Pi OS)"
				}
				images = append(images, OSImage{
					ID:                  shortHash(n.URL),
					Category:            category,
					Name:                n.Name,
					Description:         n.Description,
					ReleaseDate:         n.ReleaseDate,
					URL:                 n.URL,
					Icon:                n.Icon,
					InitFormat:          n.InitFormat,
					ExtractSize:         n.ExtractSize,
					ExtractSHA256:       n.ExtractSHA256,
					ImageDownloadSize:   n.ImageDownloadSize,
					ImageDownloadSHA256: n.ImageDownloadSHA256,
					Devices:             n.Devices,
					IsCached:            isCached,
					CachedPath:          cachedPath,
				})
			}
			if len(n.Subitems) > 0 {
				nextCat := n.Name
				if cat != "" {
					nextCat = cat + " / " + n.Name
				}
				walk(n.Subitems, nextCat)
			}
		}
	}

	walk(root.OSList, "")
	return images, nil
}

// CachedFilePathForURL computes a clean deterministic filename inside cacheDir for a download URL.
func CachedFilePathForURL(cacheDir, rawURL string) string {
	u, err := url.Parse(rawURL)
	base := "os-image.img.xz"
	if err == nil && u.Path != "" {
		b := path.Base(u.Path)
		if b != "" && b != "/" && b != "." {
			base = b
		}
	}
	return filepath.Join(cacheDir, shortHash(rawURL)+"-"+base)
}

// EnsureDownloaded downloads an OSImage into the local cache (or reuses an already verified cached copy)
// and verifies its SHA-256 checksum if provided by the catalog.
func EnsureDownloaded(ctx context.Context, item OSImage, cb compress.ProgressFunc) (string, error) {
	if strings.TrimSpace(item.URL) == "" {
		return "", errors.New("keine Download-URL im Katalogeintrag vorhanden")
	}

	cDir := CacheDir()
	if err := os.MkdirAll(cDir, 0o755); err != nil {
		return "", err
	}
	dstPath := CachedFilePathForURL(cDir, item.URL)

	// Check existing cached file first
	if st, err := os.Stat(dstPath); err == nil && st.Size() > 0 {
		if item.ImageDownloadSize == 0 || st.Size() == item.ImageDownloadSize {
			if item.ImageDownloadSHA256 == "" || verifyFileSHA256(dstPath, item.ImageDownloadSHA256) == nil {
				if cb != nil {
					cb(st.Size(), st.Size(), 0)
				}
				return dstPath, nil
			}
		}
	}

	partPath := dstPath + ".part"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, item.URL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "PiWinShrink/2.0 (+Windows)")

	client := &http.Client{Timeout: 0}
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("Image-Download fehlgeschlagen: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("Download-Server antwortete mit HTTP %d", resp.StatusCode)
	}

	total := resp.ContentLength
	if total <= 0 {
		total = item.ImageDownloadSize
	}
	if total > 0 {
		if avail, root, spErr := disk.GetFreeSpaceForPath(cDir); spErr == nil && avail < total+128*1024*1024 {
			return "", fmt.Errorf("nicht genuegend Speicherplatz auf %s fuer den Download (%d MiB benoetigt, %d MiB frei)",
				strings.TrimSuffix(root, `\`), (total+128*1024*1024)/(1024*1024), avail/(1024*1024))
		}
	}

	out, err := os.OpenFile(partPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return "", err
	}
	hasher := sha256.New()
	mw := io.MultiWriter(out, hasher)

	buf := make([]byte, 1024*1024)
	var downloaded int64
	start := time.Now()
	lastEmit := time.Time{}

	for {
		if err := ctx.Err(); err != nil {
			out.Close()
			_ = os.Remove(partPath)
			return "", err
		}
		n, rErr := resp.Body.Read(buf)
		if n > 0 {
			if _, wErr := mw.Write(buf[:n]); wErr != nil {
				out.Close()
				_ = os.Remove(partPath)
				return "", wErr
			}
			downloaded += int64(n)
			now := time.Now()
			if cb != nil && (now.Sub(lastEmit) >= 140*time.Millisecond || rErr == io.EOF) {
				lastEmit = now
				elapsed := now.Sub(start).Seconds()
				var mbps float64
				if elapsed > 0 {
					mbps = (float64(downloaded) / (1024 * 1024)) / elapsed
				}
				cb(downloaded, total, mbps)
			}
		}
		if errors.Is(rErr, io.EOF) {
			break
		}
		if rErr != nil {
			out.Close()
			_ = os.Remove(partPath)
			return "", fmt.Errorf("Download unterbrochen: %w", rErr)
		}
	}

	if err := out.Sync(); err != nil {
		out.Close()
		return "", err
	}
	out.Close()

	if item.ImageDownloadSHA256 != "" {
		gotHex := hex.EncodeToString(hasher.Sum(nil))
		if !strings.EqualFold(gotHex, strings.TrimSpace(item.ImageDownloadSHA256)) {
			_ = os.Remove(partPath)
			return "", fmt.Errorf("Download SHA-256 Pruefsumme stimmt nicht ueberein (erwartet %s, erhalten %s)",
				item.ImageDownloadSHA256[:12], gotHex[:12])
		}
	}

	_ = os.Remove(dstPath)
	if err := os.Rename(partPath, dstPath); err != nil {
		return "", err
	}
	return dstPath, nil
}

func verifyFileSHA256(path, expectedHex string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return err
	}
	got := hex.EncodeToString(h.Sum(nil))
	if !strings.EqualFold(got, strings.TrimSpace(expectedHex)) {
		return errors.New("sha256 mismatch")
	}
	return nil
}

func shortHash(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:6])
}
