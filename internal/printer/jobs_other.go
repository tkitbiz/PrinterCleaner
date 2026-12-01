//go:build !windows

package printer

// CleanupJobs는 Windows 밖에서는 할 일이 없다(아직 그 경로로 인쇄하지 않는다).
func CleanupJobs(printerNames []string) int { return 0 }
