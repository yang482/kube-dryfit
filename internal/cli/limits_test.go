package cli

import (
	"testing"

	"github.com/yang482/kube-dryfit/internal/measure"
)

func TestParseCPU(t *testing.T) {
	tests := []struct {
		value   string
		want    int64
		wantErr bool
	}{
		{value: "none"},
		{value: "500m", want: 500},
		{value: "1500m", want: 1500},
		{value: "2", want: 2000},
		{value: "0.5", want: 500},
		{value: "1.25", want: 1250},
		{value: "0.125", want: 125},
		{value: "10m", want: 10},
		{value: "9223372036854m", want: 9223372036854},
		{value: "9m", wantErr: true},
		{value: "9223372036855m", wantErr: true},
		{value: "99999999999999999999", wantErr: true},
		{value: "0", wantErr: true},
		{value: "-1", wantErr: true},
		{value: "+1", wantErr: true},
		{value: "0.0005", wantErr: true},
		{value: "0.5m", wantErr: true},
		{value: "1.", wantErr: true},
		{value: ".5", wantErr: true},
		{value: "1e3", wantErr: true},
		{value: "1.5.0", wantErr: true},
		{value: "500M", wantErr: true},
		{value: "m", wantErr: true},
		{value: "", wantErr: true},
	}
	checkLimits(t, "parseCPU", parseCPU, tests)
}

func TestParseMemory(t *testing.T) {
	tests := []struct {
		value   string
		want    int64
		wantErr bool
	}{
		{value: "none"},
		{value: "768Mi", want: 768 << 20},
		{value: "1Gi", want: 1 << 30},
		{value: "8589934591Gi", want: 8589934591 << 30},
		{value: "8589934592Gi", wantErr: true},
		{value: "0Mi", wantErr: true},
		{value: "-1Mi", wantErr: true},
		{value: "1.5Gi", wantErr: true},
		{value: "768", wantErr: true},
		{value: "768M", wantErr: true},
		{value: "768mi", wantErr: true},
		{value: "Mi", wantErr: true},
		{value: "", wantErr: true},
	}
	checkLimits(t, "parseMemory", parseMemory, tests)
}

func checkLimits(t *testing.T, name string, parse func(string) (measure.Limit, error), tests []struct {
	value   string
	want    int64
	wantErr bool
}) {
	t.Helper()
	for _, tt := range tests {
		t.Run(tt.value, func(t *testing.T) {
			got, err := parse(tt.value)
			if (err != nil) != tt.wantErr {
				t.Fatalf("%s(%q) error = %v, wantErr %v", name, tt.value, err, tt.wantErr)
			}
			if want := (measure.Limit{Specified: !tt.wantErr, Value: tt.want}); got != want {
				t.Errorf("%s(%q) = %+v, want %+v", name, tt.value, got, want)
			}
		})
	}
}

func TestFormatLimits(t *testing.T) {
	limit := func(value int64) measure.Limit { return measure.Limit{Specified: true, Value: value} }
	tests := []struct {
		name, got, want string
	}{
		{name: "cpu not specified", got: formatCPU(measure.Limit{}), want: "not specified"},
		{name: "cpu none", got: formatCPU(limit(0)), want: "none"},
		{name: "cpu", got: formatCPU(limit(1500)), want: "1500m"},
		{name: "memory not specified", got: formatMemory(measure.Limit{}), want: "not specified"},
		{name: "memory none", got: formatMemory(limit(0)), want: "none"},
		{name: "mebibytes", got: formatMemory(limit(768 << 20)), want: "768Mi"},
		{name: "gibibytes", got: formatMemory(limit(2 << 30)), want: "2Gi"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.got != tt.want {
				t.Errorf("got %q, want %q", tt.got, tt.want)
			}
		})
	}
}
