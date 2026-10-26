package format

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

// The measurements a page shows are all said the same way: a temperature to two decimal places and a humidity to one. A number with
// more only looks more exact than a sensor is. These take any number (a float32 reading, a float64 from JSON, an int) so a template
// can use them whatever a plugin's data has, and say nothing for what is not a number.

// Temperature is a temperature in Celsius as shown, to a hundredth: "21.10".
func Temperature(v any) string {
	f, ok := number(v)
	if !ok {
		return ""
	}

	return fixed(f, 2)
}

// Fahrenheit is a temperature given in Celsius, shown in Fahrenheit to a hundredth: Fahrenheit(21.1) is "69.98".
func Fahrenheit(v any) string {
	f, ok := number(v)
	if !ok {
		return ""
	}

	return fixed(f*9/5+32, 2)
}

// Humidity is a relative humidity as shown, to a tenth: "36.6".
func Humidity(v any) string {
	f, ok := number(v)
	if !ok {
		return ""
	}

	return fixed(f, 1)
}

// fixed is the number to that many decimal places, never as "-0.0".
func fixed(f float64, places int) string {
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return ""
	}

	text := fmt.Sprintf("%.*f", places, f)
	if strings.Trim(text, "-0.") == "" {
		return strings.TrimPrefix(text, "-")
	}

	return text
}

func number(v any) (float64, bool) {
	switch n := v.(type) {
	case float32:
		// Through the shortest decimal form, so 21.1 is 21.1 and not 21.100000381.
		var f float64

		if _, err := fmt.Sscanf(fmt.Sprint(n), "%g", &f); err != nil {
			return float64(n), true
		}

		return f, true
	case float64:
		return n, true
	case int:
		return float64(n), true
	case int32:
		return float64(n), true
	case int64:
		return float64(n), true
	default:
		return 0, false
	}
}

// Count is a whole number with commas between the thousands, for a counter: Count(1234567) is "1,234,567". A number that is not whole is
// rounded, and anything that is not a number is nothing.
//
// The standard library has nothing for this (fmt has no thousands separator), and it is done by hand here to keep this module free of
// dependencies, which every plugin would otherwise inherit. If the pages are ever to be translated, or numbers shown in other forms
// (other separators, percentages, "1.2k"), this is a good candidate for golang.org/x/text/message instead:
// message.NewPrinter(language.English).Sprintf("%d", n) is the same thing, by locale.
func Count(v any) string {
	var n int64

	switch c := v.(type) {
	case int:
		n = int64(c)
	case int8:
		n = int64(c)
	case int16:
		n = int64(c)
	case int32:
		n = int64(c)
	case int64:
		n = c
	case uint:
		n = int64(c)
	case uint8:
		n = int64(c)
	case uint16:
		n = int64(c)
	case uint32:
		n = int64(c)
	case uint64:
		if c > math.MaxInt64 {
			return ""
		}

		n = int64(c)
	default:
		f, ok := number(v)
		if !ok || math.IsNaN(f) || math.IsInf(f, 0) || math.Abs(f) > math.MaxInt64 {
			return ""
		}

		n = int64(math.Round(f))
	}

	return groupThousands(n)
}

// groupThousands is the integer with a comma before each group of three digits.
func groupThousands(n int64) string {
	digits := strconv.FormatInt(n, 10)
	sign := ""

	if n < 0 {
		sign, digits = "-", digits[1:]
	}

	if len(digits) <= 3 {
		return sign + digits
	}

	var b strings.Builder

	lead := len(digits) % 3
	if lead > 0 {
		b.WriteString(digits[:lead])
	}

	for i := lead; i < len(digits); i += 3 {
		if b.Len() > 0 {
			b.WriteByte(',')
		}

		b.WriteString(digits[i : i+3])
	}

	return sign + b.String()
}
