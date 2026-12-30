package build

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"hash/crc32"
	"io"
	"unicode/utf8"
)

func digest(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func inspectZIP(data []byte) (string, error) {
	if len(data) == 0 || len(data) > 2<<20 {
		return "", errors.New("invalid ZIP size")
	}
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return "", err
	}
	if len(z.File) != 1 || (z.File[0].Name != "index.html" && z.File[0].Name != "artifact.bin") {
		return "", errors.New("unexpected ZIP entries")
	}
	entry := z.File[0]
	if !entry.Mode().IsRegular() || entry.Flags&1 != 0 || entry.UncompressedSize64 == 0 || entry.UncompressedSize64 > 1<<20 {
		return "", errors.New("invalid ZIP entry")
	}
	f, err := entry.Open()
	if err != nil {
		return "", err
	}
	defer f.Close()
	got, err := io.ReadAll(io.LimitReader(f, int64(entry.UncompressedSize64)+1))
	if err != nil {
		return "", err
	}
	if uint64(len(got)) != entry.UncompressedSize64 || crc32.ChecksumIEEE(got) != entry.CRC32 {
		return "", errors.New("ZIP entry checksum or length mismatch")
	}
	if entry.Name == "index.html" && (!utf8.Valid(got) || bytes.IndexByte(got, 0) >= 0) {
		return "", errors.New("index.html verification failed")
	}
	return entry.Name, nil
}
