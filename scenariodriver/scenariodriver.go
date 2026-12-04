package scenariodriver

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/SmartHealthNetwork/shn-gateway/pa/cdexroute"
	shnsdk "github.com/SmartHealthNetwork/shn-sdk"
)

// Config wires a Driver to a running SHN Kit deployment: the Da Vinci ingress it
// authenticates against (UDAP B2B direct bearer), plus the gateway-edge
// surfaces that take no bearer (provider-data origination, patient surface).
// A provider gateway that names its /scenario callers authenticates each
// request to those routes: give HTTP a scenarioauth.Client for an admitted
// caller.
type Config struct {
	IngressURL      string          // host-published Da Vinci ingress, e.g. http://localhost:8091
	IngressBase     string          // config-pinned IngressBaseURL — every minted aud must be under it
	ClientID        string          // registered UDAP B2B client_id (JWT iss)
	Key             *rsa.PrivateKey // RS384 signing key for the direct bearer
	BFFURL          string          // br-provider single-port host base (BFF + FHIR)
	ProviderDataURL string          // provider-data origination gateway base (/scenario/* routes)
	// ConsoleURL is the ops console base (optional).
	//
	// Deprecated: the ops console and its /api/run route are being retired.
	// Drive a provider gateway's /scenario/* routes with
	// RunProviderDataScenario instead. A later minor release removes ConsoleURL.
	ConsoleURL string
	PHGURL     string           // patient surface base (optional)
	HTTP       *http.Client     // nil → http.DefaultClient (signs nothing)
	Now        func() time.Time // nil → time.Now (bearer iat/exp + jti)
}

// Driver drives a live SHN Kit deployment end to end: it mints the same UDAP B2B
// direct bearer a real holder BFF would send, POSTs conformant Da Vinci requests to
// the ingress, and reads back the gateway-edge surfaces (provider-data origination,
// patient-surface) — the transport core the Kit desktop app and its
// scenario runners drive.
type Driver struct {
	cfg Config
}

// New constructs a Driver, defaulting HTTP to http.DefaultClient and Now to
// time.Now when unset.
func New(cfg Config) *Driver {
	if cfg.HTTP == nil {
		cfg.HTTP = http.DefaultClient
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	return &Driver{cfg: cfg}
}

// HTTPResult is a raw HTTP response: the status code, the response's headers
// and the fully-read body. Non-2xx statuses are not errors — callers assert on
// Status themselves. Header is what the gateway answered with, so a caller can
// read a header that states something by structure (X-SHN-Delivered, the media
// type) beside the body.
type HTTPResult struct {
	Status int
	Header http.Header
	Body   []byte
}

// MintDirectBearer mints a UDAP B2B direct bearer FAITHFUL to a holder BFF's CDS
// client JWT: iss = the registered client_id, aud = the called endpoint URL (the
// config's IngressBase plus the path called), exp ≤ 5min, a jti of its own, and NO
// sub. Signed RS384 with Config.Key. The clock comes from Config.Now (house clock
// rule), not the wall clock; the jti carries random bytes beside it, since the
// ingress takes each jti once and a fixed clock would repeat it.
func (d *Driver) MintDirectBearer(audURL string) (string, error) {
	if d.cfg.Key == nil {
		return "", errors.New("scenariodriver: MintDirectBearer: no signing key configured")
	}
	now := d.cfg.Now()
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("scenariodriver: mint direct bearer jti: %w", err)
	}
	nonce := hex.EncodeToString(b[:])
	s, err := jwt.NewWithClaims(jwt.SigningMethodRS384, jwt.MapClaims{
		"iss": d.cfg.ClientID,
		"aud": audURL,
		"jti": fmt.Sprintf("shn-drv-%d-%s", now.UnixNano(), nonce),
		"iat": now.Unix(),
		"exp": now.Add(4 * time.Minute).Unix(),
	}).SignedString(d.cfg.Key)
	if err != nil {
		return "", fmt.Errorf("scenariodriver: mint direct bearer: %w", err)
	}
	return s, nil
}

// postBearer POSTs body to {IngressURL}{path} with a direct bearer minted for the
// call, whose aud is {IngressBase}{path}: the URL called, which the ingress holds
// every leg's direct bearer to.
func (d *Driver) postBearer(path string, body []byte) (HTTPResult, error) {
	endpoint := d.cfg.IngressURL + path
	aud := d.cfg.IngressBase + path
	tok, err := d.MintDirectBearer(aud)
	if err != nil {
		return HTTPResult{}, err
	}
	req, err := http.NewRequest(http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return HTTPResult{}, fmt.Errorf("scenariodriver: build request for %s: %w", path, err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+tok)
	resp, err := d.cfg.HTTP.Do(req)
	if err != nil {
		return HTTPResult{}, fmt.Errorf("scenariodriver: POST %s: %w", path, err)
	}
	defer resp.Body.Close()
	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return HTTPResult{}, fmt.Errorf("scenariodriver: read response body for %s: %w", path, err)
	}
	return HTTPResult{Status: resp.StatusCode, Header: resp.Header, Body: respBody}, nil
}

// postJSON is the bearer-less POST used by the provider gateway's provider-data
// and scenario routes. It signs nothing itself; a scenarioauth.Client in
// Config.HTTP signs its /scenario requests under the caller's label.
func (d *Driver) postJSON(base, path, jsonBody string) (HTTPResult, error) {
	req, err := http.NewRequest(http.MethodPost, base+path, strings.NewReader(jsonBody))
	if err != nil {
		return HTTPResult{}, fmt.Errorf("scenariodriver: build request for %s: %w", path, err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := d.cfg.HTTP.Do(req)
	if err != nil {
		return HTTPResult{}, fmt.Errorf("scenariodriver: POST %s%s: %w", base, path, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return HTTPResult{}, fmt.Errorf("scenariodriver: read response body for %s: %w", path, err)
	}
	return HTTPResult{Status: resp.StatusCode, Header: resp.Header, Body: body}, nil
}

// PostCRD mints a bearer and POSTs a CDS Hooks request to the ingress service
// for the request's hook (CRDServicePath).
func (d *Driver) PostCRD(reqBody []byte) (HTTPResult, error) {
	return d.postBearer(CRDServicePath(reqBody), reqBody)
}

// CRDServicePath is the gateway ingress path for a CDS Hooks request:
// /cds-services/shn-<hook>, the service the ingress advertises for the
// request's hook (order-sign, order-select or order-dispatch). Any other
// request goes to the order-sign service, whose ingress refuses it.
func CRDServicePath(reqBody []byte) string {
	return "/cds-services/" + CRDServiceID(reqBody)
}

// CRDServiceID is the gateway ingress's CDS service id for a CDS Hooks
// request's hook: shn-order-sign, shn-order-select or shn-order-dispatch. A
// request without one of those hooks gets shn-order-sign.
func CRDServiceID(reqBody []byte) string {
	var head struct {
		Hook string `json:"hook"`
	}
	_ = json.Unmarshal(reqBody, &head)
	switch head.Hook {
	case "order-select", "order-dispatch":
		return "shn-" + head.Hook
	}
	return "shn-order-sign"
}

// PostQuestionnairePackage builds a DTR $questionnaire-package request for the given
// questionnaire canonical and member, then mints a bearer and POSTs it to the ingress.
func (d *Driver) PostQuestionnairePackage(canonical, member string) (HTTPResult, error) {
	body, err := BuildQuestionnairePackageRequest(canonical, member)
	if err != nil {
		return HTTPResult{}, err
	}
	return d.postBearer("/Questionnaire/$questionnaire-package", body)
}

// PASOutcome is a PAS $submit result: the raw status/body, plus the decision
// convenience fields filled from a 200 response (Approved+PreAuthRef from a bare
// ClaimResponse, or Pended from a Task Bundle). A non-200 or unparseable body
// leaves the decision fields zero — callers assert on Status/Body themselves.
type PASOutcome struct {
	Status     int
	Body       []byte
	Approved   bool // 200 + ClaimResponse outcome "approved"
	PreAuthRef string
	Pended     bool // 200 + pended (A4) Bundle
}

// SubmitPAS mints a bearer and POSTs a conformant Claim bundle to the PAS $submit
// ingress, filling PASOutcome's decision fields off a 200 response exactly the way
// a holder BFF would after relaying the ingress's response — a bare ClaimResponse
// is parsed for the approved outcome + preAuthRef, a Bundle for the pended shape.
// Parse errors are swallowed here: the fields stay zero and the caller asserts on
// Status/Body directly when the shape is unexpected. Any 2xx is the payer's
// answer: the gateway writes it with the status the payer gave.
func (d *Driver) SubmitPAS(bundle []byte) (PASOutcome, error) {
	res, err := d.postBearer("/Claim/$submit", bundle)
	if err != nil {
		return PASOutcome{}, err
	}
	out := PASOutcome{Status: res.Status, Body: res.Body}
	if res.Status/100 == 2 {
		if pr, err := shnsdk.ParseClaimResponse(res.Body); err == nil {
			out.Approved = pr.Outcome == "approved"
			out.PreAuthRef = pr.PreAuthRef
		}
		if pended, _, err := shnsdk.ParsePendedResponse(res.Body); err == nil {
			out.Pended = pended
		}
	}
	return out, nil
}

// InquirePAS posts a Da Vinci PAS inquiry (Claim/$inquire) to the provider
// ingress under the same direct bearer SubmitPAS uses, and returns the payer's
// answer as sent. The answer is the payer's own bytes; nothing here interprets
// them.
func (d *Driver) InquirePAS(bundle []byte) (HTTPResult, error) {
	return d.postBearer("/Claim/$inquire", bundle)
}

// SubmitAttachment posts a CDex $submit-attachment to the provider ingress
// under the same direct bearer SubmitPAS uses: to the plain endpoint when
// payer is "", routed by the submission's PayerId, or to that payer's return
// path. It returns the payer's answer as sent, or the gateway's refusal.
func (d *Driver) SubmitAttachment(payer string, body []byte) (HTTPResult, error) {
	if payer == "" {
		return d.postBearer("/$submit-attachment", body)
	}
	return d.postBearer(cdexroute.Prefix+url.PathEscape(payer), body)
}

// SendFederatedQuery POSTs a CDex data-request Task to the provider ingress's
// POST /Task, as a participant's own system sends a consented federated query,
// and returns the gateway's answer: the facility's fulfilled Task, or a
// refusal.
func (d *Driver) SendFederatedQuery(task []byte) (HTTPResult, error) {
	return d.postBearer("/Task", task)
}

// ScenarioWaitSeconds is the patience this driver states when it runs a scenario.
//
// An originator route waits for NOTHING unless its caller says otherwise: a
// payer's pend is the payer's answer, and turning it into a decision is not
// something a gateway does on its own initiative. A driver running a scenario is
// a caller that wants a result inside its own call, so it says how long it will
// hold that call open. When the payer still has not decided by then, the run
// comes back pended WITH its continuation, and the caller asks again
// (POST /scenario/pa/inquire) whenever it likes.
//
// The value is the gateway's own maximum for a single wait.
const ScenarioWaitSeconds = 30

// RunProviderDataScenario POSTs to a provider-data origination gateway's /scenario/*
// route. No direct bearer is involved; a gateway that names its /scenario
// callers admits only a request Config.HTTP signs under one of their labels.
//
// It states this driver's wait (ScenarioWaitSeconds) unless the caller's path
// already states one of its own — a row that wants the payer's first answer
// untouched passes "?wait=0" and keeps it.
func (d *Driver) RunProviderDataScenario(path, jsonBody string) (HTTPResult, error) {
	return d.postJSON(d.cfg.ProviderDataURL, withScenarioWait(path), jsonBody)
}

// withScenarioWait adds this driver's stated wait to a /scenario/* path that does
// not already state one. Any other path is returned unchanged: the wait is an
// originator-route parameter, and adding it elsewhere would only be noise on the
// wire.
func withScenarioWait(path string) string {
	if !strings.HasPrefix(path, "/scenario/") || strings.Contains(path, "wait=") {
		return path
	}
	sep := "?"
	if strings.Contains(path, "?") {
		sep = "&"
	}
	return path + sep + "wait=" + strconv.Itoa(ScenarioWaitSeconds)
}

// ContinuePA POSTs to an origination gateway's POST /scenario/pa/inquire — the
// route that continues a prior-authorization decision the payer had not made when
// it answered.
//
// It states no wait of its own: the body says how long this caller is willing to
// keep asking, because that is the caller's to state and nobody else's. The route
// is on the same /scenario/* surface as the origination routes: no bearer is
// involved, and the same caller authentication applies.
func (d *Driver) ContinuePA(jsonBody string) (HTTPResult, error) {
	return d.postJSON(d.cfg.ProviderDataURL, "/scenario/pa/inquire", jsonBody)
}

// RunConsoleScenario POSTs a scenario request to the ops console's /api/run route.
//
// Deprecated: the ops console and its /api/run route are being retired. Use
// RunProviderDataScenario against a provider gateway's /scenario/* routes.
// A later minor release removes RunConsoleScenario.
func (d *Driver) RunConsoleScenario(jsonBody string) (HTTPResult, error) {
	return d.postJSON(d.cfg.ConsoleURL, "/api/run", jsonBody)
}

// ResolvePersonaPCI resolves a persona's live PCI off the patient-surface
// /personas list — the PCI is runtime-derived, never a literal (AI-5) — returning
// the PCI of the single persona whose label contains ALL of substrs.
func (d *Driver) ResolvePersonaPCI(substrs ...string) (string, error) {
	resp, err := d.cfg.HTTP.Get(d.cfg.PHGURL + "/personas")
	if err != nil {
		return "", fmt.Errorf("scenariodriver: GET %s/personas: %w", d.cfg.PHGURL, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", fmt.Errorf("scenariodriver: read /personas body: %w", err)
	}
	var personas []struct {
		Label string `json:"label"`
		PCI   string `json:"pci"`
	}
	if err := json.Unmarshal(body, &personas); err != nil {
		return "", fmt.Errorf("scenariodriver: decode /personas: %w body=%s", err, body)
	}
	for _, p := range personas {
		all := true
		for _, s := range substrs {
			if !strings.Contains(p.Label, s) {
				all = false
				break
			}
		}
		if all {
			return p.PCI, nil
		}
	}
	return "", fmt.Errorf("scenariodriver: no persona label contains all of %v in %s/personas: %s", substrs, d.cfg.PHGURL, body)
}
