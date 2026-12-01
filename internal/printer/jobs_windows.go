package printer

import (
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

var procEnumJobs = winspool.NewProc("EnumJobsW")

// docName은 이 프로그램이 대기열에 넣는 작업의 문서 이름이다. 남은 작업을 찾을 때 이 이름으로 가린다.
const docName = "PrinterCleaner nozzle chart"

// CleanupJobs는 이 프로그램이 넣었다가 남겨 둔 작업을 지운다(프로그램이 갑자기 끝나 취소하지 못한 경우).
// 남겨 두면 나중에 프린터가 켜질 때 예고 없이 인쇄된다. 시작할 때, 아직 아무것도 인쇄하지 않을 때만 부른다.
// 지운 작업 수를 돌려준다.
func CleanupJobs(printerNames []string) int {
	removed := 0
	for _, name := range printerNames {
		h, err := openPrinter(name)
		if err != nil {
			continue
		}
		for _, job := range ownJobs(h) {
			cancelJob(h, job)
			removed++
		}
		procClosePrinter.Call(uintptr(h))
	}
	return removed
}

// ownJobs는 대기열에서 이 프로그램의 문서 이름을 가진 작업 번호다.
func ownJobs(h windows.Handle) []uint32 {
	var need, count uint32
	procEnumJobs.Call(uintptr(h), 0, 1000, 1, 0, 0, uintptr(unsafe.Pointer(&need)), uintptr(unsafe.Pointer(&count)))
	if need == 0 {
		return nil
	}
	buf := make([]byte, need)
	if r, _, _ := procEnumJobs.Call(uintptr(h), 0, 1000, 1, uintptr(unsafe.Pointer(&buf[0])), uintptr(need),
		uintptr(unsafe.Pointer(&need)), uintptr(unsafe.Pointer(&count))); r == 0 || count == 0 {
		return nil
	}
	// JOB_INFO_1W는 끝에 SYSTEMTIME까지 있어 jobInfo1보다 크다. 크기는 고정이므로 한 칸씩 건너뛴다.
	const size = unsafe.Sizeof(jobInfo1Full{})
	var ids []uint32
	for i := uint32(0); i < count; i++ {
		in := (*jobInfo1)(unsafe.Pointer(&buf[uintptr(i)*size]))
		if windows.UTF16PtrToString(in.document) == docName {
			ids = append(ids, in.jobID)
		}
	}
	runtime.KeepAlive(buf)
	return ids
}

// jobInfo1Full은 JOB_INFO_1W 전체다(배열로 받을 때 한 칸의 크기를 알려고 쓴다).
type jobInfo1Full struct {
	jobInfo1
	priority     uint32
	position     uint32
	totalPages   uint32
	pagesPrinted uint32
	submitted    [8]uint16 // SYSTEMTIME
}
