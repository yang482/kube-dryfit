package output

import (
	"regexp"
	"slices"
	"testing"

	"github.com/yang482/kube-dryfit/internal/recommend"
)

var placeholder = regexp.MustCompile(`\{\w+\}`)

var verb = regexp.MustCompile(`%(\[\d+\])?(\.\d+)?[a-z]`)

func TestCatalogsMatch(t *testing.T) {
	english := catalogs[English]
	for language, catalog := range catalogs {
		if len(catalog.text) != int(keyCount) {
			t.Errorf("%s has %d messages, want %d", language, len(catalog.text), keyCount)
		}
		for k := range keyCount {
			text := catalog.text[k]
			if text == "" {
				t.Errorf("%s message %d is missing", language, k)
			}
			if got, want := verb.FindAllString(text, -1), verb.FindAllString(english.text[k], -1); !slices.Equal(got, want) {
				t.Errorf("%s message %d uses %q, want %q", language, k, got, want)
			}
		}

		if len(catalog.reasons) != len(recommend.Reasons()) {
			t.Errorf("%s has %d reasons, want %d", language, len(catalog.reasons), len(recommend.Reasons()))
		}
		seen := map[string]bool{}
		for _, reason := range recommend.Reasons() {
			text := catalog.reasons[reason]
			if text == "" || seen[text] {
				t.Errorf("%s reason %q is missing or duplicated", language, reason)
			}
			seen[text] = true
			if got, want := placeholder.FindAllString(text, -1), placeholder.FindAllString(english.reasons[reason], -1); !slices.Equal(got, want) {
				t.Errorf("%s reason %q uses %q, want %q", language, reason, got, want)
			}
		}
	}
}

func TestParseLanguage(t *testing.T) {
	for _, value := range []string{"en", "ko"} {
		if got, err := ParseLanguage(value); err != nil || string(got) != value {
			t.Errorf("ParseLanguage(%q) = %q, %v", value, got, err)
		}
	}
	for _, value := range []string{"", "EN", "ja"} {
		if _, err := ParseLanguage(value); err == nil {
			t.Errorf("ParseLanguage(%q) error = nil, want an error", value)
		}
	}
}
