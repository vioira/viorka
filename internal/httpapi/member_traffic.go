package httpapi

import (
	"errors"
	"net/http"
	"net/url"

	"github.com/vioira/viorka/internal/subscription"
)

// Parse the raw query so malformed escapes and duplicate parameters cannot be
// silently dropped. Date and range validation uses the server's snapshot clock.
func memberTrafficQuery(r *http.Request) (subscription.MemberTrafficQuery, error) {
	var q subscription.MemberTrafficQuery
	values, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return q, subscription.ErrInvalid
	}
	for key, v := range values {
		if len(v) != 1 || v[0] == "" {
			return q, subscription.ErrInvalid
		}
		switch key {
		case "kind":
			q.Kind = v[0]
		case "granularity":
			q.Granularity = v[0]
		case "tz":
			q.TZ = v[0]
		case "range":
			q.Range = v[0]
		case "month":
			q.Month = v[0]
		case "date":
			q.Date = v[0]
		default:
			return q, subscription.ErrInvalid
		}
	}
	return q, nil
}

func (a *api) writeMemberTraffic(w http.ResponseWriter, r *http.Request, out subscription.MemberTraffic, err error) {
	switch {
	case err == nil:
		writeJSON(w, http.StatusOK, out)
	case errors.Is(err, subscription.ErrInvalid):
		fail(w, 400, "invalid_range", "流量查询参数无效，请检查额度类型、时区和可查日期。")
	case r.PathValue("token") != "":
		a.publicSubscriptionProblem(w, r, err)
	default:
		memberProblem(w, err)
	}
}
