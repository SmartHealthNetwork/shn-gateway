//go:build !shn_coreonly

// workstream_pa_cds_services.go — choosing the payer's CDS service for a CDS Hooks request.
//
// The request's hook is the participant's own clinical event and is never
// changed. The payer gateway reads the payer's CDS service listing
// ({CDS base}/cds-services) and sends the request to the one service whose
// hook is the request's hook. PAYER_DAVINCI_CRD_SERVICE_ID and
// PAYER_DAVINCI_DISPATCH_SERVICE_ID optionally name the service instead; the
// named service must still be listed for the request's hook.
package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/SmartHealthNetwork/shn-gateway/connectors/smartauth"
	"github.com/SmartHealthNetwork/shn-gateway/engine/relay"
	"github.com/SmartHealthNetwork/shn-gateway/internal/cdslisting"
	"github.com/SmartHealthNetwork/shn-gateway/internal/endpointcert"
)

// CDSService is one entry of a CDS service listing, as
// readCDSServiceListing reads it. Its tags write one; a listing is never
// read through them.
type CDSService struct {
	ID   string `json:"id"`
	Hook string `json:"hook"`
}

// cdsServiceListing caches the payer's listing. A listing younger than
// cdsServiceListingTTL is used as is; an older one is read again. One read
// runs at a time and nobody holds the lock while it runs: requests that still
// have a listing younger than cdsServiceListingMaxAge use it meanwhile, and
// requests without one wait for the read. A failed read keeps the last listing
// (up to cdsServiceListingMaxAge) and is remembered for
// cdsServiceListingRetryAfter.
type cdsServiceListing struct {
	mu       sync.Mutex
	services []CDSService
	read     time.Time
	failed   time.Time
	err      error
	// errClass is err's class (BackendErrorClasses), which a request answered
	// with the remembered failure records as its own backend.
	errClass string
	// reading is closed when the read in progress ends; nil when none runs.
	reading chan struct{}
	// joined, when set, is called each time a request starts waiting for the
	// read in progress.
	joined func()
}

// cdsServiceListingTTL is how long a payer's CDS service listing is reused
// before it is read again.
const cdsServiceListingTTL = 5 * time.Minute

// cdsServiceListingTimeout bounds one read of the listing.
const cdsServiceListingTimeout = 10 * time.Second

// cdsServiceListingRetryAfter is how long a failed read of the listing is
// remembered: requests in that window are not answered by another read (they
// use the last listing read, or are refused when there is none), and the
// first request after it reads the listing again.
const cdsServiceListingRetryAfter = 5 * time.Second

// cdsServiceListingMaxAge bounds how old a listing may be and still be used
// when it cannot be read again. Past it, requests are refused until the
// listing is read.
const cdsServiceListingMaxAge = time.Hour

// crdLegHooks are the hooks each CRD leg carries: an ordering hook on the
// order-select leg, the dispatch hook on the order-dispatch leg.
var crdLegHooks = map[string][]string{
	"crd-order-select":   {"order-select", "order-sign"},
	"crd-order-dispatch": {"order-dispatch"},
}

// DiscoverCDSServices reads a CDS service listing from base + "/cds-services".
// A non-2xx answer, an unreadable body or a listing without a services array
// is an error; an entry without an id or a hook is an error too. headers are
// the partner's fixed request headers (WithBackendHeaders), nil for none; a
// redirect to another origin carries none of them.
func DiscoverCDSServices(ctx context.Context, client *http.Client, base string, headers http.Header) ([]CDSService, error) {
	ctx, cancel := context.WithTimeout(ctx, cdsServiceListingTimeout)
	defer cancel()
	url := base + "/cds-services"
	client = smartauth.ParticipantClientWith(client, headers)
	refreshCtx, refresh := smartauth.WithCredentialRefreshObservation(ctx)
	refreshCtx, redirects := smartauth.WithRedirectObservation(refreshCtx)
	req, err := http.NewRequestWithContext(refreshCtx, http.MethodGet, url, nil)
	if err != nil {
		return nil, fmt.Errorf("engine: build GET %s: %w", url, err)
	}
	req.Header.Set("Accept", "application/json")
	for k, v := range headers {
		req.Header[k] = append([]string(nil), v...)
	}
	x := exchangeOf(ctx)
	var started time.Time
	if x != nil {
		started = x.clock()
	}
	resp, err := client.Do(req)
	x.resent(refresh.Resends())
	x.redirected(redirects.Hops())
	// The response is the system's own 3xx; a token endpoint's downgrade has
	// none, and fails as any token failure does, below.
	if err != nil && errors.Is(err, smartauth.ErrCleartextRedirect) && resp != nil {
		// Redirected from https to http: the hop was not sent, and the read
		// fails on the system's 3xx.
		class := backendClass(resp.StatusCode, nil)
		x.read(resp.StatusCode, x.since(x.clock, started), class)
		return nil, listingFailed(class, fmt.Errorf("engine: GET %s: %w", url, err))
	}
	if err != nil {
		class := callEndedClass(ctx, backendClass(0, err))
		x.read(0, x.since(x.clock, started), class)
		return nil, listingFailed(class, fmt.Errorf("engine: GET %s: %w", url, err))
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, cdslisting.MaxBody))
	if err != nil {
		class := callEndedClass(ctx, bodyReadClass(err))
		x.read(resp.StatusCode, x.since(x.clock, started), class)
		return nil, listingFailed(class, fmt.Errorf("engine: read %s: %w", url, err))
	}
	class := backendClass(resp.StatusCode, nil)
	x.read(resp.StatusCode, x.since(x.clock, started), class)
	if resp.StatusCode/100 != 2 {
		return nil, listingFailed(class, fmt.Errorf("engine: GET %s returned %s", url, resp.Status))
	}
	services, err := readCDSServiceListing(body)
	if err != nil {
		x.malformed()
		return nil, listingFailed(BackendMalformed, fmt.Errorf("engine: %s: %w", url, err))
	}
	return services, nil
}

// listingFailure is a failed read of the CDS service listing with the class
// (BackendErrorClasses) its read was recorded with. Its text is the
// failure's own.
type listingFailure struct {
	class string
	err   error
}

func (f *listingFailure) Error() string { return f.err.Error() }
func (f *listingFailure) Unwrap() error { return f.err }

func listingFailed(class string, err error) error {
	return &listingFailure{class: class, err: err}
}

// listingFailureClass is the class a failed listing read was recorded with,
// or "" for a failure no read recorded (a request that could not be built).
func listingFailureClass(err error) string {
	var f *listingFailure
	if errors.As(err, &f) {
		return f.class
	}
	return ""
}

// readCDSServiceListing reads a discovery document's services by the
// gateway's one rule for a listing (cdslisting.Read), which the payer's
// connectivity check reads by too.
func readCDSServiceListing(body []byte) ([]CDSService, error) {
	read, err := cdslisting.Read(body)
	if err != nil {
		return nil, err
	}
	services := make([]CDSService, len(read))
	for i, s := range read {
		services[i] = CDSService(s)
	}
	return services, nil
}

// PrimeCDSServices stores a listing read elsewhere (at boot) so the first
// request does not read it again.
func (n *nativeResponder) PrimeCDSServices(services []CDSService) {
	c := &n.paNative().cds
	c.mu.Lock()
	defer c.mu.Unlock()
	c.services = slices.Clone(services)
	c.read = n.clock()
	c.failed, c.err, c.errClass = time.Time{}, nil, ""
}

func (n *nativeResponder) cdsServices(ctx context.Context) ([]CDSService, error) {
	c := &n.paNative().cds
	for {
		c.mu.Lock()
		now := n.clock()
		held := !c.read.IsZero()
		if held && now.Sub(c.read) < cdsServiceListingTTL {
			services := c.services
			c.mu.Unlock()
			return services, nil
		}
		usable := held && now.Sub(c.read) < cdsServiceListingMaxAge
		services := c.services
		if c.err != nil && now.Sub(c.failed) < cdsServiceListingRetryAfter {
			err, class := c.err, c.errClass
			c.mu.Unlock()
			if usable {
				return services, nil
			}
			// Answered with another request's failed read, made for it as
			// much as for that one: its exchange is the system's failure too.
			// A failure no read recorded is this gateway's own, as it was for
			// the request that met it.
			if class != "" {
				exchangeOf(ctx).readOfAnother(class)
			}
			return nil, err
		}
		if reading := c.reading; reading != nil {
			joined := c.joined
			c.mu.Unlock()
			if usable {
				return services, nil
			}
			if joined != nil {
				joined()
			}
			select {
			case <-reading:
				continue
			case <-ctx.Done():
				exchangeOf(ctx).endedWaiting()
				return nil, ctx.Err()
			}
		}
		reading := make(chan struct{})
		c.reading = reading
		c.mu.Unlock()
		return n.readCDSServices(ctx, reading)
	}
}

// readCDSServices performs the one read in progress and publishes its result.
// The read is not tied to the lifetime of the request that started it: other
// requests may be waiting for it (it is bounded by cdsServiceListingTimeout).
func (n *nativeResponder) readCDSServices(ctx context.Context, reading chan struct{}) ([]CDSService, error) {
	c := &n.paNative().cds
	services, err := DiscoverCDSServices(endpointcert.WithTag(context.WithoutCancel(ctx), endpointcert.Of(endpointcert.CDS)), n.cdsHTTPClient(), n.paNative().cdsBaseURL, n.backendHeaders)
	c.mu.Lock()
	defer c.mu.Unlock()
	defer close(reading)
	c.reading = nil
	now := n.clock()
	if err != nil {
		c.failed, c.err, c.errClass = now, err, listingFailureClass(err)
		if !c.read.IsZero() && now.Sub(c.read) < cdsServiceListingMaxAge {
			log.Printf("gateway: payer CDS service listing could not be read again (%v); using the listing read at %s", err, c.read.UTC().Format(time.RFC3339))
			return c.services, nil
		}
		return nil, err
	}
	c.services, c.read = services, now
	c.failed, c.err, c.errClass = time.Time{}, nil, ""
	return services, nil
}

// serviceOverride is the configured service id for leg ("" when none).
func (n *nativeResponder) serviceOverride(leg string) string {
	pa := n.paNative()
	if leg == "crd-order-dispatch" {
		return pa.crdDispatchServiceID
	}
	return pa.crdServiceID
}

// offeredHooksRefusal is the payer gateway's own refusal of a hook the payer
// does not serve on this leg: 422 with the hooks it does serve.
func offeredHooksRefusal(msg string, offered []string) (LegResult, error) {
	if offered == nil {
		offered = []string{}
	}
	body, err := json.Marshal(struct {
		Error   string   `json:"error"`
		Offered []string `json:"offered"`
	}{msg, offered})
	if err != nil {
		return LegResult{}, fmt.Errorf("engine: encode hook refusal: %w", err)
	}
	p, err := relay.Authored(relay.BuilderGatewayRefusal, body, "application/json")
	if err != nil {
		return LegResult{}, fmt.Errorf("engine: seal hook refusal: %w", err)
	}
	return LegResult{Status: http.StatusUnprocessableEntity, Message: msg, Response: p}, nil
}

// selectCRDService returns the payer's CDS service id for the CDS Hooks
// request in on leg. A refusal (nothing is sent to the payer) comes back as a
// LegResult with a Status:
//
//   - 400 when the request names no hook, or a hook this leg does not carry;
//   - 502 when the payer's service listing cannot be read;
//   - 422 with the payer's offered hooks when no listed service is for the
//     hook, or when the configured service is not listed or is for another
//     hook;
//   - 422 when several listed services are for the hook and none is
//     configured.
func (n *nativeResponder) selectCRDService(ctx context.Context, leg string, in relay.Body) (string, LegResult, error) {
	var req struct {
		Hook string `json:"hook"`
	}
	if err := relay.Decode(in, &req); err != nil {
		return "", LegResult{Status: http.StatusBadRequest, Message: "parse cds request failed"}, nil
	}
	if req.Hook == "" {
		return "", LegResult{Status: http.StatusBadRequest, Message: "CDS Hooks request names no hook"}, nil
	}
	if !slices.Contains(crdLegHooks[leg], req.Hook) {
		return "", LegResult{Status: http.StatusBadRequest, Message: fmt.Sprintf("hook %s is not carried on %s", req.Hook, leg)}, nil
	}
	services, err := n.cdsServices(ctx)
	if err != nil {
		return "", LegResult{Status: http.StatusBadGateway, Message: "payer CDS service listing unavailable"}, nil
	}
	var offered, matches []string
	hookOf := map[string]string{}
	for _, s := range services {
		if !slices.Contains(offered, s.Hook) {
			offered = append(offered, s.Hook)
		}
		if _, seen := hookOf[s.ID]; !seen {
			hookOf[s.ID] = s.Hook
		}
		if s.Hook == req.Hook {
			matches = append(matches, s.ID)
		}
	}
	if id := n.serviceOverride(leg); id != "" {
		hook, listed := hookOf[id]
		switch {
		case !listed:
			lr, err := offeredHooksRefusal(fmt.Sprintf("payer offers no CDS service %s", id), offered)
			return "", lr, err
		case hook != req.Hook:
			lr, err := offeredHooksRefusal(fmt.Sprintf("payer CDS service %s is for hook %s, not %s", id, hook, req.Hook), []string{hook})
			return "", lr, err
		}
		return id, LegResult{}, nil
	}
	switch len(matches) {
	case 1:
		return matches[0], LegResult{}, nil
	case 0:
		lr, err := offeredHooksRefusal("payer offers no CDS service for hook "+req.Hook, offered)
		return "", lr, err
	default:
		return "", LegResult{Status: http.StatusUnprocessableEntity, Message: "payer offers several CDS services for hook " + req.Hook}, nil
	}
}
