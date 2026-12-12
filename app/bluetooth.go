//go:build windows

package main

import (
	"regexp"
	"sort"
	"strings"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Device is a Bluetooth device with a known battery percentage.
type Device struct {
	Name    string
	Percent int
}

var (
	modSetupAPI = windows.NewLazySystemDLL("setupapi.dll")
	modCfgMgr   = windows.NewLazySystemDLL("cfgmgr32.dll")
	modBTApis   = windows.NewLazySystemDLL("BluetoothApis.dll")

	pSetupDiGetClassDevs           = modSetupAPI.NewProc("SetupDiGetClassDevsW")
	pSetupDiEnumDeviceInfo         = modSetupAPI.NewProc("SetupDiEnumDeviceInfo")
	pSetupDiEnumDeviceInterfaces   = modSetupAPI.NewProc("SetupDiEnumDeviceInterfaces")
	pSetupDiGetDeviceInterfaceDtl  = modSetupAPI.NewProc("SetupDiGetDeviceInterfaceDetailW")
	pSetupDiGetDeviceProperty      = modSetupAPI.NewProc("SetupDiGetDevicePropertyW")
	pSetupDiDestroyDeviceInfoList  = modSetupAPI.NewProc("SetupDiDestroyDeviceInfoList")
	pSetupDiGetDeviceInstanceID    = modSetupAPI.NewProc("SetupDiGetDeviceInstanceIdW")
	pCMGetParent                   = modCfgMgr.NewProc("CM_Get_Parent")
	pCMGetDevNodePropertyW         = modCfgMgr.NewProc("CM_Get_DevNode_PropertyW")
	pBluetoothGATTGetServices      = modBTApis.NewProc("BluetoothGATTGetServices")
	pBluetoothGATTGetCharacteristi = modBTApis.NewProc("BluetoothGATTGetCharacteristics")
	pBluetoothGATTGetCharValue     = modBTApis.NewProc("BluetoothGATTGetCharacteristicValue")
)

const (
	digcfPresent         = 0x2
	digcfAllClasses      = 0x4
	digcfDeviceInterface = 0x10
	invalidHandle        = ^uintptr(0)
	hrMoreData           = 0x800700EA
)

type devInfoData struct {
	Size      uint32
	ClassGUID windows.GUID
	DevInst   uint32
	Reserved  uintptr
}

type devInterfaceData struct {
	Size     uint32
	GUID     windows.GUID
	Flags    uint32
	Reserved uintptr
}

type devPropKey struct {
	FmtID windows.GUID
	PID   uint32
}

var (
	keyBTBattery = devPropKey{windows.GUID{Data1: 0x104EA319, Data2: 0x6EE2, Data3: 0x4701,
		Data4: [8]byte{0xBD, 0x47, 0x8D, 0xDB, 0xF4, 0x25, 0xBB, 0xE5}}, 2}
	keyBTConnected = devPropKey{windows.GUID{Data1: 0x83DA6326, Data2: 0x97A6, Data3: 0x4088,
		Data4: [8]byte{0x94, 0x53, 0xA1, 0x92, 0x3F, 0x57, 0x3B, 0x29}}, 15}
	keyFriendlyName = devPropKey{windows.GUID{Data1: 0xA45C254E, Data2: 0xDF1C, Data3: 0x4EFD,
		Data4: [8]byte{0x80, 0x20, 0x67, 0xD1, 0x46, 0xA8, 0x50, 0xE0}}, 14}
	keyDeviceDesc = devPropKey{windows.GUID{Data1: 0xA45C254E, Data2: 0xDF1C, Data3: 0x4EFD,
		Data4: [8]byte{0x80, 0x20, 0x67, 0xD1, 0x46, 0xA8, 0x50, 0xE0}}, 2}

	guidBatteryService = windows.GUID{Data1: 0x0000180F, Data2: 0x0000, Data3: 0x1000,
		Data4: [8]byte{0x80, 0x00, 0x00, 0x80, 0x5F, 0x9B, 0x34, 0xFB}}
)

// BTH_LE_UUID: BOOLEAN IsShortUuid; union { USHORT; GUID } (4-byte aligned, 20 bytes).
type bthLEUUID struct {
	IsShort uint8
	_       [3]uint8
	Value   [4]uint32
}

type bthLEService struct {
	UUID   bthLEUUID
	Handle uint16
}

type bthLECharacteristic struct {
	ServiceHandle uint16
	UUID          bthLEUUID
	AttrHandle    uint16
	ValueHandle   uint16
	Flags         [8]uint8
}

func isBatteryLevelUUID(u bthLEUUID) bool {
	if u.IsShort != 0 {
		return u.Value[0]&0xFFFF == 0x2A19
	}
	// 00002A19-0000-1000-8000-00805F9B34FB
	return u.Value[0] == 0x2A19 && u.Value[1] == 0x10000000 &&
		u.Value[2] == 0x80000080 && u.Value[3] == 0xFB349B5F
}

func destroyList(h uintptr) {
	pSetupDiDestroyDeviceInfoList.Call(h)
}

func getClassDevs(guid *windows.GUID, flags uintptr) (uintptr, bool) {
	h, _, _ := pSetupDiGetClassDevs.Call(uintptr(unsafe.Pointer(guid)), 0, 0, flags)
	if h == 0 || h == invalidHandle {
		return 0, false
	}
	return h, true
}

func utf16BufToString(b []byte) string {
	n := len(b) / 2
	if n == 0 {
		return ""
	}
	u := unsafe.Slice((*uint16)(unsafe.Pointer(&b[0])), n)
	end := 0
	for end < len(u) && u[end] != 0 {
		end++
	}
	return string(utf16.Decode(u[:end]))
}

// propBytes reads a device property via SetupDiGetDevicePropertyW.
func propBytes(h uintptr, d *devInfoData, key *devPropKey, size int) []byte {
	buf := make([]byte, size)
	var typ, req uint32
	r, _, _ := pSetupDiGetDeviceProperty.Call(h, uintptr(unsafe.Pointer(d)), uintptr(unsafe.Pointer(key)),
		uintptr(unsafe.Pointer(&typ)), uintptr(unsafe.Pointer(&buf[0])), uintptr(size),
		uintptr(unsafe.Pointer(&req)), 0)
	if r == 0 {
		return nil
	}
	if int(req) < size {
		buf = buf[:req]
	}
	return buf
}

func propString(h uintptr, d *devInfoData, key *devPropKey) string {
	if b := propBytes(h, d, key, 512); b != nil {
		return strings.TrimSpace(utf16BufToString(b))
	}
	return ""
}

func instanceID(h uintptr, d *devInfoData) string {
	buf := make([]uint16, 512)
	r, _, _ := pSetupDiGetDeviceInstanceID.Call(h, uintptr(unsafe.Pointer(d)),
		uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), 0)
	if r == 0 {
		return ""
	}
	return windows.UTF16ToString(buf)
}

var reGUIDBraces = regexp.MustCompile(`\{[^}]*\}`)

func isHex12(t string) bool {
	if len(t) != 12 {
		return false
	}
	for _, c := range t {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F') {
			return false
		}
	}
	return true
}

// macFromInstanceID extracts the last 12-hex-digit token from an instance ID.
func macFromInstanceID(id string) string {
	id = reGUIDBraces.ReplaceAllString(id, " ")
	toks := strings.FieldsFunc(id, func(r rune) bool {
		return !(r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z')
	})
	for i := len(toks) - 1; i >= 0; i-- {
		if isHex12(toks[i]) {
			return strings.ToUpper(toks[i])
		}
	}
	return ""
}

// connectedMap maps MAC -> connected for all present Bluetooth parent device nodes.
func connectedMap() map[string]bool {
	out := map[string]bool{}
	h, ok := getClassDevs(nil, digcfPresent|digcfAllClasses)
	if !ok {
		return out
	}
	defer destroyList(h)
	for i := uint32(0); ; i++ {
		d := devInfoData{Size: uint32(unsafe.Sizeof(devInfoData{}))}
		r, _, _ := pSetupDiEnumDeviceInfo.Call(h, uintptr(i), uintptr(unsafe.Pointer(&d)))
		if r == 0 {
			break
		}
		id := strings.ToUpper(instanceID(h, &d))
		if !strings.HasPrefix(id, `BTHENUM\DEV_`) && !strings.HasPrefix(id, `BTHLE\DEV_`) {
			continue
		}
		p := strings.Index(id, "DEV_") + 4
		if len(id) < p+12 {
			continue
		}
		mac := id[p : p+12]
		b := propBytes(h, &d, &keyBTConnected, 8)
		if len(b) >= 1 && b[0] != 0 {
			out[mac] = true
		} else if _, seen := out[mac]; !seen {
			out[mac] = false
		}
	}
	return out
}

func isConnected(conn map[string]bool, id string) bool {
	mac := macFromInstanceID(id)
	return mac != "" && conn[mac]
}

// nodeName reads a friendly name for a devnode by its instance handle.
func nodeName(devInst uint32) string {
	for _, key := range []*devPropKey{&keyFriendlyName, &keyDeviceDesc} {
		buf := make([]byte, 512)
		size := uint32(len(buf))
		var typ uint32
		r, _, _ := pCMGetDevNodePropertyW.Call(uintptr(devInst), uintptr(unsafe.Pointer(key)),
			uintptr(unsafe.Pointer(&typ)), uintptr(unsafe.Pointer(&buf[0])),
			uintptr(unsafe.Pointer(&size)), 0)
		if r == 0 && size > 0 && size <= uint32(len(buf)) {
			if s := strings.TrimSpace(utf16BufToString(buf[:size])); s != "" {
				return s
			}
		}
	}
	return ""
}

var nameSuffixes = []string{" Hands-Free AG", " Hands-Free", " Avrcp Transport", " Stereo", " Hands Free"}

func cleanName(n string) string {
	for changed := true; changed; {
		changed = false
		for _, s := range nameSuffixes {
			if len(n) > len(s) && strings.HasSuffix(n, s) {
				n = strings.TrimSpace(strings.TrimSuffix(n, s))
				changed = true
			}
		}
	}
	return n
}

// classicDevices finds devices exposing the Bluetooth battery PnP property.
func classicDevices(conn map[string]bool) []Device {
	h, ok := getClassDevs(nil, digcfPresent|digcfAllClasses)
	if !ok {
		return nil
	}
	defer destroyList(h)

	var out []Device
	for i := uint32(0); ; i++ {
		d := devInfoData{Size: uint32(unsafe.Sizeof(devInfoData{}))}
		r, _, _ := pSetupDiEnumDeviceInfo.Call(h, uintptr(i), uintptr(unsafe.Pointer(&d)))
		if r == 0 {
			break
		}
		b := propBytes(h, &d, &keyBTBattery, 8)
		if len(b) < 1 || b[0] > 100 {
			continue
		}
		if !isConnected(conn, instanceID(h, &d)) {
			continue
		}
		name := propString(h, &d, &keyFriendlyName)
		if name == "" {
			name = propString(h, &d, &keyDeviceDesc)
		}
		if name = cleanName(name); name == "" {
			continue
		}
		out = append(out, Device{name, int(b[0])})
	}
	return out
}

// readGattBattery opens a battery service interface and reads the cached Battery Level.
func readGattBattery(path *uint16) (int, bool) {
	hf, err := windows.CreateFile(path, windows.GENERIC_READ, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE,
		nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil || hf == windows.InvalidHandle {
		return 0, false
	}
	defer windows.CloseHandle(hf)

	var svc bthLEService
	var n uint16
	var svcPtr *bthLEService
	hr, _, _ := pBluetoothGATTGetServices.Call(uintptr(hf), 1, uintptr(unsafe.Pointer(&svc)),
		uintptr(unsafe.Pointer(&n)), 0)
	if hr == 0 && n > 0 {
		svcPtr = &svc
	}

	var count uint16
	hr, _, _ = pBluetoothGATTGetCharacteristi.Call(uintptr(hf), uintptr(unsafe.Pointer(svcPtr)), 0, 0,
		uintptr(unsafe.Pointer(&count)), 0)
	if uint32(hr) != hrMoreData || count == 0 {
		return 0, false
	}
	chars := make([]bthLECharacteristic, count)
	var got uint16
	hr, _, _ = pBluetoothGATTGetCharacteristi.Call(uintptr(hf), uintptr(unsafe.Pointer(svcPtr)), uintptr(count),
		uintptr(unsafe.Pointer(&chars[0])), uintptr(unsafe.Pointer(&got)), 0)
	if hr != 0 {
		return 0, false
	}
	for i := 0; i < int(got) && i < len(chars); i++ {
		c := &chars[i]
		if !isBatteryLevelUUID(c.UUID) {
			continue
		}
		// BTH_LE_GATT_CHARACTERISTIC_VALUE: ULONG DataSize; UCHAR Data[].
		buf := make([]byte, 16)
		var actual uint16
		hr, _, _ = pBluetoothGATTGetCharValue.Call(uintptr(hf), uintptr(unsafe.Pointer(c)), uintptr(len(buf)),
			uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&actual)), 0)
		if hr != 0 {
			return 0, false
		}
		size := *(*uint32)(unsafe.Pointer(&buf[0]))
		if size < 1 || buf[4] > 100 {
			return 0, false
		}
		return int(buf[4]), true
	}
	return 0, false
}

// gattDevices finds Bluetooth LE devices exposing the GATT Battery Service.
func gattDevices(conn map[string]bool) []Device {
	guid := guidBatteryService
	h, ok := getClassDevs(&guid, digcfPresent|digcfDeviceInterface)
	if !ok {
		return nil
	}
	defer destroyList(h)

	// SP_DEVICE_INTERFACE_DETAIL_DATA_W cbSize: 8 on 64-bit, 6 on 32-bit.
	detailCb := uint32(8)
	if unsafe.Sizeof(uintptr(0)) == 4 {
		detailCb = 6
	}

	var out []Device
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
		dev := devInfoData{Size: uint32(unsafe.Sizeof(devInfoData{}))}
		r, _, _ = pSetupDiGetDeviceInterfaceDtl.Call(h, uintptr(unsafe.Pointer(&ifd)),
			uintptr(unsafe.Pointer(&raw[0])), uintptr(need), 0, uintptr(unsafe.Pointer(&dev)))
		if r == 0 {
			continue
		}
		if !isConnected(conn, instanceID(h, &dev)) {
			continue
		}
		path := (*uint16)(unsafe.Pointer(&raw[4]))
		pct, ok := readGattBattery(path)
		if !ok {
			continue
		}
		name := ""
		var parent uint32
		if cr, _, _ := pCMGetParent.Call(uintptr(unsafe.Pointer(&parent)), uintptr(dev.DevInst), 0); cr == 0 {
			name = nodeName(parent)
		}
		if name == "" {
			name = nodeName(dev.DevInst)
		}
		if name = cleanName(name); name == "" {
			continue
		}
		out = append(out, Device{name, pct})
	}
	return out
}

// safely runs f and converts any panic into an empty result.
func safely(f func() []Device) (res []Device) {
	defer func() {
		if recover() != nil {
			res = nil
		}
	}()
	return f()
}

// Scan returns all detected devices, deduplicated by name and sorted by name.
func Scan() []Device {
	seen := map[string]bool{}
	var all []Device
	var conn map[string]bool
	func() {
		defer func() { recover() }()
		conn = connectedMap()
	}()
	all0 := append(safely(func() []Device { return classicDevices(conn) }),
		safely(func() []Device { return gattDevices(conn) })...)
	all0 = append(all0, safely(hidDevices)...)
	for _, d := range all0 {
		k := strings.ToLower(d.Name)
		if seen[k] {
			continue
		}
		seen[k] = true
		all = append(all, d)
	}
	sort.Slice(all, func(i, j int) bool { return all[i].Name < all[j].Name })
	return all
}
