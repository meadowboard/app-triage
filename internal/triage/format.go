package triage

import (
	"golang.org/x/text/language"
	"golang.org/x/text/message"
	"golang.org/x/text/number"
)

// Percent formats a similarity score from 0 to 1 as a whole percentage
// with the locale's CLDR conventions, such as "92%" in en and "92 %" in cs.
func Percent(locale string, score float32) string {
	tag, err := language.Parse(locale)
	if err != nil {
		tag = language.English
	}
	return message.NewPrinter(tag).Sprint(number.Percent(float64(score), number.MaxFractionDigits(0)))
}
