package main

import (
	"fmt"
	"os"
	"os/exec"
	"syscall"
	"unsafe"
)

func hide(c *exec.Cmd) {
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000} // CREATE_NO_WINDOW
}

func detach(c *exec.Cmd) {
	c.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x00000008 | 0x00000200} // DETACHED | NEW_PROCESS_GROUP
}

// attachConsole lets the windowless build still print when started from a terminal.
func attachConsole() {
	if _, err := os.Stdout.Stat(); err == nil {
		return // already redirected to a file or pipe
	}
	if r, _, _ := syscall.NewLazyDLL("kernel32.dll").NewProc("AttachConsole").Call(^uintptr(0)); r != 0 {
		if f, err := os.OpenFile("CONOUT$", os.O_WRONLY, 0); err == nil {
			os.Stdout, os.Stderr = f, f
		}
	}
}

// refreshIcons tells Explorer to redraw shortcut icons.
func refreshIcons() {
	syscall.NewLazyDLL("shell32.dll").NewProc("SHChangeNotify").Call(0x08000000, 0, 0, 0)
}

// alert reports an error: in the terminal when there is one, otherwise in a message box.
func alert(msg string) {
	if _, err := os.Stderr.Stat(); err == nil {
		fmt.Fprintln(os.Stderr, "hostflip: "+msg)
		return
	}
	t, _ := syscall.UTF16PtrFromString(msg)
	c, _ := syscall.UTF16PtrFromString(name)
	syscall.NewLazyDLL("user32.dll").NewProc("MessageBoxW").Call(0, uintptr(unsafe.Pointer(t)), uintptr(unsafe.Pointer(c)), 0x10)
}

// removeDir deletes a folder a few seconds from now, after this program (which lives in it) has exited.
func removeDir(dir string) {
	c := exec.Command("cmd")
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000,
		CmdLine: `cmd /c "ping -n 4 127.0.0.1 >nul & rmdir /s /q "` + dir + `""`}
	c.Start()
}
