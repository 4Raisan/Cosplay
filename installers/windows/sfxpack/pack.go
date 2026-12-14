// Package sfxpack builds the Windows setup executable: a small stub with a
// zip payload and a COSPLAYSFX footer appended. The stub is the only file a
// Windows user runs. The zip is not shipped on its own.
package sfxpack

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const Magic = "COSPLAYSFX"

// ZipDirectory packs the files in dir (not nested folders) into a zip.
func ZipDirectory(dir string) ([]byte, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			return nil, err
		}
		data, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		if err != nil {
			return nil, err
		}
		hdr, err := zip.FileInfoHeader(info)
		if err != nil {
			return nil, err
		}
		hdr.Name = entry.Name()
		hdr.Method = zip.Deflate
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			return nil, err
		}
		if _, err := w.Write(data); err != nil {
			return nil, err
		}
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// AppendSFX returns stub followed by the zip payload and the footer the
// setup program looks for: magic then a little-endian payload length.
func AppendSFX(stub, payload []byte) []byte {
	out := make([]byte, 0, len(stub)+len(payload)+len(Magic)+8)
	out = append(out, stub...)
	out = append(out, payload...)
	out = append(out, Magic...)
	var n [8]byte
	binary.LittleEndian.PutUint64(n[:], uint64(len(payload)))
	out = append(out, n[:]...)
	return out
}

// Payload returns the zip bytes embedded in a setup executable.
func Payload(data []byte) ([]byte, error) {
	start, length, err := payloadBounds(data)
	if err != nil {
		return nil, err
	}
	return data[start : start+length], nil
}

func payloadBounds(data []byte) (int, int, error) {
	magic := []byte(Magic)
	if len(data) < len(magic)+8 {
		return 0, 0, fmt.Errorf("corrupt installer package (missing payload)")
	}
	n := len(data)
	if string(data[n-len(magic)-8:n-8]) != Magic {
		return 0, 0, fmt.Errorf("corrupt installer package (missing payload)")
	}
	zipLen := int(binary.LittleEndian.Uint64(data[n-8:]))
	if zipLen <= 0 || zipLen > n {
		return 0, 0, fmt.Errorf("corrupt installer package (invalid payload length)")
	}
	start := n - len(magic) - 8 - zipLen
	if start < 0 {
		return 0, 0, fmt.Errorf("corrupt installer package (invalid payload length)")
	}
	return start, zipLen, nil
}

// Extract writes a flat payload zip into dest. Names that leave dest are rejected.
func Extract(payload []byte, dest string) error {
	reader, err := zip.NewReader(bytes.NewReader(payload), int64(len(payload)))
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dest, 0o755); err != nil {
		return err
	}
	destAbs, err := filepath.Abs(dest)
	if err != nil {
		return err
	}
	for _, file := range reader.File {
		name := strings.ReplaceAll(file.Name, "\\", "/")
		name = strings.TrimPrefix(name, "/")
		if name == "" || strings.HasSuffix(name, "/") {
			continue
		}
		if strings.Contains(name, "..") || strings.Contains(name, "/") {
			return fmt.Errorf("payload path %q is not allowed", file.Name)
		}
		target := filepath.Join(destAbs, filepath.Base(name))
		rel, err := filepath.Rel(destAbs, target)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return fmt.Errorf("payload path %q is not allowed", file.Name)
		}
		rc, err := file.Open()
		if err != nil {
			return err
		}
		data, readErr := io.ReadAll(io.LimitReader(rc, 64<<20))
		closeErr := rc.Close()
		if readErr != nil {
			return readErr
		}
		if closeErr != nil {
			return closeErr
		}
		mode := file.Mode().Perm()
		if mode == 0 {
			mode = 0o644
		}
		if err := os.WriteFile(target, data, mode); err != nil {
			return err
		}
	}
	return nil
}
