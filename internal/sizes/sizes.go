// Package sizes reads the sizes RWS writes: a whole number and a unit, 512M, 2G, 1T.
package sizes

import (
	"regexp"
	"strconv"
)

var (
	form = regexp.MustCompile(`^([1-9][0-9]{0,6})([MGT])$`)
	mib  = map[string]int64{"M": 1, "G": 1024, "T": 1024 * 1024}
)

// MiB is the size as a number of MiB; false when it is not a size.
func MiB(s string) (int64, bool) {
	m := form.FindStringSubmatch(s)
	if m == nil {
		return 0, false
	}
	n, err := strconv.ParseInt(m[1], 10, 64)
	return n * mib[m[2]], err == nil
}

// Equal says whether two sizes are the same amount: 1024M is 1G.
func Equal(a, b string) bool {
	if a == b {
		return true
	}
	x, okX := MiB(a)
	y, okY := MiB(b)
	return okX && okY && x == y
}

// Less says whether a is a smaller amount than b; false when either is not a size.
func Less(a, b string) bool {
	x, okX := MiB(a)
	y, okY := MiB(b)
	return okX && okY && x < y
}
