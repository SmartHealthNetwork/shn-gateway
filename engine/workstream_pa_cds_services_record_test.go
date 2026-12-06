//go:build !shn_coreonly

package engine

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

// listingRecordPayer is a recording level payer whose CRD requests read the
// CDS service listing from base.
func listingRecordPayer(t *testing.T, base *httptest.Server, clock func() time.Time) (*levelPayer, *exchangeRecords, *nativeResponder) {
	t.Helper()
	p, got := newRecordingLevelPayer(t, EnforcementObserve)
	n := NewNativeResponder(base.Client(), base.URL, clock, WithPASStore(p.store))
	n.bindFindingEmitter(p.g.emitFinding)
	p.g.cfg.Responder = n
	return p, got, n
}

// memberReads is the reads of the payer's system of record a CRD request
// makes before it reads the listing: the member's lookup.
const memberReads = 1

// wantListingFailure asserts rec settled as the payer's system's upstream
// error whose backend is a listing failure of class: made by this request
// (its system's status, with the read's latency, counted beside the member's
// lookup), or another request's (status 0 and no latency, and no listing
// call counted).
func wantListingFailure(t *testing.T, name string, rec ExchangeRecord, class string, status, calls int) {
	t.Helper()
	b := rec.Backend
	if rec.Outcome != ExchangeUpstreamError || rec.RefusedBy != "" || rec.Rule != "" {
		t.Errorf("%s: outcome %q by %q on %q, want the system's upstream error", name, rec.Outcome, rec.RefusedBy, rec.Rule)
	}
	if b == nil || b.ErrorClass != class || b.Status != status {
		t.Errorf("%s: backend %+v, want class %q status %d", name, b, class, status)
	} else if (status == 0) != (b.Latency == 0) {
		t.Errorf("%s: backend latency %v with status %d: a read of its own has its latency, another's none", name, b.Latency, status)
	}
	if rec.BackendCalls != calls {
		t.Errorf("%s: %d backend calls, want %d", name, rec.BackendCalls, calls)
	}
}

// A CRD request inside the window a failed listing read is remembered for
// gets that failure without a read of its own: its exchange is the payer
// system's upstream error, as the request that read it is, with the read's
// class, status 0 and no call counted.
func TestCDSListingRecord_ARememberedFailureIsTheSystemsUpstreamError(t *testing.T) {
	for _, tc := range []struct {
		name, class string
		status      int
		answer      func(w http.ResponseWriter)
	}{
		{"unavailable", BackendHTTP5xx, http.StatusServiceUnavailable, func(w http.ResponseWriter) { w.WriteHeader(http.StatusServiceUnavailable) }},
		{"unreadable", BackendMalformed, http.StatusOK, func(w http.ResponseWriter) { _, _ = w.Write([]byte(`{"no":"services"}`)) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var reads atomic.Int32
			// The listing read takes 50 ms of the gateway's clock.
			clock := &testClock{now: fixedClock()}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodGet {
					reads.Add(1)
					clock.Add(50 * time.Millisecond)
					tc.answer(w)
					return
				}
				t.Errorf("a CRD request was forwarded with no listing: %s %s", r.Method, r.URL.Path)
			}))
			t.Cleanup(srv.Close)
			p, got, _ := listingRecordPayer(t, srv, clock.Now)
			p.g.cfg.Clock = clock.Now
			first := p.send(t, "crd-order-select", "", conformantCRD("MBR-COVERED", "72148"))
			wantListingFailure(t, "the request that read it", got.only(t), tc.class, tc.status, memberReads+1)
			second := p.send(t, "crd-order-select", "", conformantCRD("MBR-COVERED", "72148"))
			wantListingFailure(t, "a request inside the window", got.only(t), tc.class, 0, memberReads)
			if second.status != first.status {
				t.Errorf("answers %d then %d", first.status, second.status)
			}
			if n := reads.Load(); n != 1 {
				t.Errorf("listing read %d times, want 1", n)
			}
		})
	}
}

// A CRD request that waited for another request's listing read, which then
// failed, gets that failure: the payer system's upstream error, with no call
// of its own counted.
func TestCDSListingRecord_AWaiterOnAFailedReadIsTheSystemsUpstreamError(t *testing.T) {
	lp := newListingPayer(t)
	release := lp.set(true, true)
	defer release()
	p, got, n := listingRecordPayer(t, lp.srv, fixedClock)
	joined := make(chan struct{}, 1)
	n.paNative().cds.mu.Lock()
	n.paNative().cds.joined = func() { joined <- struct{}{} }
	n.paNative().cds.mu.Unlock()
	reader := make(chan LegResult, 1)
	go func() { reader <- signRequest(t, n) }()
	<-lp.held // the read is open
	go func() { <-joined; release() }()
	p.send(t, "crd-order-select", "", conformantCRD("MBR-COVERED", "72148"))
	wantListingFailure(t, "the waiter", got.only(t), BackendHTTP5xx, 0, memberReads)
	if res := <-reader; res.Status != http.StatusBadGateway {
		t.Fatalf("the reading request: %+v", res)
	}
	if n := lp.readCount(); n != 1 {
		t.Errorf("listing read %d times, want 1", n)
	}
}

// A CRD request whose own request ends while it waits for another request's
// listing read made no call and was refused by nothing: its exchange is
// other, as a call its request's end cut short is.
func TestCDSListingRecord_AWaiterWhoseRequestEndsIsOther(t *testing.T) {
	lp := newListingPayer(t)
	release := lp.set(false, true)
	defer release()
	p, got, n := listingRecordPayer(t, lp.srv, fixedClock)
	joined := make(chan struct{}, 1)
	n.paNative().cds.mu.Lock()
	n.paNative().cds.joined = func() { joined <- struct{}{} }
	n.paNative().cds.mu.Unlock()
	reader := make(chan LegResult, 1)
	go func() { reader <- signRequest(t, n) }()
	<-lp.held // the read is open
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { <-joined; cancel() }()
	p.ctx = ctx
	p.send(t, "crd-order-select", "", conformantCRD("MBR-COVERED", "72148"))
	rec := got.only(t)
	if rec.Outcome != ExchangeOther || rec.RefusedBy != "" || rec.Rule != "" || rec.BackendCalls != memberReads || rec.Backend == nil || rec.Backend.ErrorClass != "" {
		t.Errorf("outcome %q by %q on %q, backend %+v (%d calls); want other, with no listing call", rec.Outcome, rec.RefusedBy, rec.Rule, rec.Backend, rec.BackendCalls)
	}
	release()
	if res := <-reader; res.Status != 0 {
		t.Fatalf("the reading request: %+v", res)
	}
}

// A listing read that could not even be built (a CDS base that does not
// parse) records no read: the request that met it is this gateway's own
// refusal, and so is a request inside the window it is remembered for, never
// the payer's system's upstream error.
func TestCDSListingRecord_AFailureNoReadRecordedStaysTheGatewaysOwn(t *testing.T) {
	p, got := newRecordingLevelPayer(t, EnforcementObserve)
	n := NewNativeResponder(http.DefaultClient, "http://payer example", fixedClock, WithPASStore(p.store))
	n.bindFindingEmitter(p.g.emitFinding)
	p.g.cfg.Responder = n
	for _, name := range []string{"the request that met it", "a request inside the window"} {
		p.send(t, "crd-order-select", "", conformantCRD("MBR-COVERED", "72148"))
		rec := got.only(t)
		if rec.Outcome != ExchangeRefused || rec.RefusedBy != p.g.exchangeParty(DirectionInbound) || rec.Rule != ExchangeOther {
			t.Errorf("%s: outcome %q by %q on %q, want this gateway's own refusal", name, rec.Outcome, rec.RefusedBy, rec.Rule)
		}
		if rec.Backend == nil || rec.Backend.ErrorClass != "" || rec.BackendCalls != memberReads {
			t.Errorf("%s: backend %+v (%d calls), want the member's lookup alone", name, rec.Backend, rec.BackendCalls)
		}
	}
}
