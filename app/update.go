//go:build windows

package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"fyne.io/systray"
	"golang.org/x/sys/windows"
)

const (
	releaseAPI    = "https://api.github.com/repos/Q9Kawaii/battery-tray/releases/latest"
	exeAssetName  = "BatteryTray.exe"
	sumsAssetName = "SHA256SUMS.txt"
	msgTitle      = "BatteryTray"
	maxDownload   = 100 << 20
)

type releaseAsset struct {
	Name string `json:"name"`
	URL  string `json:"browser_download_url"`
}

type release struct {
	Tag    string         `json:"tag_name"`
	Assets []releaseAsset `json:"assets"`
}

var checking atomic.Bool

func currentVersion() string {
	if strings.TrimSpace(version) == "" {
		return "dev"
	}
	return version
}

// parseSemver parses "vMAJOR.MINOR.PATCH" (any suffix after the patch number is ignored).
func parseSemver(s string) ([3]int, bool) {
	var v [3]int
	s = strings.TrimPrefix(strings.TrimSpace(s), "v")
	if s == "" || s[0] < '0' || s[0] > '9' {
		return v, false
	}
	parts := strings.SplitN(s, ".", 3)
	for i, p := range parts {
		end := 0
		for end < len(p) && p[end] >= '0' && p[end] <= '9' {
			end++
		}
		if end == 0 {
			break
		}
		n, err := strconv.Atoi(p[:end])
		if err != nil {
			return v, false
		}
		v[i] = n
	}
	return v, true
}

// isNewer reports whether latest is newer than current. A "dev" or unparseable current is always older.
func isNewer(current, latest string) bool {
	l, ok := parseSemver(latest)
	if !ok {
		return false
	}
	c, ok := parseSemver(current)
	if !ok {
		return true
	}
	for i := 0; i < 3; i++ {
		if l[i] != c[i] {
			return l[i] > c[i]
		}
	}
	return false
}

func httpGet(url string, timeout time.Duration, accept string) (*http.Response, error) {
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	req.Header.Set("User-Agent", "BatteryTray")
	resp, err := (&http.Client{Timeout: timeout}).Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("unexpected HTTP status %d", resp.StatusCode)
	}
	return resp, nil
}

func fetchLatest() (*release, error) {
	resp, err := httpGet(releaseAPI, 15*time.Second, "application/vnd.github+json")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var r release
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&r); err != nil {
		return nil, err
	}
	if r.Tag == "" {
		return nil, fmt.Errorf("release has no tag")
	}
	return &r, nil
}

func download(url string) ([]byte, error) {
	resp, err := httpGet(url, 5*time.Minute, "application/octet-stream")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxDownload+1))
	if err != nil {
		return nil, err
	}
	if len(b) > maxDownload {
		return nil, fmt.Errorf("download exceeds size limit")
	}
	return b, nil
}

func findAsset(r *release, name string) (string, bool) {
	for _, a := range r.Assets {
		if a.Name == name && a.URL != "" {
			return a.URL, true
		}
	}
	return "", false
}

// verifySHA256 checks data against the entry for name in a SHA256SUMS-style listing.
func verifySHA256(data []byte, sums, name string) error {
	sum := sha256.Sum256(data)
	got := hex.EncodeToString(sum[:])
	for _, line := range strings.Split(sums, "\n") {
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		if strings.TrimPrefix(f[len(f)-1], "*") != name {
			continue
		}
		if strings.EqualFold(f[0], got) {
			return nil
		}
		return fmt.Errorf("checksum mismatch for %s", name)
	}
	return fmt.Errorf("no checksum listed for %s", name)
}

func messageBox(text string, flags uint32) int {
	const (
		mbSetForeground = 0x10000
		mbTopmost       = 0x40000
	)
	t, _ := windows.UTF16PtrFromString(text)
	c, _ := windows.UTF16PtrFromString(msgTitle)
	r, _, _ := modUser32.NewProc("MessageBoxW").Call(0, uintptr(unsafe.Pointer(t)), uintptr(unsafe.Pointer(c)),
		uintptr(flags|mbSetForeground|mbTopmost))
	return int(r)
}

const (
	mbOK          = 0x0
	mbYesNo       = 0x4
	mbIconError   = 0x10
	mbIconWarning = 0x30
	mbIconInfo    = 0x40
	idYes         = 6
)

// checkUpdateCLI implements the hidden --check-update flag.
func checkUpdateCLI() {
	attachConsole()
	cur := currentVersion()
	r, err := fetchLatest()
	if err != nil {
		fmt.Printf("current=%s error=%v\n", cur, err)
		return
	}
	fmt.Printf("current=%s latest=%s newer=%t\n", cur, r.Tag, isNewer(cur, r.Tag))
}

// checkForUpdates runs the interactive flow; it ignores calls while one is already running.
func checkForUpdates() {
	if !checking.CompareAndSwap(false, true) {
		return
	}
	defer checking.Store(false)

	cur := currentVersion()
	r, err := fetchLatest()
	if err != nil {
		messageBox("Could not check for updates. Please check your internet connection.", mbOK|mbIconWarning)
		return
	}
	if !isNewer(cur, r.Tag) {
		messageBox(fmt.Sprintf("BatteryTray is up to date (version %s).", cur), mbOK|mbIconInfo)
		return
	}
	prompt := fmt.Sprintf("Version %s is available. You have version %s.\n\nDownload and install it now?", r.Tag, cur)
	if messageBox(prompt, mbYesNo|mbIconInfo) != idYes {
		return
	}
	if err := installUpdate(r); err != nil {
		messageBox("The update could not be installed: "+err.Error(), mbOK|mbIconError)
		return
	}
	systray.Quit()
}

func installUpdate(r *release) error {
	exeURL, ok := findAsset(r, exeAssetName)
	if !ok {
		return fmt.Errorf("the release does not contain %s", exeAssetName)
	}
	sumsURL, ok := findAsset(r, sumsAssetName)
	if !ok {
		return fmt.Errorf("the release does not contain %s", sumsAssetName)
	}
	data, err := download(exeURL)
	if err != nil {
		return fmt.Errorf("download failed (%v)", err)
	}
	sums, err := download(sumsURL)
	if err != nil {
		return fmt.Errorf("checksum download failed (%v)", err)
	}
	if err := verifySHA256(data, string(sums), exeAssetName); err != nil {
		return fmt.Errorf("verification failed (%v)", err)
	}

	exe := exePath()
	if exe == "" {
		return fmt.Errorf("could not determine the application path")
	}
	newPath, oldPath := exe+".new", exe+".old"
	if err := os.WriteFile(newPath, data, 0o755); err != nil {
		os.Remove(newPath)
		return fmt.Errorf("could not write the new file (%v)", err)
	}
	os.Remove(oldPath)
	if err := os.Rename(exe, oldPath); err != nil {
		os.Remove(newPath)
		return fmt.Errorf("could not move the current file (%v)", err)
	}
	if err := os.Rename(newPath, exe); err != nil {
		os.Rename(oldPath, exe)
		os.Remove(newPath)
		return fmt.Errorf("could not place the new file (%v)", err)
	}

	releaseInstanceMutex()
	cmd := exec.Command(exe, "--updated")
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.DETACHED_PROCESS | windows.CREATE_NEW_PROCESS_GROUP}
	if err := cmd.Start(); err != nil {
		os.Remove(exe)
		os.Rename(oldPath, exe)
		singleInstance(false)
		return fmt.Errorf("could not start the new version (%v)", err)
	}
	cmd.Process.Release()
	return nil
}

// removeOldExe deletes the leftover binary from a previous update.
func removeOldExe() {
	p := exePath()
	if p == "" {
		return
	}
	old := p + ".old"
	if _, err := os.Stat(old); err != nil {
		return
	}
	// The previous process may still be exiting, so retry briefly.
	go func() {
		for i := 0; i < 10; i++ {
			if err := os.Remove(old); err == nil || os.IsNotExist(err) {
				return
			}
			time.Sleep(time.Second)
		}
	}()
}
