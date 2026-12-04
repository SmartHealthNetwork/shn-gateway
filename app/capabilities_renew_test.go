//go:build !shn_coreonly

package app

import (
	"context"
	"encoding/json"
	"io"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	shnsdk "github.com/SmartHealthNetwork/shn-sdk"
)

// Every role declares the token claims the pinned SDK understands, custodian
// among them, and sends them; a registrar that predates the field, and answers
// without it, has the declaration stored as before.
func TestDeclareCapabilities_EveryRoleDeclaresTheSDKsTokenClaims(t *testing.T) {
	for _, role := range []string{"payer", "provider", "facility", "phg"} {
		t.Run(role, func(t *testing.T) {
			d := capabilityDeclaration(config{Role: role})
			if !slices.Equal(d.TokenClaims, shnsdk.SupportedTokenClaims()) || !slices.Contains(d.TokenClaims, shnsdk.TokenClaimCustodian) {
				t.Fatalf("declares token claims %#v, want the SDK's %#v", d.TokenClaims, shnsdk.SupportedTokenClaims())
			}
			url, _, last := capabilitiesRegistrar(t, http.StatusOK)
			cell := &declarationCell{}
			declareCapabilities(t.Context(), registrarTestClient(), url, capabilitiesIdentity(t), d, time.Millisecond, cell)
			if got := last().TokenClaims; !slices.Equal(got, d.TokenClaims) {
				t.Fatalf("sent token claims %#v, want %#v", got, d.TokenClaims)
			}
			if got := cell.Check(t.Context()); got.LastSuccess == "" {
				t.Fatalf("check %+v, want stored", got)
			}
		})
	}

	older := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]json.RawMessage
		raw, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(raw, &body); err != nil {
			t.Errorf("declaration body: %v", err)
		}
		if _, ok := body["tokenClaims"]; !ok {
			t.Error("the declaration carries no tokenClaims")
		}
		delete(body, "tokenClaims")
		_ = json.NewEncoder(w).Encode(body)
	}))
	t.Cleanup(older.Close)
	cell := &declarationCell{}
	declareCapabilities(t.Context(), registrarTestClient(), older.URL, capabilitiesIdentity(t), capabilityDeclaration(config{Role: "payer"}), time.Millisecond, cell)
	if got := cell.Check(t.Context()); got.LastSuccess == "" {
		t.Fatalf("a registrar that predates tokenClaims: check %+v, want stored", got)
	}
}

// fakeRenewals is renewCapabilities' timer, driven by the test: each wait it
// is asked for is sent on waits, and a renewal fires when the test sends on
// fire.
type fakeRenewals struct {
	waits chan time.Duration
	fire  chan time.Time
}

func newFakeRenewals() *fakeRenewals {
	return &fakeRenewals{waits: make(chan time.Duration, 16), fire: make(chan time.Time)}
}

func (f *fakeRenewals) after(d time.Duration) <-chan time.Time {
	f.waits <- d
	return f.fire
}

func (f *fakeRenewals) nextWait(t *testing.T) time.Duration {
	t.Helper()
	select {
	case d := <-f.waits:
		return d
	case <-time.After(5 * time.Second):
		t.Fatal("renewCapabilities asked for no wait")
		return 0
	}
}

// waitFor polls cond until it holds or 5 s pass.
func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(time.Millisecond)
	}
}

// jitters returns js in turn, the last repeating.
func jitters(js ...float64) func() float64 {
	var i atomic.Int32
	return func() float64 { return js[min(int(i.Add(1))-1, len(js)-1)] }
}

// A running gateway declares at once and again at each renewal, each wait the
// interval moved by that renewal's jitter, and stops with its context.
func TestRenewCapabilities_DeclaresAgainEachRenewal(t *testing.T) {
	url, puts, _ := capabilitiesRegistrar(t, http.StatusOK)
	timer := newFakeRenewals()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		renewCapabilities(ctx, registrarTestClient(), url, capabilitiesIdentity(t), capabilityDeclaration(config{Role: "payer"}), time.Millisecond, &declarationCell{}, declareCapabilitiesRenewEvery, jitters(-1, 0, 0.5), timer.after)
	}()
	for i, want := range []time.Duration{
		renewalWait(declareCapabilitiesRenewEvery, -1),
		declareCapabilitiesRenewEvery,
		renewalWait(declareCapabilitiesRenewEvery, 0.5),
	} {
		if got := timer.nextWait(t); got != want {
			t.Fatalf("renewal %d waits %s, want %s", i, got, want)
		}
		waitFor(t, "a declaration", func() bool { return puts.Load() == int32(i+1) })
		timer.fire <- time.Time{}
	}
	if got := timer.nextWait(t); got != renewalWait(declareCapabilitiesRenewEvery, 0.5) {
		t.Fatalf("the fourth renewal waits %s", got)
	}
	waitFor(t, "the fourth declaration", func() bool { return puts.Load() == 4 })
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("renewCapabilities did not stop with its context")
	}
	if n := puts.Load(); n != 4 {
		t.Fatalf("%d declarations after it stopped, want 4", n)
	}
}

// A round that cannot store its declaration retries inside its interval and
// stops when the next renewal is due; that round starts over and stores it
// once the registrar takes it. The failure is the /health check's lastError,
// never a stop.
func TestRenewCapabilities_AFailingRoundStopsAtTheNextRenewal(t *testing.T) {
	var status, puts atomic.Int32
	status.Store(http.StatusServiceUnavailable)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		puts.Add(1)
		w.WriteHeader(int(status.Load()))
		_, _ = w.Write(raw)
	}))
	t.Cleanup(srv.Close)
	timer := newFakeRenewals()
	cell := &declarationCell{}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	defer func() { cancel(); <-done }()
	go func() {
		defer close(done)
		renewCapabilities(ctx, registrarTestClient(), srv.URL, capabilitiesIdentity(t), shnsdk.CapabilityDeclaration{Legs: []string{}}, time.Millisecond, cell, declareCapabilitiesRenewEvery, jitters(0), timer.after)
	}()
	timer.nextWait(t)
	waitFor(t, "retries inside the interval", func() bool { return puts.Load() >= 3 })
	if got := cell.Check(t.Context()); got.LastError != declarationFailing || got.Status != "ok" {
		t.Fatalf("check %+v, want ok with lastError %q", got, declarationFailing)
	}
	select {
	case <-done:
		t.Fatal("a failing renewal stopped renewCapabilities")
	default:
	}

	timer.fire <- time.Time{}
	// renewCapabilities joins the old round before it starts the next and asks
	// for the next wait, so from here every declaration is the new round's: the
	// registrar takes one only now, and the new round must be the one storing it.
	timer.nextWait(t)
	status.Store(http.StatusOK)
	waitFor(t, "the next round to store it", func() bool { return cell.Check(t.Context()).LastSuccess != "" })
	stored := puts.Load()
	time.Sleep(20 * time.Millisecond)
	if n := puts.Load(); n != stored {
		t.Fatalf("%d declarations after it was stored, want %d: a stored round sends nothing more until the next renewal", n, stored)
	}
}

// Each renewal's wait is the interval within ±10%, whatever the draw, and
// draws spread the waits across that band, so a fleet does not renew in step.
func TestRenewalWait_StaysInsideItsBound(t *testing.T) {
	every := declareCapabilitiesRenewEvery
	lo, hi := every-every/10, every+every/10
	for _, j := range []float64{-1, -0.5, 0, 0.5, 0.999999, -3, 3} {
		if got := renewalWait(every, j); got < lo || got > hi {
			t.Errorf("renewalWait(%s, %v) = %s, outside [%s, %s]", every, j, got, lo, hi)
		}
	}
	if got := renewalWait(every, 0); got != every {
		t.Errorf("no jitter waits %s, want %s", got, every)
	}
	r := rand.New(rand.NewPCG(4629, 1))
	least, most := hi, lo
	for range 10000 {
		j := jitterFrom(r.Float64())
		if j < -1 || j >= 1 {
			t.Fatalf("jitter %v outside [-1, 1)", j)
		}
		w := renewalWait(every, j)
		if w < lo || w > hi {
			t.Fatalf("a renewal waits %s, outside [%s, %s]", w, lo, hi)
		}
		least, most = min(least, w), max(most, w)
	}
	if least > every-every/20 || most < every+every/20 {
		t.Fatalf("waits span [%s, %s]: the draws do not spread across the band", least, most)
	}
	for range 1000 {
		if j := renewalJitter(); j < -1 || j >= 1 {
			t.Fatalf("renewalJitter() = %v, outside [-1, 1)", j)
		}
	}
}

// A built gateway whose registrar refuses every declaration serves as before:
// /health answers 200, its declaration check ok with the failure as lastError.
func TestBuiltGatewayServesWhileItsDeclarationFails(t *testing.T) {
	f := newShutdownFlush(t)
	feed, err := url.Parse(f.env["REGISTRAR_URL"])
	if err != nil {
		t.Fatal(err)
	}
	var refused atomic.Int32
	proxy := httputil.NewSingleHostReverseProxy(feed)
	registrar := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPut {
			proxy.ServeHTTP(w, r)
			return
		}
		refused.Add(1)
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	t.Cleanup(registrar.Close)
	f.env["REGISTRAR_URL"] = registrar.URL

	b, err := build(t.Context(), f.getenv, io.Discard, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = b.gateway.Close() })
	stop := b.startWorkers(t.Context())
	defer stop()

	waitFor(t, "a refused declaration", func() bool { return refused.Load() > 0 })
	deadline := time.Now().Add(10 * time.Second)
	for {
		rec := httptest.NewRecorder()
		b.handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/health", nil))
		if rec.Code == http.StatusOK && strings.Contains(rec.Body.String(), `"name":"capability-declaration","status":"ok","lastError":"failing"`) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("/health %d: %s", rec.Code, rec.Body)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// A 409 ends its round only: the registrar holds a declaration issued no
// earlier, so the gateway sends nothing more until the next renewal, which
// declares again with a newer one.
func TestRenewCapabilities_AConflictWaitsForTheNextRenewal(t *testing.T) {
	url, puts, _ := capabilitiesRegistrar(t, http.StatusConflict, http.StatusOK)
	timer := newFakeRenewals()
	cell := &declarationCell{}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		renewCapabilities(ctx, registrarTestClient(), url, capabilitiesIdentity(t), shnsdk.CapabilityDeclaration{Legs: []string{}}, time.Millisecond, cell, declareCapabilitiesRenewEvery, jitters(0), timer.after)
	}()
	defer func() { cancel(); <-done }()
	timer.nextWait(t)
	waitFor(t, "the refused declaration", func() bool { return cell.Check(t.Context()).LastError == declarationNotApplied })
	time.Sleep(20 * time.Millisecond)
	if n := puts.Load(); n != 1 {
		t.Fatalf("%d declarations after a 409, want 1 until the next renewal", n)
	}
	timer.fire <- time.Time{}
	timer.nextWait(t)
	waitFor(t, "the next renewal to store it", func() bool { return cell.Check(t.Context()).LastSuccess != "" })
	if n := puts.Load(); n != 2 {
		t.Fatalf("%d declarations, want 2", n)
	}
}
