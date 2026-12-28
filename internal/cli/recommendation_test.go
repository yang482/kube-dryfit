package cli

import (
	"bytes"
	"testing"
	"time"

	"github.com/yang482/kube-dryfit/internal/recommend"
)

func TestReasonTextCoversAllReasons(t *testing.T) {
	seen := map[string]recommend.Reason{}
	for _, reason := range recommend.Reasons() {
		text := reasonText(reason)
		if text == string(reason) {
			t.Errorf("reason %q has no text", reason)
		}
		if other, ok := seen[text]; ok {
			t.Errorf("reasons %q and %q share the same text", reason, other)
		}
		seen[text] = reason
	}
}

func TestPrintRecommendation(t *testing.T) {
	probe := recommend.StartupProbe{
		Period: 5 * time.Second, Timeout: time.Second, FailureThreshold: 16,
		Slowest: 39400 * time.Millisecond, Wait: 78800 * time.Millisecond,
	}
	tests := []struct {
		name    string
		probe   recommend.StartupProbe
		reasons []recommend.Reason
		want    string
	}{
		{
			name: "candidate", probe: probe,
			want: "startupProbe candidate (Single-instance measurement; concurrent startup not verified):\n" +
				"  periodSeconds: 5\n  timeoutSeconds: 1\n  failureThreshold: 16\n" +
				"  basis: slowest run 39.40s, target wait 78.80s, allowed 80.00s\n",
		},
		{
			name: "held", reasons: []recommend.Reason{recommend.CPUNotSpecified, recommend.TooFewReadyRuns},
			want: "no startupProbe recommendation:\n" +
				"  - the cpu condition is unknown; set --cpu to a limit or none\n" +
				"  - fewer than 3 runs became ready; measure at least 3 runs\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var output bytes.Buffer
			printRecommendation(&output, tt.probe, tt.reasons)
			if output.String() != tt.want {
				t.Errorf("printRecommendation() = %q, want %q", output.String(), tt.want)
			}
		})
	}
}
