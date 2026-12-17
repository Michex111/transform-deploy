package api

import (
	"encoding/base64"
	"strconv"
	"strings"
)

const (
	defaultLimit = 50
	maxLimit     = 100
)

// pageLimit clamps the requested page size. It returns int32 because that is
// what the queries take; the clamp (at most 100) makes the conversion safe.
func pageLimit(p *int) int32 {
	if p == nil || *p < 1 {
		return defaultLimit
	}
	return int32(min(*p, maxLimit)) //nolint:gosec // G115: clamped to maxLimit just above
}

// encodeCursor and decodeCursor wrap the sort key of the last item. Cursors are
// opaque to clients and only ever compared as keys, never interpolated into SQL.
func encodeCursor(key string) *string {
	s := base64.RawURLEncoding.EncodeToString([]byte(key))
	return &s
}

func decodeCursor(c *string) (string, *Error) {
	if c == nil || *c == "" {
		return "", nil
	}
	b, err := base64.RawURLEncoding.DecodeString(*c)
	if err != nil || len(b) > 300 {
		return "", errBadRequest("bad_cursor", "the cursor is not valid")
	}
	return string(b), nil
}

func decodeIntCursor(c *string) (int64, *Error) {
	s, e := decodeCursor(c)
	if e != nil || s == "" {
		return 0, e
	}
	n, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	if err != nil || n < 0 {
		return 0, errBadRequest("bad_cursor", "the cursor is not valid")
	}
	return n, nil
}
