package cli

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/yang482/kube-dryfit/internal/measure"
)

const (
	unlimited = "none"

	// docker가 받는 최소 CPU는 0.01개다.
	minMilliCPU = 10
	// docker는 CPU를 10억분의 1개 단위의 int64로 다룬다.
	maxMilliCPU = math.MaxInt64 / 1_000_000

	mebibyte = 1 << 20
	gibibyte = 1 << 30
)

// parseCPU는 0.5 같은 코어 수나 500m을 받는다. 코어 수는 소수점 아래 세 자리까지 쓸 수 있다.
func parseCPU(value string) (measure.Limit, error) {
	if value == unlimited {
		return measure.Limit{Specified: true}, nil
	}

	digits, isMilli := strings.CutSuffix(value, "m")
	if !isMilli {
		cores, fraction, hasFraction := strings.Cut(value, ".")
		if hasFraction && (fraction == "" || len(fraction) > 3) || cores == "" {
			return measure.Limit{}, errors.New("use cores with up to 3 decimal places, millicores such as 500m, or none")
		}
		digits = cores + fraction + strings.Repeat("0", 3-len(fraction))
	}
	milli, err := parseDigits(digits)
	if err != nil {
		return measure.Limit{}, fmt.Errorf("use cores such as 0.5, millicores such as 500m, or none: %w", err)
	}
	if milli < minMilliCPU || milli > maxMilliCPU {
		return measure.Limit{}, fmt.Errorf("must be between %dm and %dm", minMilliCPU, int64(maxMilliCPU))
	}
	return measure.Limit{Specified: true, Value: milli}, nil
}

// parseMemory는 768Mi나 1Gi 같은 정수만 받는다.
func parseMemory(value string) (measure.Limit, error) {
	if value == unlimited {
		return measure.Limit{Specified: true}, nil
	}

	unit := int64(mebibyte)
	digits, found := strings.CutSuffix(value, "Mi")
	if !found {
		unit = gibibyte
		if digits, found = strings.CutSuffix(value, "Gi"); !found {
			return measure.Limit{}, errors.New("use a whole number with Mi or Gi, or none")
		}
	}
	count, err := parseDigits(digits)
	if err != nil {
		return measure.Limit{}, fmt.Errorf("use a whole number with Mi or Gi, or none: %w", err)
	}
	if count == 0 || count > math.MaxInt64/unit {
		return measure.Limit{}, errors.New("is out of range")
	}
	return measure.Limit{Specified: true, Value: count * unit}, nil
}

// parseDigits는 부호나 지수 표기 없이 숫자만 받는다.
func parseDigits(value string) (int64, error) {
	if value == "" || strings.Trim(value, "0123456789") != "" {
		return 0, errors.New("invalid number")
	}
	number, err := strconv.ParseInt(value, 10, 64)
	if err != nil {
		return 0, errors.New("number is out of range")
	}
	return number, nil
}

func formatCPU(limit measure.Limit) string {
	return formatLimit(limit, strconv.FormatInt(limit.Value, 10)+"m")
}

func formatMemory(limit measure.Limit) string {
	if limit.Value%gibibyte == 0 {
		return formatLimit(limit, strconv.FormatInt(limit.Value/gibibyte, 10)+"Gi")
	}
	return formatLimit(limit, strconv.FormatInt(limit.Value/mebibyte, 10)+"Mi")
}

func formatLimit(limit measure.Limit, value string) string {
	switch {
	case !limit.Specified:
		return "not specified"
	case limit.Value == 0:
		return unlimited
	default:
		return value
	}
}
