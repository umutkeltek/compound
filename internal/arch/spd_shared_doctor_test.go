package arch

import "sync"

var (
	spdSharedDoctorOnce   [2]sync.Once
	spdSharedDoctorReport [2]Report
)

func spdSharedDoctorSource(strict bool) Report {
	slot := 0
	if strict {
		slot = 1
	}
	spdSharedDoctorOnce[slot].Do(func() {
		spdSharedDoctorReport[slot] = DoctorSource(repoRoot, strict)
	})
	shared := spdSharedDoctorReport[slot]
	return Report{Findings: append([]Finding(nil), shared.Findings...), OK: shared.OK}
}
