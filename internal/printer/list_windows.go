package printer

import (
	"net/url"
	"runtime"
	"slices"
	"sort"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/tkitbiz/PrinterCleaner/internal/config"
)

var (
	winspool              = windows.NewLazySystemDLL("winspool.drv")
	procEnumPrinters      = winspool.NewProc("EnumPrintersW")
	procGetDefaultPrinter = winspool.NewProc("GetDefaultPrinterW")
	procGetLocaleInfoEx   = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetLocaleInfoEx")

	cfgmgr32                 = windows.NewLazySystemDLL("cfgmgr32.dll")
	procCMLocateDevNode      = cfgmgr32.NewProc("CM_Locate_DevNodeW")
	procCMGetDevNodeProperty = cfgmgr32.NewProc("CM_Get_DevNode_PropertyW")
)

// 장치 속성 키(devpkey.h, PnP-X). PnP-X 값은 WSD 프린터가 네트워크에 알린 것을 Windows가 저장해 둔 것이다.
var (
	devpkeyParent       = windows.DEVPROPKEY{FmtID: windows.DEVPROPGUID{Data1: 0x4340a6c5, Data2: 0x93fa, Data3: 0x4706, Data4: [8]byte{0x97, 0x2c, 0x7b, 0x64, 0x80, 0x08, 0xa5, 0xa7}}, PID: 8}
	devpkeyLocationInfo = windows.DEVPROPKEY{FmtID: windows.DEVPROPGUID{Data1: 0xa45c254e, Data2: 0xdf1c, Data3: 0x4efd, Data4: [8]byte{0x80, 0x20, 0x67, 0xd1, 0x46, 0xa8, 0x50, 0xe0}}, PID: 15}
	pnpxPresentationURL = windows.DEVPROPKEY{FmtID: pnpxGUID, PID: 0x2006}
	pnpxIPAddress       = windows.DEVPROPKEY{FmtID: pnpxGUID, PID: 0x3009}
	pnpxGUID            = windows.DEVPROPGUID{Data1: 0x656a3bb3, Data2: 0xecc0, Data3: 0x43fd, Data4: [8]byte{0x84, 0x77, 0x4a, 0xe0, 0x40, 0x4a, 0x96, 0xcd}}
)

const (
	printerEnumLocal       = 0x2
	printerEnumConnections = 0x4
	localeIPaperSize       = 0x100A
	localeReturnNumber     = 0x20000000
)

// printerInfo5는 PRINTER_INFO_5W다. 이름과 포트만 담아 드라이버에 묻지 않으므로, 꺼진 네트워크 프린터가 있어도 빠르다.
type printerInfo5 struct {
	name                     *uint16
	port                     *uint16
	attributes               uint32
	deviceNotSelectedTimeout uint32
	transmissionRetryTimeout uint32
}

// List는 이 PC에 설치된 프린터(로컬과 연결된 네트워크 프린터)다. 이름순이다.
func List() ([]Installed, error) {
	flags := uintptr(printerEnumLocal | printerEnumConnections)
	var needed, returned uint32
	r, _, err := procEnumPrinters.Call(flags, 0, 5, 0, 0,
		uintptr(unsafe.Pointer(&needed)), uintptr(unsafe.Pointer(&returned)))
	if r == 0 && err != windows.ERROR_INSUFFICIENT_BUFFER {
		return nil, err
	}
	if needed == 0 {
		return nil, nil
	}
	buf := make([]byte, needed)
	r, _, err = procEnumPrinters.Call(flags, 0, 5, uintptr(unsafe.Pointer(&buf[0])), uintptr(needed),
		uintptr(unsafe.Pointer(&needed)), uintptr(unsafe.Pointer(&returned)))
	if r == 0 {
		return nil, err
	}
	def := defaultPrinter()
	infos := unsafe.Slice((*printerInfo5)(unsafe.Pointer(&buf[0])), returned)
	list := make([]Installed, 0, returned)
	for _, in := range infos {
		name := windows.UTF16PtrToString(in.name)
		port := windows.UTF16PtrToString(in.port)
		page := webPageForPort(port)
		if page == "" {
			page = wsdWebPage(port)
		}
		list = append(list, Installed{Name: name, Default: name == def, Port: port, WebPage: page})
	}
	runtime.KeepAlive(buf)
	sort.Slice(list, func(i, j int) bool { return list[i].Name < list[j].Name })
	return list, nil
}

// wsdWebPage는 WSD 포트 프린터의 웹 페이지다. 네트워크에 묻지 않고 Windows가 저장한 장치 정보만 읽으므로
// 프린터가 꺼져 있어도 빠르고, 그때는 마지막으로 안 주소다. 못 읽으면 빈 값이다.
func wsdWebPage(port string) string {
	info := wsdDevice(port)
	addrs := info.ips
	// IP 주소 속성이 없을 때를 위해 WSD 통신 주소(http://주소:포트/)의 호스트도 넣는다.
	for _, loc := range info.locations {
		if u, err := url.Parse(loc); err == nil {
			addrs = append(addrs, u.Hostname())
		}
	}
	return webPageForDevice(info.presentation, addrs)
}

// wsdInfo는 WSD 프린터에 대해 Windows가 저장해 둔 주소들이다.
type wsdInfo struct {
	presentation string   // 프린터가 알린 웹 페이지 주소
	ips          []string // 프린터의 IP 주소들
	locations    []string // WSD 통신 주소
}

// wsdDevice는 포트의 장치(SWD\PRINTENUM\포트)와 그 부모(WSD 인쇄 서비스)에서 주소를 읽는다.
func wsdDevice(port string) wsdInfo {
	var info wsdInfo
	if !strings.HasPrefix(strings.ToUpper(port), "WSD-") || procCMLocateDevNode.Find() != nil || procCMGetDevNodeProperty.Find() != nil {
		return info
	}
	queue, ok := locateDevNode(`SWD\PRINTENUM\` + port)
	if !ok {
		return info
	}
	info.locations = devNodeStrings(queue, &devpkeyLocationInfo)
	if parent := devNodeStrings(queue, &devpkeyParent); len(parent) == 1 {
		if dev, ok := locateDevNode(parent[0]); ok {
			if s := devNodeStrings(dev, &pnpxPresentationURL); len(s) == 1 {
				info.presentation = s[0]
			}
			info.ips = devNodeStrings(dev, &pnpxIPAddress)
		}
	}
	return info
}

// locateDevNode는 장치 인스턴스 ID의 장치다. 지금 연결되지 않은 장치도 찾는다(꺼진 프린터의 마지막 정보).
func locateDevNode(id string) (windows.DEVINST, bool) {
	const cmLocateDevnodePhantom = 0x1
	p, err := windows.UTF16PtrFromString(id)
	if err != nil {
		return 0, false
	}
	var dn windows.DEVINST
	r, _, _ := procCMLocateDevNode.Call(uintptr(unsafe.Pointer(&dn)), uintptr(unsafe.Pointer(p)), cmLocateDevnodePhantom)
	return dn, windows.CONFIGRET(r) == windows.CR_SUCCESS
}

// devNodeStrings는 장치의 문자열(목록) 속성이다. 없거나 문자열이 아니면 nil이다.
func devNodeStrings(dn windows.DEVINST, key *windows.DEVPROPKEY) []string {
	var typ windows.DEVPROPTYPE
	var size uint32
	r, _, _ := procCMGetDevNodeProperty.Call(uintptr(dn), uintptr(unsafe.Pointer(key)), uintptr(unsafe.Pointer(&typ)),
		0, uintptr(unsafe.Pointer(&size)), 0)
	if windows.CONFIGRET(r) != windows.CR_BUFFER_SMALL || size < 2 || size > 64<<10 {
		return nil
	}
	buf := make([]uint16, (size+1)/2)
	r, _, _ = procCMGetDevNodeProperty.Call(uintptr(dn), uintptr(unsafe.Pointer(key)), uintptr(unsafe.Pointer(&typ)),
		uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)), 0)
	if windows.CONFIGRET(r) != windows.CR_SUCCESS {
		return nil
	}
	switch typ {
	case windows.DEVPROP_TYPE_STRING:
		return []string{windows.UTF16ToString(buf)}
	case windows.DEVPROP_TYPE_STRING_LIST:
		var list []string
		for len(buf) > 0 && buf[0] != 0 { // 0으로 나뉘고 빈 문자열로 끝난다
			n := slices.Index(buf, 0)
			if n < 0 {
				n = len(buf)
			}
			list = append(list, windows.UTF16ToString(buf[:n]))
			buf = buf[min(n+1, len(buf)):]
		}
		return list
	}
	return nil
}

func defaultPrinter() string {
	var n uint32
	procGetDefaultPrinter.Call(0, uintptr(unsafe.Pointer(&n)))
	if n == 0 {
		return ""
	}
	buf := make([]uint16, n)
	if r, _, _ := procGetDefaultPrinter.Call(uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&n))); r == 0 {
		return ""
	}
	return windows.UTF16ToString(buf)
}

// DefaultPaper는 Windows 지역 설정의 용지 크기다(제어판 "지역"의 측정 단위·용지).
func DefaultPaper() config.PaperSize {
	var v uint32
	r, _, _ := procGetLocaleInfoEx.Call(0, localeIPaperSize|localeReturnNumber,
		uintptr(unsafe.Pointer(&v)), unsafe.Sizeof(v)/2)
	if r == 0 {
		return config.PaperA4
	}
	switch v {
	case 1, 5: // Letter, Legal
		return config.PaperLetter
	}
	return config.PaperA4
}
