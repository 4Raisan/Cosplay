//go:build ignore

package main

import (
	"archive/tar"
	"compress/gzip"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

func main() {
	if len(os.Args) < 4 {
		fmt.Fprintln(os.Stderr, "usage: tarhelper.go <out.tar.gz> <prefix> <file1> [file2 ...]")
		os.Exit(1)
	}
	outPath := os.Args[1]
	prefix := strings.TrimRight(os.Args[2], "/")
	inputs := os.Args[3:]

	out, err := os.Create(outPath)
	if err != nil {
		panic(err)
	}
	defer out.Close()

	gw := gzip.NewWriter(out)
	defer gw.Close()

	tw := tar.NewWriter(gw)
	defer tw.Close()

	for _, in := range inputs {
		info, err := os.Stat(in)
		if err != nil {
			panic(err)
		}
		name := filepath.Base(in)
		arcName := name
		if prefix != "" {
			arcName = prefix + "/" + name
		}
		mode := int64(0o644)
		if name == "cosplay" || strings.HasSuffix(name, ".sh") {
			mode = 0o755
		}
		hdr := &tar.Header{
			Name:    arcName,
			Size:    info.Size(),
			Mode:    mode,
			ModTime: info.ModTime(),
		}
		if err := tw.WriteHeader(hdr); err != nil {
			panic(err)
		}
		f, err := os.Open(in)
		if err != nil {
			panic(err)
		}
		if _, err := io.Copy(tw, f); err != nil {
			f.Close()
			panic(err)
		}
		f.Close()
	}
}
