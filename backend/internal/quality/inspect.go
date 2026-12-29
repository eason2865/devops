package quality

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"fmt"
	"hash/crc32"
	"io"
	"regexp"
	"unicode/utf8"
)

// Keep these byte ceilings in sync with the static site publisher.
const (
	maxArchive = 2 << 20
	maxHTML    = 1 << 20
)

// A structural check for the archived HTML document, not an HTML sanitizer.
var document = regexp.MustCompile(`(?is)^(?:<!doctype\s+html\s*>\s*)?<html(?:\s+[^>]*)?>(.*)</html>$`)

func (r *report) inspect(data []byte) {
	if len(data) == 0 || len(data) > maxArchive {
		return
	}
	r.DigestOK = fmt.Sprintf("sha256:%x", sha256.Sum256(data)) == r.Digest
	reader, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil || len(reader.File) != 1 {
		return
	}
	entry := reader.File[0]
	if entry.Name != "index.html" || !entry.Mode().IsRegular() || entry.Flags&1 != 0 ||
		(entry.Method != zip.Store && entry.Method != zip.Deflate) ||
		entry.UncompressedSize64 == 0 || entry.UncompressedSize64 > maxHTML {
		return
	}
	f, err := entry.Open()
	if err != nil {
		return
	}
	// Read one extra byte so an entry at the cap still reaches ZIP's CRC check.
	html, err := io.ReadAll(io.LimitReader(f, maxHTML+1))
	closeErr := f.Close()
	if err != nil || closeErr != nil || uint64(len(html)) != entry.UncompressedSize64 ||
		crc32.ChecksumIEEE(html) != entry.CRC32 {
		return
	}
	r.ArchiveOK = true
	if !utf8.Valid(html) || bytes.IndexByte(html, 0) >= 0 {
		return
	}
	body := document.FindSubmatch(bytes.TrimSpace(html))
	r.HTMLOK = body != nil && len(bytes.TrimSpace(body[1])) > 0
}
