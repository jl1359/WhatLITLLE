//go:build !windows

// Respaldo multiplataforma para abrir archivos en Linux y macOS.
package ui

import (
	"os/exec"
	"runtime"
)

func PickFileNative(title string) (string, error) {
	if runtime.GOOS == "darwin" {
		out, err := exec.Command("osascript", "-e", `POSIX path of (choose file)`).Output()
		if err != nil {
			return "", nil
		}
		return string(out[:len(out)-1]), nil
	}
	out, err := exec.Command("zenity", "--file-selection", "--title="+title).Output()
	if err != nil {
		return "", nil
	}
	if len(out) > 0 && out[len(out)-1] == '\n' {
		out = out[:len(out)-1]
	}
	return string(out), nil
}

func OpenWithDefaultApp(path string) error {
	if runtime.GOOS == "darwin" {
		return exec.Command("open", path).Start()
	}
	return exec.Command("xdg-open", path).Start()
}
