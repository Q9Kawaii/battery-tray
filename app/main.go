//go:build windows

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"time"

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

// instanceMutex holds the single-instance mutex for the process lifetime.
var instanceMutex windows.Handle

// singleInstance returns false when another instance already holds the mutex.
// With wait set it retries for up to 5 seconds (used right after an update).
func singleInstance(wait bool) bool {
	name, _ := syscall.UTF16PtrFromString(`Local\BatteryTray.SingleInstance`)
	deadline := time.Now().Add(5 * time.Second)
	for {
		h, err := windows.CreateMutex(nil, false, name)
		if err == windows.ERROR_ALREADY_EXISTS {
			if h != 0 {
				windows.CloseHandle(h)
			}
			if !wait || time.Now().After(deadline) {
				return false
			}
			time.Sleep(250 * time.Millisecond)
			continue
		}
		instanceMutex = h
		return h != 0
	}
}

func releaseInstanceMutex() {
	if instanceMutex != 0 {
		windows.CloseHandle(instanceMutex)
		instanceMutex = 0
	}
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
		if a == "--check-update" {
			checkUpdateCLI()
			return
		}
		if a == "--version" {
			attachConsole()
			fmt.Println(version)
			return
		}
	}
	updated := false
	for _, a := range os.Args[1:] {
		if a == "--updated" {
			updated = true
		}
	}
	if !singleInstance(updated) {
		return
	}
	removeOldExe()
	runTray()
}
