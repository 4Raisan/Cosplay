// The Windows setup program. The release script appends a zip and a
// COSPLAYSFX footer. This file extracts that zip and runs install.ps1.
// Windows already includes PowerShell, so the user's PC does not need Go.
package main

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"cosplay/installers/windows/sfxpack"
)

func hasFlag(args []string, names ...string) bool {
	for _, arg := range args {
		for _, name := range names {
			if strings.EqualFold(arg, name) {
				return true
			}
		}
	}
	return false
}

func fail(msg string, silent bool) {
	fmt.Fprintln(os.Stderr, msg)
	if !silent {
		fmt.Fprintln(os.Stdout, "Press Enter to exit...")
		_, _ = bufio.NewReader(os.Stdin).ReadBytes('\n')
	}
	os.Exit(1)
}

func stopRunningCosplay() {
	_ = exec.Command("taskkill", "/F", "/IM", "cosplay.exe").Run()
	for i := 0; i < 50; i++ {
		out, err := exec.Command("tasklist", "/FI", "IMAGENAME eq cosplay.exe", "/NH").Output()
		if err != nil || !strings.Contains(strings.ToLower(string(out)), "cosplay.exe") {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func installDir() string {
	if dest := strings.TrimSpace(os.Getenv("COSPLAY_INSTALL_DIR")); dest != "" {
		return dest
	}
	base := os.Getenv("LOCALAPPDATA")
	if base == "" {
		base = filepath.Join(os.Getenv("USERPROFILE"), "AppData", "Local")
	}
	return filepath.Join(base, "Cosplay")
}

func main() {
	silent := hasFlag(os.Args[1:], "--silent", "-silent")
	noLaunch := hasFlag(os.Args[1:], "--no-launch", "-nolaunch")
	noShortcuts := hasFlag(os.Args[1:], "--no-shortcuts", "-noshortcuts")

	self, err := os.Executable()
	if err != nil {
		fail("Cannot read installer: "+err.Error(), silent)
	}
	data, err := os.ReadFile(self)
	if err != nil {
		fail("Cannot read installer: "+err.Error(), silent)
	}
	payload, err := sfxpack.Payload(data)
	if err != nil {
		fail(err.Error(), silent)
	}

	dest := installDir()
	stopRunningCosplay()
	if err := os.RemoveAll(dest); err != nil {
		fail("Cannot replace "+dest+": "+err.Error(), silent)
	}
	if err := sfxpack.Extract(payload, dest); err != nil {
		fail("Extract failed: "+err.Error(), silent)
	}

	ps := filepath.Join(dest, "install.ps1")
	if _, err := os.Stat(ps); err != nil {
		fail("install.ps1 missing after extraction.", silent)
	}
	args := []string{
		"-NoProfile", "-ExecutionPolicy", "Bypass",
		"-File", ps,
		"-InstallDir", dest,
	}
	if silent {
		args = append(args, "-Silent")
	}
	if noLaunch {
		args = append(args, "-NoLaunch")
	}
	if noShortcuts {
		args = append(args, "-NoShortcuts")
	}
	cmd := exec.Command("powershell.exe", args...)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok {
			os.Exit(exitErr.ExitCode())
		}
		fail("Cannot launch installer script: "+err.Error(), silent)
	}
}
