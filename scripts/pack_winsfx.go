//go:build ignore

package main

import (
	"fmt"
	"os"

	"cosplay/installers/windows/sfxpack"
)

func main() {
	if len(os.Args) != 4 {
		fmt.Fprintln(os.Stderr, "usage: pack_winsfx.go <stub.exe> <payload-dir> <out.exe>")
		os.Exit(2)
	}
	stub, err := os.ReadFile(os.Args[1])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	payload, err := sfxpack.ZipDirectory(os.Args[2])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if err := os.WriteFile(os.Args[3], sfxpack.AppendSFX(stub, payload), 0o755); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
