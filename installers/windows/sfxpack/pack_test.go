package sfxpack

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestAppendSFXRoundTrip(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "hello.txt"), []byte("hi"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "cosplay.exe"), []byte("MZ-fake"), 0o755); err != nil {
		t.Fatal(err)
	}
	payload, err := ZipDirectory(dir)
	if err != nil {
		t.Fatal(err)
	}
	packed := AppendSFX([]byte("STUB"), payload)
	got, err := Payload(packed)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatal("payload bytes changed")
	}
	out := t.TempDir()
	if err := Extract(got, out); err != nil {
		t.Fatal(err)
	}
	text, err := os.ReadFile(filepath.Join(out, "hello.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if string(text) != "hi" {
		t.Fatalf("hello.txt = %q", text)
	}
	exe, err := os.ReadFile(filepath.Join(out, "cosplay.exe"))
	if err != nil {
		t.Fatal(err)
	}
	if string(exe) != "MZ-fake" {
		t.Fatalf("cosplay.exe = %q", exe)
	}

	if _, err := Payload([]byte("nope")); err == nil {
		t.Fatal("short file should be rejected")
	}
	bad := AppendSFX([]byte("STUB"), payload)
	bad[len(bad)-1] ^= 0xff
	if _, err := Payload(bad); err == nil {
		t.Fatal("tampered length should be rejected")
	}
}
