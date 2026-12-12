//go:build windows

package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unsafe"

	"fyne.io/systray"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const (
	runKeyPath      = `Software\Microsoft\Windows\CurrentVersion\Run`
	runValueName    = "BatteryTray"
	refreshInterval = 300 * time.Second
	lowThreshold    = 20
	maxDeviceItems  = 8
)

// ---- settings ----

type settings struct {
	Initialized bool `json:"initialized"`
}

func settingsPath() string {
	return filepath.Join(os.Getenv("APPDATA"), "BatteryTray", "settings.json")
}

// firstRunSetup enables start with Windows when no settings file exists yet.
func firstRunSetup() {
	p := settingsPath()
	if _, err := os.Stat(p); err == nil {
		return
	}
	setAutostart(true)
	if os.MkdirAll(filepath.Dir(p), 0o755) == nil {
		if b, err := json.Marshal(settings{Initialized: true}); err == nil {
			os.WriteFile(p, b, 0o644)
		}
	}
}

// ---- autostart ----

func autostartEnabled() bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, runKeyPath, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	v, _, err := k.GetStringValue(runValueName)
	return err == nil && strings.EqualFold(strings.Trim(v, `"`), exePath())
}

func setAutostart(on bool) {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, runKeyPath, registry.SET_VALUE)
	if err != nil {
		return
	}
	defer k.Close()
	if on {
		k.SetStringValue(runValueName, `"`+exePath()+`"`)
	} else {
		k.DeleteValue(runValueName)
	}
}

// ---- balloon notification on the systray-owned icon ----

type notifyIconData struct {
	Size                       uint32
	Wnd                        windows.Handle
	ID, Flags, CallbackMessage uint32
	Icon                       windows.Handle
	Tip                        [128]uint16
	State, StateMask           uint32
	Info                       [256]uint16
	Timeout, Version           uint32
	InfoTitle                  [64]uint16
	InfoFlags                  uint32
	GuidItem                   windows.GUID
	BalloonIcon                windows.Handle
}

var (
	modUser32         = windows.NewLazySystemDLL("user32.dll")
	modShell32        = windows.NewLazySystemDLL("shell32.dll")
	pFindWindowW      = modUser32.NewProc("FindWindowW")
	pShellNotifyIconW = modShell32.NewProc("Shell_NotifyIconW")
)

func copyU16(dst []uint16, s string) {
	u, err := windows.UTF16FromString(s)
	if err != nil {
		return
	}
	if len(u) > len(dst) {
		u = u[:len(dst)]
		u[len(u)-1] = 0
	}
	copy(dst, u)
}

func notify(title, msg string) {
	cls, _ := windows.UTF16PtrFromString("SystrayClass")
	hwnd, _, _ := pFindWindowW.Call(uintptr(unsafe.Pointer(cls)), 0)
	if hwnd == 0 {
		return
	}
	const (
		nifInfo     = 0x10
		niifWarning = 0x2
		nimModify   = 0x1
	)
	nid := notifyIconData{ID: 100, Flags: nifInfo, InfoFlags: niifWarning, Wnd: windows.Handle(hwnd)}
	nid.Size = uint32(unsafe.Sizeof(nid))
	copyU16(nid.InfoTitle[:], title)
	copyU16(nid.Info[:], msg)
	pShellNotifyIconW.Call(nimModify, uintptr(unsafe.Pointer(&nid)))
}

// ---- tray ----

type trayState struct {
	items    [maxDeviceItems]*systray.MenuItem
	noneItem *systray.MenuItem
	low      map[string]bool // devices currently at or below the threshold
	lastIcon int
}

func tooltipFor(devs []Device) string {
	if len(devs) == 0 {
		return "BatteryTray: no devices"
	}
	var sb strings.Builder
	for i, d := range devs {
		line := fmt.Sprintf("%s: %d%%", d.Name, d.Percent)
		if i > 0 {
			line = "\n" + line
		}
		if len([]rune(sb.String()+line)) > 127 {
			break
		}
		sb.WriteString(line)
	}
	if sb.Len() == 0 {
		r := []rune(fmt.Sprintf("%s: %d%%", devs[0].Name, devs[0].Percent))
		if len(r) > 127 {
			r = r[:127]
		}
		return string(r)
	}
	return sb.String()
}

func (t *trayState) apply(devs []Device) {
	lowest := -1
	for _, d := range devs {
		if lowest < 0 || d.Percent < lowest {
			lowest = d.Percent
		}
	}
	if lowest != t.lastIcon {
		systray.SetIcon(buildIcon(lowest))
		t.lastIcon = lowest
	}
	systray.SetTooltip(tooltipFor(devs))

	for i, it := range t.items {
		if i < len(devs) {
			it.SetTitle(fmt.Sprintf("%s  %d%%", devs[i].Name, devs[i].Percent))
			it.Show()
		} else {
			it.Hide()
		}
	}
	if len(devs) == 0 {
		t.noneItem.Show()
	} else {
		t.noneItem.Hide()
	}

	// Low battery: notify once per crossing of the threshold.
	now := map[string]bool{}
	for _, d := range devs {
		if d.Percent <= lowThreshold {
			now[d.Name] = true
			if !t.low[d.Name] {
				notify("Low battery", fmt.Sprintf("%s is at %d%%", d.Name, d.Percent))
			}
		}
	}
	t.low = now
}

func runTray() {
	firstRunSetup()
	systray.Run(onReady, func() {})
}

func onReady() {
	t := &trayState{low: map[string]bool{}, lastIcon: -2}
	systray.SetTitle("BatteryTray")
	systray.SetIcon(buildIcon(-1))
	systray.SetTooltip("BatteryTray")

	for i := range t.items {
		t.items[i] = systray.AddMenuItem("", "")
		t.items[i].Disable()
		t.items[i].Hide()
	}
	t.noneItem = systray.AddMenuItem("No devices found", "")
	t.noneItem.Disable()
	systray.AddSeparator()
	refresh := systray.AddMenuItem("Refresh now", "")
	checkUpd := systray.AddMenuItem("Check for updates", "")
	auto := systray.AddMenuItemCheckbox("Start with Windows", "", autostartEnabled())
	systray.AddSeparator()
	verItem := systray.AddMenuItem("Version "+strings.TrimPrefix(currentVersion(), "v"), "")
	verItem.Disable()
	quit := systray.AddMenuItem("Quit", "")

	// Scanning happens on a worker so the UI thread never blocks on Bluetooth calls.
	results := make(chan []Device, 1)
	trigger := make(chan struct{}, 1)
	go func() {
		for range trigger {
			select {
			case results <- Scan():
			default:
			}
		}
	}()
	request := func() {
		select {
		case trigger <- struct{}{}:
		default:
		}
	}

	go func() {
		ticker := time.NewTicker(refreshInterval)
		defer ticker.Stop()
		request()
		for {
			select {
			case devs := <-results:
				t.apply(devs)
			case <-ticker.C:
				request()
			case <-refresh.ClickedCh:
				request()
			case <-checkUpd.ClickedCh:
				go checkForUpdates()
			case <-auto.ClickedCh:
				if auto.Checked() {
					setAutostart(false)
					auto.Uncheck()
				} else {
					setAutostart(true)
					auto.Check()
				}
			case <-quit.ClickedCh:
				close(trigger)
				systray.Quit()
				return
			}
		}
	}()
}
