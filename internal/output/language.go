package output

import "fmt"

// Language는 결과와 안내에 쓰는 언어다.
type Language string

const (
	English Language = "en"
	Korean  Language = "ko"
)

// ParseLanguage는 지원하는 언어인지 확인한다.
func ParseLanguage(value string) (Language, error) {
	language := Language(value)
	if _, ok := catalogs[language]; !ok {
		return "", fmt.Errorf("use %s or %s", English, Korean)
	}
	return language, nil
}
