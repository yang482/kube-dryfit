package cli

import (
	"fmt"
	"io"

	"github.com/yang482/kube-dryfit/internal/recommend"
)

func printRecommendation(w io.Writer, probe recommend.StartupProbe, reasons []recommend.Reason) {
	if len(reasons) > 0 {
		fmt.Fprintln(w, "no startupProbe recommendation:")
		for _, reason := range reasons {
			fmt.Fprintf(w, "  - %s\n", reasonText(reason))
		}
		return
	}
	fmt.Fprintln(w, "startupProbe candidate (Single-instance measurement; concurrent startup not verified):")
	fmt.Fprintf(w, "  periodSeconds: %d\n", int(probe.Period.Seconds()))
	fmt.Fprintf(w, "  timeoutSeconds: %d\n", int(probe.Timeout.Seconds()))
	fmt.Fprintf(w, "  failureThreshold: %d\n", probe.FailureThreshold)
	fmt.Fprintf(w, "  basis: slowest run %s, target wait %s, allowed %s\n",
		seconds(probe.Slowest), seconds(probe.Wait), seconds(probe.Budget()))
}

func reasonText(reason recommend.Reason) string {
	switch reason {
	case recommend.AppExited:
		return "the app exited before becoming ready; check the port, path, and dependent services"
	case recommend.AppTimedOut:
		return "the app did not become ready within the maximum wait; check the port, path, and dependent services"
	case recommend.Redirected:
		return "the path returned a redirect; check whether it leads elsewhere, such as a login page"
	case recommend.CPUNotSpecified:
		return "the cpu condition is unknown; set --cpu to a limit or none"
	case recommend.MemoryNotSpecified:
		return "the memory condition is unknown; set --memory to a limit or none"
	case recommend.TooFewReadyRuns:
		return "fewer than 3 runs became ready; measure at least 3 runs"
	case recommend.LargeSpread:
		return "startup times vary too much; compare the first run with later runs and check for resource contention"
	case recommend.LimitMismatch:
		return "docker settings did not match the requested limits; check the environment and measure again"
	case recommend.ClockSuspect:
		return "container and host clocks may differ; check time synchronization and measure again"
	default:
		return string(reason)
	}
}
