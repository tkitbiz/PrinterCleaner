//go:build !windows

package printer

import "context"

// Print는 Windows 밖에서는 아직 인쇄하지 않는다(CUPS·IPP는 리눅스 단계에서).
func Print(ctx context.Context, req Request) Result {
	return Result{Status: StatusFailed, Detail: ErrUnsupported.Error()}
}
