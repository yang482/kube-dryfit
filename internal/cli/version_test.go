package cli

import (
	"bytes"
	"runtime"
	"runtime/debug"
	"strings"
	"testing"
)

func TestVersionLine(t *testing.T) {
	platform := " " + runtime.GOOS + "/" + runtime.GOARCH
	tests := []struct {
		name string
		info *debug.BuildInfo
		want string
	}{
		{name: "release", info: &debug.BuildInfo{Main: debug.Module{Version: "v0.1.0"}}, want: "kube-dryfit v0.1.0" + platform},
		{name: "no version", info: &debug.BuildInfo{}, want: "kube-dryfit (devel)" + platform},
		{name: "no build info", want: "kube-dryfit (devel)" + platform},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := versionLine(tt.info); got != tt.want {
				t.Errorf("versionLine() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestRunVersion(t *testing.T) {
	for _, arg := range []string{"--version", "-version", "version"} {
		var stdout, stderr bytes.Buffer
		// 버전만 출력하므로 런타임을 쓰지 않는다.
		got := Run(t.Context(), []string{arg}, nil, &stdout, &stderr)
		line := stdout.String()
		if got != exitOK || !strings.HasPrefix(line, "kube-dryfit ") || strings.Count(line, "\n") != 1 || stderr.Len() != 0 {
			t.Errorf("Run(%s) = %d, stdout %q, stderr %q", arg, got, line, stderr.String())
		}
	}
}
