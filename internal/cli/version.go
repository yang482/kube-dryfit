package cli

import (
	"errors"
	"runtime"
	"runtime/debug"
)

var errVersion = errors.New("version requested")

// versionLine은 버전과 실행 파일의 대상 플랫폼을 한 줄로 만든다.
// 버전은 Go가 빌드할 때 Git 태그와 커밋에서 정해 넣은 값이다. 넣지 않았으면 (devel)로 표시한다.
func versionLine(info *debug.BuildInfo) string {
	version := "(devel)"
	if info != nil && info.Main.Version != "" {
		version = info.Main.Version
	}
	return "kube-dryfit " + version + " " + runtime.GOOS + "/" + runtime.GOARCH
}
