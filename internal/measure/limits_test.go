package measure

import "testing"

func TestLimitsMatch(t *testing.T) {
	const memory = 768 << 20
	limits := Limits{MilliCPU: Limit{Specified: true, Value: 500}, MemoryBytes: Limit{Specified: true, Value: memory}}
	tests := []struct {
		name                string
		limits              Limits
		applied             AppliedLimits
		wantCPU, wantMemory bool
	}{
		{name: "applied", limits: limits, applied: AppliedLimits{NanoCPU: 500_000_000, MemoryBytes: memory, MemorySwapBytes: memory}, wantCPU: true, wantMemory: true},
		{name: "ignored", limits: limits},
		{name: "swap allowed", limits: limits, applied: AppliedLimits{NanoCPU: 500_000_000, MemoryBytes: memory, MemorySwapBytes: -1}, wantCPU: true},
		{name: "unlimited", wantCPU: true, wantMemory: true},
		{name: "unexpected limit", applied: AppliedLimits{NanoCPU: 1, MemoryBytes: memory}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.limits.cpuMatches(tt.applied); got != tt.wantCPU {
				t.Errorf("cpuMatches() = %v, want %v", got, tt.wantCPU)
			}
			if got := tt.limits.memoryMatches(tt.applied); got != tt.wantMemory {
				t.Errorf("memoryMatches() = %v, want %v", got, tt.wantMemory)
			}
		})
	}
}
