//go:build windows

package main

import (
	"fmt"
	"os"
	"regexp"
	"strconv"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	modHID = windows.NewLazySystemDLL("hid.dll")

	pHidDGetPreparsedData  = modHID.NewProc("HidD_GetPreparsedData")
	pHidDFreePreparsedData = modHID.NewProc("HidD_FreePreparsedData")
	pHidPGetCaps           = modHID.NewProc("HidP_GetCaps")
	pHidDSetOutputReport   = modHID.NewProc("HidD_SetOutputReport")
	pHidDSetFeature        = modHID.NewProc("HidD_SetFeature")
)

// hidDebug enables a verbose dump of candidate collections and raw reports (stderr).
var hidDebug bool

func dbg(format string, a ...interface{}) {
	if hidDebug {
		fmt.Fprintf(os.Stderr, "[hid] "+format+"\n", a...)
	}
}

var guidHID = windows.GUID{Data1: 0x4D1E55B2, Data2: 0xF16F, Data3: 0x11CF,
	Data4: [8]byte{0x88, 0xCB, 0x00, 0x11, 0x11, 0x00, 0x00, 0x30}}

// hidpCaps mirrors HIDP_CAPS (64 bytes).
type hidpCaps struct {
	Usage                     uint16
	UsagePage                 uint16
	InputReportByteLength     uint16
	OutputReportByteLength    uint16
	FeatureReportByteLength   uint16
	Reserved                  [17]uint16
	NumberLinkCollectionNodes uint16
	NumberInputButtonCaps     uint16
	NumberInputValueCaps      uint16
	NumberInputDataIndices    uint16
	NumberOutputButtonCaps    uint16
	NumberOutputValueCaps     uint16
	NumberOutputDataIndices   uint16
	NumberFeatureButtonCaps   uint16
	NumberFeatureValueCaps    uint16
	NumberFeatureDataIndices  uint16
}

// hidDeviceDef describes a vendor battery protocol for a family of USB dongles.
type hidDeviceDef struct {
	VID, PID  uint16
	Name      string
	MatchColl func(c hidpCaps) bool
	Request   func(reportLen int) []byte
	// Parse returns the battery percentage when buf is the expected response.
	Parse func(buf []byte) (int, bool)
	// Attempts is the number of request/response rounds to try.
	Attempts int
}

func vendorColl(c hidpCaps) bool { return c.UsagePage >= 0xFF00 }

func pulsefireDef(pid uint16, name string) hidDeviceDef {
	return hidDeviceDef{
		VID: 0x03F0, PID: pid, Name: name,
		MatchColl: func(c hidpCaps) bool { return c.UsagePage == 0xFF00 && c.Usage == 0x0001 },
		Request: func(n int) []byte {
			if n < 64 {
				n = 64
			}
			b := make([]byte, n)
			b[0], b[1] = 0x50, 0x02
			return b
		},
		Parse: func(b []byte) (int, bool) {
			if len(b) > 2 && b[0] == 0x51 && b[1] == 0x02 && b[2] <= 100 {
				return int(b[2]), true
			}
			return 0, false
		},
		Attempts: 3,
	}
}

func cloudDef(pid uint16, name string) hidDeviceDef {
	return hidDeviceDef{
		VID: 0x03F0, PID: pid, Name: name,
		MatchColl: vendorColl,
		Request: func(n int) []byte {
			if n < 20 {
				n = 20
			}
			b := make([]byte, n)
			b[0], b[1], b[2], b[3] = 0x06, 0xFF, 0xBB, 0x02
			return b
		},
		Parse: func(b []byte) (int, bool) {
			if len(b) > 7 && b[0] == 0x06 && b[1] == 0xFF && b[2] == 0xBB && b[3] == 0x02 && b[7] <= 100 {
				return int(b[7]), true
			}
			return 0, false
		},
		Attempts: 2,
	}
}

var hidDefs = []hidDeviceDef{
	pulsefireDef(0x0F98, "HyperX Pulsefire Haste 2 Wireless"),
	pulsefireDef(0x0D97, "HyperX Pulsefire Haste 2 Wireless"),
	pulsefireDef(0x0AB5, "HyperX Pulsefire Haste 2 Core Wireless"),
	cloudDef(0x0D93, "HyperX Cloud Stinger 2 Wireless"),
	cloudDef(0x1718, "HyperX Cloud II Wireless"),
	cloudDef(0x018B, "HyperX Cloud II Wireless"),
	cloudDef(0x0696, "HyperX Cloud II Wireless"),
}

var reVIDPID = regexp.MustCompile(`(?i)vid_([0-9a-f]{4})&pid_([0-9a-f]{4})`)

func parseVIDPID(path string) (uint16, uint16, bool) {
	m := reVIDPID.FindStringSubmatch(path)
	if m == nil {
		return 0, 0, false
	}
	v, e1 := strconv.ParseUint(m[1], 16, 16)
	p, e2 := strconv.ParseUint(m[2], 16, 16)
	if e1 != nil || e2 != nil {
		return 0, 0, false
	}
	return uint16(v), uint16(p), true
}

// hidPaths enumerates present HID device interface paths.
func hidPaths() []string {
	guid := guidHID
	h, ok := getClassDevs(&guid, digcfPresent|digcfDeviceInterface)
	if !ok {
		return nil
	}
	defer destroyList(h)

	detailCb := uint32(8)
	if unsafe.Sizeof(uintptr(0)) == 4 {
		detailCb = 6
	}
	var out []string
	for i := uint32(0); ; i++ {
		ifd := devInterfaceData{Size: uint32(unsafe.Sizeof(devInterfaceData{}))}
		r, _, _ := pSetupDiEnumDeviceInterfaces.Call(h, 0, uintptr(unsafe.Pointer(&guid)), uintptr(i),
			uintptr(unsafe.Pointer(&ifd)))
		if r == 0 {
			break
		}
		var need uint32
		pSetupDiGetDeviceInterfaceDtl.Call(h, uintptr(unsafe.Pointer(&ifd)), 0, 0, uintptr(unsafe.Pointer(&need)), 0)
		if need < 8 || need > 4096 {
			continue
		}
		raw := make([]byte, need)
		*(*uint32)(unsafe.Pointer(&raw[0])) = detailCb
		r, _, _ = pSetupDiGetDeviceInterfaceDtl.Call(h, uintptr(unsafe.Pointer(&ifd)),
			uintptr(unsafe.Pointer(&raw[0])), uintptr(need), 0, 0)
		if r == 0 {
			continue
		}
		out = append(out, windows.UTF16PtrToString((*uint16)(unsafe.Pointer(&raw[4]))))
	}
	return out
}

func openHID(path string) (windows.Handle, bool) {
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return 0, false
	}
	h, err := windows.CreateFile(p, windows.GENERIC_READ|windows.GENERIC_WRITE,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_OVERLAPPED, 0)
	if err != nil || h == windows.InvalidHandle {
		return 0, false
	}
	return h, true
}

func hidCaps(h windows.Handle) (hidpCaps, bool) {
	var c hidpCaps
	var pp uintptr
	r, _, _ := pHidDGetPreparsedData.Call(uintptr(h), uintptr(unsafe.Pointer(&pp)))
	if r == 0 || pp == 0 {
		return c, false
	}
	defer pHidDFreePreparsedData.Call(pp)
	st, _, _ := pHidPGetCaps.Call(pp, uintptr(unsafe.Pointer(&c)))
	return c, uint32(st) == 0x110000 // HIDP_STATUS_SUCCESS
}

// overlappedIO runs a started overlapped operation to completion or timeout.
func overlappedIO(h windows.Handle, ov *windows.Overlapped, startErr error, timeoutMs uint32) (uint32, bool) {
	if startErr != nil && startErr != windows.ERROR_IO_PENDING {
		return 0, false
	}
	if startErr == windows.ERROR_IO_PENDING {
		ev, _ := windows.WaitForSingleObject(ov.HEvent, timeoutMs)
		if ev != windows.WAIT_OBJECT_0 {
			windows.CancelIoEx(h, ov)
			var n uint32
			windows.GetOverlappedResult(h, ov, &n, true)
			return 0, false
		}
	}
	var n uint32
	if err := windows.GetOverlappedResult(h, ov, &n, false); err != nil {
		return 0, false
	}
	return n, true
}

func hidWrite(h windows.Handle, ev windows.Handle, buf []byte) bool {
	ov := windows.Overlapped{HEvent: ev}
	windows.ResetEvent(ev)
	var n uint32
	err := windows.WriteFile(h, buf, &n, &ov)
	if _, ok := overlappedIO(h, &ov, err, 1000); ok {
		return true
	}
	// Fallbacks: output report, then feature report.
	for _, p := range []*windows.LazyProc{pHidDSetOutputReport, pHidDSetFeature} {
		r, _, _ := p.Call(uintptr(h), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
		if r != 0 {
			return true
		}
	}
	return false
}

func hidReadOnce(h windows.Handle, ev windows.Handle, buf []byte, timeoutMs uint32) ([]byte, bool) {
	ov := windows.Overlapped{HEvent: ev}
	windows.ResetEvent(ev)
	var n uint32
	err := windows.ReadFile(h, buf, &n, &ov)
	got, ok := overlappedIO(h, &ov, err, timeoutMs)
	if !ok {
		return nil, false
	}
	return buf[:got], true
}

func hexs(b []byte) string {
	if len(b) > 24 {
		b = b[:24]
	}
	return fmt.Sprintf("% X", b)
}

// queryCollection performs the request/response exchange on one open collection.
func queryCollection(h windows.Handle, c hidpCaps, def *hidDeviceDef) (int, bool) {
	ev, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		return 0, false
	}
	defer windows.CloseHandle(ev)

	reqLen := int(c.OutputReportByteLength)
	if reqLen == 0 {
		reqLen = int(c.FeatureReportByteLength)
	}
	inLen := int(c.InputReportByteLength)
	if inLen < 8 {
		inLen = 64
	}
	start := time.Now()
	for a := 0; a < def.Attempts; a++ {
		if time.Since(start) > 1800*time.Millisecond {
			break
		}
		req := def.Request(reqLen)
		if !hidWrite(h, ev, req) {
			dbg("write failed (len %d)", len(req))
			return 0, false
		}
		dbg("sent: %s", hexs(req))
		for i := 0; i < 8; i++ {
			buf := make([]byte, inLen)
			rb, ok := hidReadOnce(h, ev, buf, 400)
			if !ok {
				dbg("read timeout")
				break
			}
			dbg("recv: %s", hexs(rb))
			if pct, ok := def.Parse(rb); ok {
				return pct, true
			}
			// Some stacks omit the report ID byte; try shifted by one.
			if len(rb) > 1 {
				if pct, ok := def.Parse(rb[1:]); ok {
					return pct, true
				}
			}
		}
		time.Sleep(150 * time.Millisecond)
	}
	return 0, false
}

func hidDevices() []Device {
	paths := hidPaths()
	var out []Device
	done := map[string]bool{}
	for _, path := range paths {
		vid, pid, ok := parseVIDPID(path)
		if !ok {
			continue
		}
		for i := range hidDefs {
			def := &hidDefs[i]
			if def.VID != vid || def.PID != pid || done[def.Name] {
				continue
			}
			if pct, ok := probeHID(path, def); ok {
				done[def.Name] = true
				out = append(out, Device{def.Name, pct})
			}
		}
	}
	return out
}

func probeHID(path string, def *hidDeviceDef) (pct int, ok bool) {
	defer func() {
		if recover() != nil {
			ok = false
		}
	}()
	h, opened := openHID(path)
	if !opened {
		dbg("open failed: %s", path)
		return 0, false
	}
	defer windows.CloseHandle(h)
	c, good := hidCaps(h)
	if !good {
		dbg("caps failed: %s", path)
		return 0, false
	}
	dbg("%s: page=%04X usage=%04X in=%d out=%d feat=%d (%s)", def.Name, c.UsagePage, c.Usage,
		c.InputReportByteLength, c.OutputReportByteLength, c.FeatureReportByteLength, path)
	if !def.MatchColl(c) {
		return 0, false
	}
	return queryCollection(h, c, def)
}
