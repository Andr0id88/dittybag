// Package fetch downloads release assets, checks their sha256 and extracts
// the wanted binary.
package fetch

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"regexp"
	"strings"
	"time"

	"github.com/Andr0id88/dittybag/internal/catalog"
)

// ErrChecksumMismatch means the downloaded file does not match its published sha256.
var ErrChecksumMismatch = errors.New("checksum mismatch")

// maxExtract caps the size of an extracted binary (decompression bombs).
const maxExtract = 1 << 30

// maxSums caps the size of a checksum document.
const maxSums = 4 << 20

var hexRE = regexp.MustCompile(`^[0-9a-fA-F]{64}$`)

func get(ctx context.Context, hc *http.Client, url string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, fmt.Errorf("GET %s: %w", url, err)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		resp.Body.Close()
		return nil, fmt.Errorf("GET %s: HTTP %d", url, resp.StatusCode)
	}
	return resp, nil
}

// Download streams url into a new file in dir and returns its path.
// onProgress, if set, is called with the bytes written so far and the total
// size (-1 when the server sends no Content-Length).
func Download(ctx context.Context, hc *http.Client, url, dir string, onProgress func(done, total int64)) (string, error) {
	resp, err := get(ctx, hc, url)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	f, err := os.CreateTemp(dir, "download-*")
	if err != nil {
		return "", err
	}
	var body io.Reader = resp.Body
	var pr *progressReader
	if onProgress != nil {
		pr = &progressReader{r: resp.Body, total: resp.ContentLength, on: onProgress}
		body = pr
	}
	_, cerr := io.Copy(f, body)
	if e := f.Close(); cerr == nil {
		cerr = e
	}
	if cerr != nil {
		os.Remove(f.Name())
		return "", fmt.Errorf("download %s: %w", url, cerr)
	}
	if pr != nil {
		pr.on(pr.done, pr.total)
	}
	return f.Name(), nil
}

// progressInterval is the least time between two progress reports.
const progressInterval = 100 * time.Millisecond

// progressReader counts bytes read and reports them at most every
// progressInterval; Download makes the final report.
type progressReader struct {
	r     io.Reader
	done  int64
	total int64 // -1 when unknown
	last  time.Time
	on    func(done, total int64)
}

func (p *progressReader) Read(b []byte) (int, error) {
	n, err := p.r.Read(b)
	p.done += int64(n)
	if now := time.Now(); n > 0 && now.Sub(p.last) >= progressInterval {
		p.last = now
		p.on(p.done, p.total)
	}
	return n, err
}

// ExpectedSum fetches the checksum document for r and returns the lowercase
// sha256 hex of the asset.
func ExpectedSum(ctx context.Context, hc *http.Client, r catalog.Rendered) (string, error) {
	resp, err := get(ctx, hc, r.SumURL)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxSums))
	if err != nil {
		return "", fmt.Errorf("read %s: %w", r.SumURL, err)
	}
	text := string(body)
	if !r.SumIsFile {
		f := strings.Fields(text)
		if len(f) == 0 || !hexRE.MatchString(f[0]) {
			return "", fmt.Errorf("%s: no sha256 hash in body", r.SumURL)
		}
		return strings.ToLower(f[0]), nil
	}
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		var sum, name string
		if r.Format == "bsd" {
			// SHA256 (name) = hex
			rest, ok := strings.CutPrefix(line, "SHA256 (")
			if !ok {
				continue
			}
			i := strings.LastIndex(rest, ") = ")
			if i < 0 {
				continue
			}
			name, sum = rest[:i], strings.TrimSpace(rest[i+4:])
		} else {
			f := strings.Fields(line)
			if len(f) < 2 {
				continue
			}
			sum, name = f[0], strings.TrimPrefix(f[1], "*")
		}
		if strings.TrimPrefix(name, "./") != r.AssetName {
			continue
		}
		if !hexRE.MatchString(sum) {
			return "", fmt.Errorf("%s: entry for %s is not a sha256 hash", r.SumURL, r.AssetName)
		}
		return strings.ToLower(sum), nil
	}
	return "", fmt.Errorf("%s: no checksum entry for %s", r.SumURL, r.AssetName)
}

// Verify checks the sha256 of the file at path against wantHex.
func Verify(path, wantHex string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return err
	}
	if got := hex.EncodeToString(h.Sum(nil)); !strings.EqualFold(got, wantHex) {
		return fmt.Errorf("%w: got %s, want %s", ErrChecksumMismatch, got, wantHex)
	}
	return nil
}

func cleanEntry(name string) (string, error) {
	if strings.HasPrefix(name, "/") || strings.HasPrefix(name, "\\") {
		return "", fmt.Errorf("unsafe archive entry %q: absolute path", name)
	}
	for _, p := range strings.Split(strings.ReplaceAll(name, "\\", "/"), "/") {
		if p == ".." {
			return "", fmt.Errorf("unsafe archive entry %q: contains a .. element", name)
		}
	}
	return strings.TrimPrefix(path.Clean(name), "./"), nil
}

// Extract copies the regular file at binPath inside the archive to dest with
// mode 0755. Format "none" copies archivePath itself.
func Extract(archivePath, format, binPath, dest string) error {
	switch format {
	case "none":
		in, err := os.Open(archivePath)
		if err != nil {
			return err
		}
		defer in.Close()
		return writeExec(in, dest)
	case "tar.gz":
		return extractTar(archivePath, binPath, dest)
	case "zip":
		return extractZip(archivePath, binPath, dest)
	}
	return fmt.Errorf("unknown archive format %q", format)
}

func notFound(binPath string, seen []string) error {
	list := seen
	more := ""
	if len(list) > 10 {
		list, more = list[:10], fmt.Sprintf(" (+%d more)", len(seen)-10)
	}
	return fmt.Errorf("%q not found in archive; entries seen: %s%s", binPath, strings.Join(list, ", "), more)
}

func extractTar(archivePath, binPath, dest string) error {
	f, err := os.Open(archivePath)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return fmt.Errorf("open gzip: %w", err)
	}
	defer gz.Close()
	want, err := cleanEntry(binPath)
	if err != nil {
		return err
	}
	tr := tar.NewReader(gz)
	var seen []string
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return notFound(binPath, seen)
		}
		if err != nil {
			return fmt.Errorf("read tar: %w", err)
		}
		name, err := cleanEntry(h.Name)
		if err != nil {
			return err
		}
		seen = append(seen, name)
		if h.Typeflag == tar.TypeReg && name == want {
			return writeExec(tr, dest)
		}
	}
}

func extractZip(archivePath, binPath, dest string) error {
	zr, err := zip.OpenReader(archivePath)
	if err != nil {
		return fmt.Errorf("open zip: %w", err)
	}
	defer zr.Close()
	want, err := cleanEntry(binPath)
	if err != nil {
		return err
	}
	var seen []string
	for _, zf := range zr.File {
		name, err := cleanEntry(zf.Name)
		if err != nil {
			return err
		}
		seen = append(seen, name)
		if !zf.Mode().IsRegular() || name != want {
			continue
		}
		rc, err := zf.Open()
		if err != nil {
			return err
		}
		defer rc.Close()
		return writeExec(rc, dest)
	}
	return notFound(binPath, seen)
}

// writeExec writes r to dest (0755), refusing more than maxExtract bytes.
func writeExec(r io.Reader, dest string) error {
	out, err := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}
	n, err := io.Copy(out, io.LimitReader(r, maxExtract+1))
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err == nil && n > maxExtract {
		err = fmt.Errorf("extracted file exceeds %d bytes", maxExtract)
	}
	if err != nil {
		os.Remove(dest)
		return err
	}
	return os.Chmod(dest, 0o755)
}
