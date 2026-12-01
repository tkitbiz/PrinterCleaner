package printer

import (
	"runtime"
	"sort"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/tkitbiz/PrinterCleaner/internal/config"
)

var (
	winspool              = windows.NewLazySystemDLL("winspool.drv")
	procEnumPrinters      = winspool.NewProc("EnumPrintersW")
	procGetDefaultPrinter = winspool.NewProc("GetDefaultPrinterW")
	procGetLocaleInfoEx   = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetLocaleInfoEx")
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
		list = append(list, Installed{Name: name, Default: name == def, Port: port, WebPage: webPageForPort(port)})
	}
	runtime.KeepAlive(buf)
	sort.Slice(list, func(i, j int) bool { return list[i].Name < list[j].Name })
	return list, nil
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
