package output

import "testing"

func TestYAMLString(t *testing.T) {
	tests := []struct {
		value, want string
	}{
		{value: "/", want: "/"},
		{value: "/health/ready_v1.0~x-y", want: "/health/ready_v1.0~x-y"},
		{value: "/ready?full=1&x=2", want: `"/ready?full=1&x=2"`},
		{value: "/ready #1", want: `"/ready #1"`},
		{value: "/a: b", want: `"/a: b"`},
		{value: `/"quoted"\path`, want: `"/\"quoted\"\\path"`},
		{value: "/준비", want: `"/준비"`},
	}

	for _, tt := range tests {
		t.Run(tt.value, func(t *testing.T) {
			if got := yamlString(tt.value); got != tt.want {
				t.Errorf("yamlString(%q) = %s, want %s", tt.value, got, tt.want)
			}
		})
	}
}
