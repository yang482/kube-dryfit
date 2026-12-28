package measure

// Limit은 자원 제한 하나의 입력이다.
type Limit struct {
	// Specified는 옵션을 생략하지 않았음을 뜻한다. 제한 없음(none)을 명시한 경우도 참이다.
	Specified bool
	// Value가 0이면 제한하지 않는다.
	Value int64
}

// Limits는 컨테이너에 요청할 자원 제한이다.
type Limits struct {
	MilliCPU    Limit
	MemoryBytes Limit
}

// AppliedLimits는 런타임이 컨테이너 설정에 기록한 제한이다. 0은 제한 없음을 뜻한다.
type AppliedLimits struct {
	NanoCPU     int64
	MemoryBytes int64
	// MemorySwapBytes는 메모리와 스왑을 합친 한도다.
	MemorySwapBytes int64
}

const nanoPerMilli = 1_000_000

func (l Limits) cpuMatches(applied AppliedLimits) bool {
	return applied.NanoCPU == l.MilliCPU.Value*nanoPerMilli
}

// memoryMatches는 스왑을 쓰지 않도록 합산 한도도 메모리 제한과 같은지 확인한다.
func (l Limits) memoryMatches(applied AppliedLimits) bool {
	want := l.MemoryBytes.Value
	return applied.MemoryBytes == want && (want == 0 || applied.MemorySwapBytes == want)
}
