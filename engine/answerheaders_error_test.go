package engine

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
)

// The network's own 503s keep their own Retry-After: the Authorization
// Framework's on its limit, and the recipient's gateway's attested wait when
// it took no action. Neither is a recipient's answer, so neither states one.
func TestRelayOriginationError_TheNetworksOwn503StatesItsOwnRetryAfter(t *testing.T) {
	notActed := hubRefusal(http.StatusServiceUnavailable, []byte(`{"error":"not yet"}`), "no")
	notActed.notActed, notActed.retryAfter = true, 5
	for name, row := range map[string]struct {
		err  error
		want string
	}{
		"the Framework's limit":          {&authzLimited{retryAfter: "3"}, "3"},
		"the Framework's limit, no wait": {&authzLimited{}, ""},
		"not acted":                      {notActed, "5"},
	} {
		t.Run(name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			if !(&Gateway{}).relayOriginationError(rec, row.err) {
				t.Fatal("not written")
			}
			if rec.Code != http.StatusServiceUnavailable || !slices.Equal(rec.Header().Values("Retry-After"), slices.DeleteFunc([]string{row.want}, func(s string) bool { return s == "" })) {
				t.Fatalf("%d, Retry-After %q, want %q", rec.Code, rec.Header().Values("Retry-After"), row.want)
			}
		})
	}
}
