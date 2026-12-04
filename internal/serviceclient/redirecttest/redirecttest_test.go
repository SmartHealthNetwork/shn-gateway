package redirecttest

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

// recorder is a testing.TB that keeps the failures it is told of.
type recorder struct {
	testing.TB
	errs []string
}

func (r *recorder) Helper() {}
func (r *recorder) Errorf(format string, args ...any) {
	r.errs = append(r.errs, fmt.Sprintf(format, args...))
}

// The fixture can fail: a client that follows a cross-origin 303 or 301 sends
// the holder assertion on to the other origin (Go's client keeps custom
// headers across hosts), and NotFollowed says so, naming the assertion. A
// client that follows nothing passes.
func TestNotFollowedCatchesAFollowedAssertion(t *testing.T) {
	for _, c := range Cases() {
		if c.Kind != CrossOrigin {
			continue
		}
		t.Run(c.Name, func(t *testing.T) {
			f := Serve(t, c)
			req, err := http.NewRequest(http.MethodPut, f.URL+"/register/payer-a/capabilities", strings.NewReader(`{}`))
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set(HolderAssertionHeader, "assertion")
			resp, err := f.Client.Do(req) // a plain client: follows
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			rec := &recorder{TB: t}
			f.NotFollowed(rec)
			if !strings.Contains(strings.Join(rec.errs, "\n"), "a holder assertion reached the redirect's target 1 times") {
				t.Fatalf("a followed %d went unnoticed: %q", c.Code, rec.errs)
			}

			g := Serve(t, c)
			noFollow := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
			req, _ = http.NewRequest(http.MethodPut, g.URL+"/register/payer-a/capabilities", strings.NewReader(`{}`))
			req.Header.Set(HolderAssertionHeader, "assertion")
			resp, err = noFollow.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			rec = &recorder{TB: t}
			g.NotFollowed(rec)
			if len(rec.errs) != 0 {
				t.Fatalf("a client that followed nothing failed: %q", rec.errs)
			}
		})
	}
}

// Every client's rows include the redirects a following client turns into a
// GET that still carries the holder assertion, cross-origin: a 303 and a 301,
// beside the 307 and 308 that keep the method.
func TestCasesIncludeTheMethodChangingRedirects(t *testing.T) {
	want := map[int]bool{http.StatusSeeOther: false, http.StatusMovedPermanently: false, http.StatusTemporaryRedirect: false, http.StatusPermanentRedirect: false}
	for _, c := range Cases() {
		if _, ok := want[c.Code]; ok && c.Kind == CrossOrigin {
			want[c.Code] = true
		}
	}
	for code, seen := range want {
		if !seen {
			t.Errorf("no cross-origin %d among the rows", code)
		}
	}
}
