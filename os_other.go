//go:build !windows

package main

import (
	"fmt"
	"os"
	"os/exec"
	"syscall"
)

func hide(c *exec.Cmd) {}

func detach(c *exec.Cmd) { c.SysProcAttr = &syscall.SysProcAttr{Setsid: true} }

func attachConsole() {}

func refreshIcons() {}

func alert(msg string) {
	fmt.Fprintln(os.Stderr, msg)
	if goos == "darwin" {
		exec.Command("osascript", "-e", fmt.Sprintf("display alert %q message %q", name, msg)).Run()
	} else if _, err := exec.LookPath("zenity"); err == nil && os.Getenv("DISPLAY")+os.Getenv("WAYLAND_DISPLAY") != "" {
		exec.Command("zenity", "--error", "--title", name, "--text", msg).Run()
	}
}

func removeDir(dir string) { os.RemoveAll(dir) }
