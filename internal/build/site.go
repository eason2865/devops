package build

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"html/template"
	"io"
)

// The entire local sample repository is this single trusted index.html.tmpl.
// No request value can supply template content, a file path or a command.
const (
	sourceRef   = "sample-site@main"
	templateRef = "static-site@1"
	source      = `<!doctype html><html lang="zh"><meta charset="utf-8"><title>{{.}}</title><main><h1>{{.}}</h1></main></html>`
)

func digest(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func render() ([]byte, error) {
	t, err := template.New("index").Parse(source)
	if err != nil {
		return nil, err
	}
	var html, archive bytes.Buffer
	if err := t.Execute(&html, "示例站点"); err != nil {
		return nil, err
	}
	z := zip.NewWriter(&archive)
	f, err := z.Create("index.html")
	if err != nil {
		return nil, err
	}
	if _, err = f.Write(html.Bytes()); err != nil {
		return nil, err
	}
	if err = z.Close(); err != nil {
		return nil, err
	}
	data := archive.Bytes()
	if err := verify(data, html.Bytes()); err != nil {
		return nil, err
	}
	return data, nil
}

func verify(data, expected []byte) error {
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return err
	}
	if len(z.File) != 1 || z.File[0].Name != "index.html" {
		return errors.New("unexpected ZIP entries")
	}
	f, err := z.File[0].Open()
	if err != nil {
		return err
	}
	defer f.Close()
	got, err := io.ReadAll(io.LimitReader(f, int64(len(expected))+1))
	if err != nil {
		return err
	}
	if !bytes.Equal(got, expected) {
		return errors.New("index.html verification failed")
	}
	return nil
}
