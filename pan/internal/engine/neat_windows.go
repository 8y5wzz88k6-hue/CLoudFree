package engine

import (
	"crypto/sha256"
	"fmt"
	"golang.org/x/sys/windows"
	"math/bits"
	"net"
	"os"
	"path/filepath"
	"strings"
	"unsafe"
)

// Trust only this installation of NDM 1.4. An update requires re-checking
// protocol compatibility and the executable hash.
const neatDigest = "60b06db7dfeb6fffb1be82f8ad059d61bdb1b1a3889439b56eaac162e64c0f37"

func NeatPath() string {
	for _, p := range []string{filepath.Join(os.Getenv("ProgramFiles"), "Neat Download Manager", "NeatDM.exe"), filepath.Join(os.Getenv("ProgramFiles(x86)"), "Neat Download Manager", "NeatDM.exe")} {
		if !filepath.IsAbs(p) {
			continue
		}
		if data, err := os.ReadFile(p); err == nil && fmt.Sprintf("%x", sha256.Sum256(data)) == neatDigest {
			return p
		}
	}
	return ""
}

// Check the owner of this connected loopback pair before passing it the
// single-file capability. A different local service must not receive it.
func neatPeer(c net.Conn, exe string) bool {
	get := windows.NewLazySystemDLL("iphlpapi.dll").NewProc("GetExtendedTcpTable")
	var size uint32
	get.Call(0, uintptr(unsafe.Pointer(&size)), 0, windows.AF_INET, 5, 0)
	if size < 4 || size > 16<<20 {
		return false
	}
	data := make([]uint32, (size+3)/4)
	ret, _, _ := get.Call(uintptr(unsafe.Pointer(&data[0])), uintptr(unsafe.Pointer(&size)), 0, windows.AF_INET, 5, 0)
	if ret != 0 {
		return false
	}
	peer := c.LocalAddr().(*net.TCPAddr).Port
	for i := 0; i < int(data[0]) && 1+6*(i+1) <= len(data); i++ {
		row := data[1+6*i:]
		if row[1] != 0x0100007f || row[3] != 0x0100007f || bits.ReverseBytes16(uint16(row[2])) != 10007 || int(bits.ReverseBytes16(uint16(row[4]))) != peer {
			continue
		}
		h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, row[5])
		if err != nil {
			return false
		}
		defer windows.CloseHandle(h)
		var name [1024]uint16
		length := uint32(len(name))
		return windows.QueryFullProcessImageName(h, 0, &name[0], &length) == nil && strings.EqualFold(windows.UTF16ToString(name[:length]), exe)
	}
	return false
}
