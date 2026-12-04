package files

import "strings"

// CompareNatural compares digit runs as numbers without an integer size limit.
// The original filename breaks ties between spellings of the same number.
func CompareNatural(a, b string) int {
	left, right := a, b
	for len(left) > 0 && len(right) > 0 {
		if digit(left[0]) && digit(right[0]) {
			x, y := digitsEnd(left), digitsEnd(right)
			n, m := strings.TrimLeft(left[:x], "0"), strings.TrimLeft(right[:y], "0")
			if len(n) != len(m) {
				return len(n) - len(m)
			}
			if order := strings.Compare(n, m); order != 0 {
				return order
			}
			left, right = left[x:], right[y:]
			continue
		}
		if left[0] != right[0] {
			return int(left[0]) - int(right[0])
		}
		left, right = left[1:], right[1:]
	}
	if len(left) != len(right) {
		return len(left) - len(right)
	}
	return strings.Compare(a, b)
}

func digit(value byte) bool { return value >= '0' && value <= '9' }

func digitsEnd(value string) int {
	i := 0
	for i < len(value) && digit(value[i]) {
		i++
	}
	return i
}
