package store

import (
	"strconv"
	"strings"
)

// sourceHandleMaxDigits bounds a handle's base-36 digits
// (SOURCE_HANDLE_MAX_DIGITS, pinned in the upstream surface 2b plan).
const sourceHandleMaxDigits = 10

// SourceHandle is a source's handle: "s" and its id in base 36.
func SourceHandle(id int64) string { return "s" + strconv.FormatInt(id, 36) }

// ParseSourceHandle reads a handle in canonical form only: "s", then 1-10
// lowercase base-36 digits with no leading zero, naming an id above 0.
func ParseSourceHandle(h string) (int64, bool) {
	d, ok := strings.CutPrefix(h, "s")
	if !ok || d == "" || len(d) > sourceHandleMaxDigits || d[0] == '0' {
		return 0, false
	}
	for i := 0; i < len(d); i++ {
		if c := d[i]; !(c >= '0' && c <= '9' || c >= 'a' && c <= 'z') {
			return 0, false
		}
	}
	id, err := strconv.ParseInt(d, 36, 64)
	return id, err == nil && id > 0
}
