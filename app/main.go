//go:build windows

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"

	"golang.org/x/sys/windows"
)

var version = "dev"

func attachConsole() {
	k := windows.NewLazySystemDLL("kernel32.dll")
	const attachParent = ^uintptr(0) // ATTACH_PARENT_PROCESS (-1)
	if r, _, _ := k.NewProc("AttachConsole").Call(attachParent); r == 0 {
		return
	}
	for _, s := range []struct {
		id uint32
		f  **os.File
	}{{windows.STD_OUTPUT_HANDLE, &os.Stdout}, {windows.STD_ERROR_HANDLE, &os.Stderr}} {
		if h, err := windows.GetStdHandle(s.id); err == nil && h != 0 && h != windows.InvalidHandle {
			*s.f = os.NewFile(uintptr(h), "std")
		}
	}
}

func listDevices() {
	attachConsole()
	fmt.Println()
	devs := Scan()
	if len(devs) == 0 {
		fmt.Println("No Bluetooth devices with battery information found.")
		return
	}
	for _, d := range devs {
		fmt.Printf("%s: %d%%\n", d.Name, d.Percent)
	}
}

// singleInstance returns false when another instance already holds the mutex.
func singleInstance() bool {
	name, _ := syscall.UTF16PtrFromString(`Local\BatteryTray.SingleInstance`)
	h, err := windows.CreateMutex(nil, false, name)
	if err == windows.ERROR_ALREADY_EXISTS {
		if h != 0 {
			windows.CloseHandle(h)
		}
		return false
	}
	return h != 0 // handle intentionally kept for the process lifetime
}

func exePath() string {
	p, err := os.Executable()
	if err != nil {
		return ""
	}
	if a, err := filepath.Abs(p); err == nil {
		return a
	}
	return p
}

func main() {
	for _, a := range os.Args[1:] {
		if a == "--debug" {
			hidDebug = true
		}
	}
	for _, a := range os.Args[1:] {
		if a == "--list" || a == "-list" {
			listDevices()
			return
		}
		if a == "--version" {
			attachConsole()
			fmt.Println(version)
			return
		}
	}
	if !singleInstance() {
		return
	}
	runTray()
}
