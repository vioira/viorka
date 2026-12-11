package httpapi

import (
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"

	"github.com/vioira/viorka/internal/auth"
)

// listPage validates the complete query before translating the one-based page to a storage offset.
func listPage(r *http.Request, defaultSize, maximum int, filters ...string) (limit, offset int, err error) {
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return 0, 0, auth.ErrInvalid
	}
	index := 1
	limit = defaultSize
	for key, values := range q {
		if len(values) != 1 {
			return 0, 0, auth.ErrInvalid
		}
		switch key {
		case "pageIndex":
			index, err = strconv.Atoi(values[0])
		case "pageSize":
			limit, err = strconv.Atoi(values[0])
		default:
			if !slices.Contains(filters, key) {
				return 0, 0, auth.ErrInvalid
			}
		}
		if err != nil {
			return 0, 0, auth.ErrInvalid
		}
	}
	if index < 1 || limit < 1 || limit > maximum || index-1 > math.MaxInt/limit {
		return 0, 0, auth.ErrInvalid
	}
	return limit, (index - 1) * limit, nil
}
