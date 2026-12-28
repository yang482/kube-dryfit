package output

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/yang482/kube-dryfit/internal/measure"
	"github.com/yang482/kube-dryfit/internal/recommend"
)

// plainPath는 따옴표 없이 써도 YAML에서 다르게 해석되지 않는 경로다.
var plainPath = regexp.MustCompile(`^/[A-Za-z0-9/_.~-]*$`)

// startupProbeYAML은 Deployment의 컨테이너 항목에 넣을 조각을 만든다. comments는 맨 앞에 한 줄씩 쓴다.
func startupProbeYAML(cfg measure.Config, probe recommend.StartupProbe, comments ...string) string {
	var yaml strings.Builder
	for _, comment := range comments {
		fmt.Fprintf(&yaml, "# %s\n", comment)
	}
	fmt.Fprintf(&yaml, `startupProbe:
  httpGet:
    path: %s
    port: %d
  periodSeconds: %d
  timeoutSeconds: %d
  failureThreshold: %d
`, yamlString(cfg.Path), cfg.Port, wholeSeconds(probe.Period), wholeSeconds(probe.Timeout), probe.FailureThreshold)
	return yaml.String()
}

// yamlString은 특수 문자가 있으면 JSON 문자열로 쓴다. JSON 문자열은 YAML의 큰따옴표 문자열로도 유효하다.
func yamlString(value string) string {
	if plainPath.MatchString(value) {
		return value
	}
	var quoted bytes.Buffer
	encoder := json.NewEncoder(&quoted)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		return fmt.Sprintf("%q", value) // 문자열은 항상 인코딩되므로 도달하지 않는다.
	}
	return strings.TrimSuffix(quoted.String(), "\n")
}
