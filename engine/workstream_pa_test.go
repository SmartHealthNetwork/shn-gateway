//go:build !shn_coreonly

package engine

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"testing"
)

func TestPACatalog_Ops(t *testing.T) {
	want := map[string]string{
		"coverage-eligibility":        "eligibility-inquiry",
		"crd-order-select":            "crd-order-select",
		"crd-order-dispatch":          "crd-order-dispatch",
		"dtr-questionnaire-fetch":     "dtr-questionnaire-fetch",
		"patient-dtr":                 "patient-dtr-request",
		"pas-claim":                   "pas-submit",
		"pas-claim-update":            "pas-update-submit",
		"pas-claim-inquire":           "pas-inquire",
		"cdex-attachment-submit":      "cdex-attachment-submit",
		"cdex-attachment-request":     "cdex-attachment-request",
		"cdex-task-status":            "cdex-task-read",
		"cdex-task-subscribe":         "cdex-task-subscribe",
		"cdex-task-signal":            "cdex-task-signal",
		"pas-subscription-subscribe":  "pas-subscribe",
		"pas-subscription-signal":     "pas-signal",
		"pas-subscription-notify":     "pas-notify",
		"dtr-valueset-expand":         "dtr-valueset-expand",
		"dtr-questionnaire-error-log": "dtr-questionnaire-error-log",
	}
	if len(paCatalog) != len(want) {
		t.Fatalf("paCatalog has %d entries, want %d", len(paCatalog), len(want))
	}
	for legType, op := range want {
		spec, ok := paCatalog[legType]
		if !ok {
			t.Errorf("paCatalog missing %q", legType)
			continue
		}
		if spec.Op != op {
			t.Errorf("paCatalog[%q].Op = %q, want %q", legType, spec.Op, op)
		}
	}
}

// TestPACatalog_ReqFrames pins each PA leg's request frame: every leg a
// provider originates is framed provider-tpo, but its notification of a
// payer's Tasks' changes, provider-disclosure; the payer's attachment
// request, its read of that Task and its Subscription, payer-payment; and the
// payer's notifications of a provider's PAS Subscription, payer-coverage. The inbound
// side binds the token to the catalog row's frame (handleInbound), so a frame
// changes only here and in the taxonomy together.
func TestPACatalog_ReqFrames(t *testing.T) {
	for legType, spec := range paCatalog {
		want := "provider-tpo"
		switch legType {
		case legCDexRequest, legCDexTaskStatus, legCDexTaskSubscribe:
			want = "payer-payment"
		case legCDexTaskSignal:
			want = "provider-disclosure"
		case legPASSubscriptionSignal, legPASSubscriptionNotify:
			want = "payer-coverage"
		}
		if spec.ReqFrame != want {
			t.Errorf("paCatalog[%q].ReqFrame = %q, want %s", legType, spec.ReqFrame, want)
		}
	}
	if _, ok := paCatalog[legCDexRequest]; !ok {
		t.Fatalf("paCatalog has no %s", legCDexRequest)
	}
}

func TestOriginateLeg_UnknownLegTypeFailsClosed(t *testing.T) {
	g := &Gateway{} // never reaches roundTrip: the catalog miss returns first
	// workstreamPA passes the selection-seam guard, so this exercises the legType-miss
	// path specifically (an unknown legType WITHIN the served workstream).
	_, err := g.OriginateLeg(context.Background(), nil, "payer", "no-such-leg", "pci", "corr", "", Content{WorkstreamType: workstreamPA, Payload: testRequest([]byte("{}"))})
	if err == nil {
		t.Fatal("OriginateLeg with unknown legType: want error, got nil")
	}
}

// TestOriginateLeg_WrongWorkstreamFailsClosed proves the WorkstreamType selection seam
// (catalogFor) fires BEFORE any leg is looked up: a VALID legType ("crd-order-select")
// carried by a WorkstreamType this build does not compile in, or by none, fails closed
// with the seam's own error, without ever reaching a catalog or roundTrip. The error
// returns cleanly on a zero-value Gateway — if the seam did NOT fire first, the valid
// legType would reach roundTrip and panic on the nil registry, failing the test
// differently.
func TestOriginateLeg_WrongWorkstreamFailsClosed(t *testing.T) {
	g := &Gateway{}
	for _, ws := range []string{"x12-278", ""} {
		_, err := g.OriginateLeg(context.Background(), nil, "payer", "crd-order-select", "pci", "corr", "", Content{WorkstreamType: ws, Payload: testRequest([]byte("{}"))})
		want := fmt.Sprintf("OriginateLeg: content workstream %q not served by this gateway", ws)
		if err == nil || err.Error() != want {
			t.Fatalf("OriginateLeg with WorkstreamType %q: err = %v, want %q", ws, err, want)
		}
	}
}

// TestExchangeIR_Composes is a COMPOSE/shape check: it confirms the IR vocabulary
// nests (Exchange holds LegRecords projected from in-flight Legs) and compiles. The
// len()==2 + field readbacks are tautological by design — this slice does not yet
// thread a live Exchange, so there is no behavior to assert. The LOAD-BEARING
// assertions are the physics cross-checks below: each leg's Physics, pulled from
// paCatalog, must carry the right Effect (CRD readonly, PAS mutating). Do not read the
// rest as behavioral coverage.
func TestExchangeIR_Composes(t *testing.T) {
	legs := []Leg{
		{Type: "crd-order-select", Physics: paCatalog["crd-order-select"].Physics,
			Content: Content{WorkstreamType: workstreamPA, Payload: testRequest([]byte("{}"))}, Subjects: []string{"pci-1"}},
		{Type: "pas-claim", Physics: paCatalog["pas-claim"].Physics,
			Content: Content{WorkstreamType: workstreamPA, Payload: testRequest([]byte("{}"))}, Subjects: []string{"pci-1"}},
	}
	ex := Exchange{ID: "exch-1", Workstream: workstreamPA}
	for _, l := range legs {
		ex.Legs = append(ex.Legs, l.Project("corr-"+l.Type, "ok"))
	}
	if len(ex.Legs) != 2 {
		t.Fatalf("want 2 legs, got %d", len(ex.Legs))
	}
	if legs[0].Physics.Effect != EffectReadOnly {
		t.Errorf("crd-order-select Effect = %q, want readonly", legs[0].Physics.Effect)
	}
	if legs[1].Physics.Effect != EffectMutating {
		t.Errorf("pas-claim Effect = %q, want mutating", legs[1].Physics.Effect)
	}
	if ex.Legs[0].Physics.Effect != EffectReadOnly || ex.Legs[1].Physics.Effect != EffectMutating {
		t.Errorf("projected LegRecord physics not carried: %+v", ex.Legs)
	}
}

// TestPACatalog_Pinned pins every field of every PA catalog row: the frames,
// operations and scope the catalog takes from the leg taxonomy, and the physics
// and contract family the adapter adds. Deriving the catalog changes none of
// them.
func TestPACatalog_Pinned(t *testing.T) {
	readOnly := LegPhysics{Kind: KindRequestResponse, Effect: EffectReadOnly, Timing: TimingSync, Locality: LocalitySubstrate}
	mutating := LegPhysics{Kind: KindRequestResponse, Effect: EffectMutating, Timing: TimingSync, Locality: LocalitySubstrate}
	want := map[string]legSpec{
		"coverage-eligibility":        {ReqFrame: "provider-tpo", RespFrame: "payer-coverage", Op: "eligibility-inquiry", RespOp: "eligibility-response", Scope: "eligibility-only", Physics: readOnly, Seam: "payer-native", WireName: "pa.coverage-eligibility", RecipientRoles: []string{"payer"}, RequesterRoles: []string{"provider"}, StatesRequester: true, AnswerEnvelope: "fhir"},
		"dtr-questionnaire-fetch":     {ReqFrame: "provider-tpo", RespFrame: "payer-coverage", Op: "dtr-questionnaire-fetch", RespOp: "dtr-questionnaire", Scope: "questionnaire-only", Physics: readOnly, Contract: "pa.dtr", FrameOperations: []string{"questionnaire-package", "next-question"}, Seam: "payer-native", WireName: "pa.dtr-questionnaire-fetch", RecipientRoles: []string{"payer"}, RequesterRoles: []string{"provider"}, StatesRequester: true, AnswerEnvelope: "fhir"},
		"patient-dtr":                 {ReqFrame: "provider-tpo", RespFrame: "patient-authorship", Op: "patient-dtr-request", RespOp: "patient-dtr-response", Scope: "patient-authorship-only", Physics: readOnly, Seam: "phg-inbound", WireName: "pa.patient-dtr", RecipientRoles: []string{"phg"}, RequesterRoles: []string{"provider"}, AnswerEnvelope: "json"},
		"crd-order-select":            {ReqFrame: "provider-tpo", RespFrame: "payer-coverage", Op: "crd-order-select", RespOp: "crd-cards", Scope: "crd-context", Physics: readOnly, Contract: "pa.crd", Seam: "payer-native", WireName: "pa.crd-order-select", RecipientRoles: []string{"payer"}, RequesterRoles: []string{"provider"}, StatesRequester: true, AnswerEnvelope: "json"},
		"crd-order-dispatch":          {ReqFrame: "provider-tpo", RespFrame: "payer-coverage", Op: "crd-order-dispatch", RespOp: "crd-dispatch-cards", Scope: "crd-context", Physics: readOnly, Contract: "pa.crd", Seam: "payer-native", WireName: "pa.crd-order-dispatch", RecipientRoles: []string{"payer"}, RequesterRoles: []string{"provider"}, StatesRequester: true, AnswerEnvelope: "json"},
		"pas-claim":                   {ReqFrame: "provider-tpo", RespFrame: "payer-coverage", Op: "pas-submit", RespOp: "pas-response", Scope: "pas-bundle", Physics: mutating, Contract: "pa.pas", Seam: "payer-native", WireName: "pa.pas-claim", RecipientRoles: []string{"payer"}, RequesterRoles: []string{"provider"}, StatesRequester: true, AnswerEnvelope: "fhir"},
		"pas-claim-update":            {ReqFrame: "provider-tpo", RespFrame: "payer-coverage", Op: "pas-update-submit", RespOp: "pas-update-response", Scope: "pas-update-bundle", Physics: mutating, Contract: "pa.pas", Seam: "payer-native", WireName: "pa.pas-claim-update", RecipientRoles: []string{"payer"}, RequesterRoles: []string{"provider"}, StatesRequester: true, AnswerEnvelope: "fhir"},
		"pas-claim-inquire":           {ReqFrame: "provider-tpo", RespFrame: "payer-coverage", Op: "pas-inquire", RespOp: "pas-inquire-response", Scope: "pas-inquire-bundle", Physics: readOnly, Contract: "pa.pas", Seam: "payer-native", WireName: "pa.pas-claim-inquire", RecipientRoles: []string{"payer"}, RequesterRoles: []string{"provider"}, StatesRequester: true, AnswerEnvelope: "fhir"},
		"cdex-attachment-submit":      {ReqFrame: "provider-tpo", RespFrame: "payer-coverage", Op: "cdex-attachment-submit", RespOp: "cdex-attachment-submit-response", Scope: "attachment-only", Physics: mutating, Seam: "payer-native", WireName: "pa.cdex-attachment-submit", RecipientRoles: []string{"payer"}, RequesterRoles: []string{"provider"}, StatesRequester: true, AnswerEnvelope: "fhir"},
		"cdex-attachment-request":     {ReqFrame: "payer-payment", RespFrame: "provider-disclosure", Op: "cdex-attachment-request", RespOp: "cdex-attachment-request-response", Scope: "attachment-request-only", Physics: mutating, Seam: "provider-native", WireName: "pa.cdex-attachment-request", RecipientRoles: []string{"provider"}, RequesterRoles: []string{"payer"}, StatesRequester: true, TakenWhenSet: settingProviderCDexTaskURL, AnswerEnvelope: "fhir"},
		"cdex-task-status":            {ReqFrame: "payer-payment", RespFrame: "provider-disclosure", Op: "cdex-task-read", RespOp: "cdex-task-read-response", Scope: "task-status-only", Physics: readOnly, Seam: "provider-native", WireName: "pa.cdex-task-status", RecipientRoles: []string{"provider"}, RequesterRoles: []string{"payer"}, StatesRequester: true, TakenWhenSet: settingProviderCDexReadScope, ReadPath: true, AnswerEnvelope: "fhir", Subject: "from-answer"},
		"cdex-task-subscribe":         {ReqFrame: "payer-payment", RespFrame: "provider-disclosure", Op: "cdex-task-subscribe", RespOp: "cdex-task-subscribe-response", Scope: "task-subscription", Physics: mutating, Seam: "provider-native", WireName: "pa.cdex-task-subscribe", RecipientRoles: []string{"provider"}, RequesterRoles: []string{"payer"}, StatesRequester: true, TakenWhenSet: settingProviderCDexSubscriptionScope, Subscribe: true, AnswerEnvelope: "fhir", Subject: "none"},
		"cdex-task-signal":            {ReqFrame: "provider-disclosure", RespFrame: "payer-payment", Op: "cdex-task-signal", RespOp: "cdex-task-signal-response", Scope: "task-notification", Physics: mutating, Seam: "payer-native", WireName: "pa.cdex-task-signal", RecipientRoles: []string{"payer"}, RequesterRoles: []string{"provider"}, Signal: true, AnswerEnvelope: "fhir", Subject: "none"},
		"pas-subscription-subscribe":  {ReqFrame: "provider-tpo", RespFrame: "payer-coverage", Op: "pas-subscribe", RespOp: "pas-subscribe-response", Scope: "pas-subscription", Physics: mutating, Seam: "payer-native", WireName: "pa.pas-subscription-subscribe", RecipientRoles: []string{"payer"}, RequesterRoles: []string{"provider"}, StatesRequester: true, TakenWhenSet: settingPayerSubscriptionScope, Subscribe: true, AnswerEnvelope: "fhir", Subject: "none"},
		"pas-subscription-signal":     {ReqFrame: "payer-coverage", RespFrame: "provider-tpo", Op: "pas-signal", RespOp: "pas-signal-response", Scope: "pas-notification", Physics: mutating, Seam: "provider-native", WireName: "pa.pas-subscription-signal", RecipientRoles: []string{"provider"}, RequesterRoles: []string{"payer"}, TakenWhenSet: settingProviderPASSubscription, Signal: true, AnswerEnvelope: "fhir", Subject: "none"},
		"pas-subscription-notify":     {ReqFrame: "payer-coverage", RespFrame: "provider-tpo", Op: "pas-notify", RespOp: "pas-notify-response", Scope: "pas-notification-bundle", Physics: mutating, Seam: "provider-native", WireName: "pa.pas-subscription-notify", RecipientRoles: []string{"provider"}, RequesterRoles: []string{"payer"}, TakenWhenSet: settingProviderPASSubscription, Signal: true, AnswerEnvelope: "fhir"},
		"dtr-valueset-expand":         {ReqFrame: "provider-tpo", RespFrame: "payer-coverage", Op: "dtr-valueset-expand", RespOp: "dtr-valueset-expansion", Scope: "terminology-only", Physics: readOnly, Contract: "pa.dtr", Seam: "payer-native", WireName: "pa.dtr-valueset-expand", RecipientRoles: []string{"payer"}, RequesterRoles: []string{"provider"}, StatesRequester: true, AnswerEnvelope: "fhir", Subject: "none"},
		"dtr-questionnaire-error-log": {ReqFrame: "provider-tpo", RespFrame: "payer-coverage", Op: "dtr-questionnaire-error-log", RespOp: "dtr-questionnaire-error-logged", Scope: "questionnaire-error-report", Physics: mutating, Contract: "pa.dtr", Seam: "payer-native", WireName: "pa.dtr-questionnaire-error-log", RecipientRoles: []string{"payer"}, RequesterRoles: []string{"provider"}, StatesRequester: true, AnswerEnvelope: "fhir", Subject: "none"},
	}
	if !reflect.DeepEqual(paCatalog, want) {
		for tx := range want {
			if !reflect.DeepEqual(paCatalog[tx], want[tx]) {
				t.Errorf("paCatalog[%q] = %+v, want %+v", tx, paCatalog[tx], want[tx])
			}
		}
		t.Fatalf("paCatalog has %d rows, want %d", len(paCatalog), len(want))
	}
}

// A payer's gateway takes the documentation submission, and a provider's none of
// PA's legs.
func TestAnsweredLegs_PA(t *testing.T) {
	if payer := AnsweredLegs("payer"); !slices.Contains(payer, legCDexSubmit) {
		t.Fatalf("payer legs = %q", payer)
	}
	if provider := AnsweredLegs("provider"); slices.Contains(provider, legCDexSubmit) {
		t.Fatalf("provider legs = %q", provider)
	}
}

// The payer's attachment request is compiled in with its provider
// recipient, but no gateway declares it until its participant configures a
// Task endpoint: a provider's gateway in this build cannot deliver it, and a
// payer's never takes it. Every leg each role declared before the leg was
// added is still declared, byte for byte.
func TestAnsweredLegs_AttachmentRequestNotDeclared(t *testing.T) {
	if spec, ok := paCatalog[legCDexRequest]; !ok || !slices.Equal(spec.RecipientRoles, []string{"provider"}) {
		t.Fatalf("paCatalog[%s] = %+v, %v: want a leg a provider answers", legCDexRequest, spec, ok)
	}
	for _, catalog := range workstreamCatalogs() {
		for leg, spec := range catalog {
			want := ""
			switch leg {
			case legCDexRequest:
				want = settingProviderCDexTaskURL
			case legCDexTaskStatus:
				want = settingProviderCDexReadScope
			case legCDexTaskSubscribe:
				want = settingProviderCDexSubscriptionScope
			case "pas-subscription-subscribe":
				want = settingPayerSubscriptionScope
			case legPASSubscriptionSignal, legPASSubscriptionNotify:
				want = settingProviderPASSubscription
			}
			if spec.TakenWhenSet != want {
				t.Errorf("%s: TakenWhenSet = %q, want %q", leg, spec.TakenWhenSet, want)
			}
		}
	}
	before := map[string][]string{
		// From v1.13.0 a payer also takes a provider's CDex Task
		// notification, unconditionally, and from v1.19.0 a DTR client's
		// $expand and error report.
		"payer": {"cdex-attachment-submit", "cdex-task-signal", "coverage-eligibility", "crd-order-dispatch", "crd-order-select",
			"dtr-questionnaire-error-log", "dtr-questionnaire-fetch", "dtr-valueset-expand", "pas-claim", "pas-claim-inquire", "pas-claim-update"},
		"provider": {},
		"facility": {"federated-query"},
		"phg":      {"patient-dtr"},
	}
	// A test profile's legs (the toy, under its build tag) are no release's,
	// so the comparison leaves them out.
	profile := map[string]bool{}
	for _, w := range profileWorkstreams() {
		for leg := range w.catalog() {
			profile[leg] = true
		}
	}
	for role, want := range before {
		got := AnsweredLegs(role)
		for _, leg := range []string{legCDexRequest, legCDexTaskStatus} {
			if slices.Contains(got, leg) {
				t.Errorf("AnsweredLegs(%s) declares %s", role, leg)
			}
		}
		got = slices.DeleteFunc(got, func(leg string) bool { return profile[leg] })
		if !slices.Equal(got, want) || got == nil {
			t.Errorf("AnsweredLegs(%s) = %#v, want %#v", role, got, want)
		}
	}
}

// sameLegSpec reports whether two leg specs are equal. It lives here, not
// beside its callers in workstreams_test.go: a file that imports the relay
// package may not import reflect.
func sameLegSpec(a, b legSpec) bool { return reflect.DeepEqual(a, b) }

// TestFQSCatalog_Pinned pins the FQS adapter's one row as PA's catalog held
// it before the federated query became its own workstream's leg: the same
// frames, operations, scope, physics, contract family and seam.
func TestFQSCatalog_Pinned(t *testing.T) {
	readOnly := LegPhysics{Kind: KindRequestResponse, Effect: EffectReadOnly, Timing: TimingSync, Locality: LocalitySubstrate}
	want := map[string]legSpec{
		"federated-query": {ReqFrame: "provider-tpo", RespFrame: "facility-disclosure", Op: "federated-query-submit", RespOp: "federated-query-response", Scope: "named-docs-only", Physics: readOnly, Seam: "facility-inbound", WireName: "fqs.federated-query", RecipientRoles: []string{"facility"}, RequesterRoles: []string{"provider"}, AnswerEnvelope: "fhir"},
	}
	if got := fqsAdapter.catalog(); !reflect.DeepEqual(got, want) {
		t.Fatalf("the FQS catalog = %+v, want %+v", got, want)
	}
	if _, ok := paCatalog["federated-query"]; ok {
		t.Fatal("PA's catalog still declares the federated query")
	}
	if c, ok := catalogFor(workstreamFQS); !ok || !reflect.DeepEqual(c, want) {
		t.Fatalf("catalogFor(%q) = %v, %v; want the FQS catalog", workstreamFQS, c, ok)
	}
	if w, ok := workstreamFor("federated-query"); !ok || w.id() != workstreamFQS {
		t.Fatalf("the federated query's workstream is %v, want FQS", w)
	}
}

// TestPAInvolvement_Pinned: which PA legs' requests name the other patients
// they carry, and whose answers name the payer's own binding, for the
// network's involved list; a leg no workstream declares has neither, and its
// request names no member.
func TestPAInvolvement_Pinned(t *testing.T) {
	both := []string{"coverage-eligibility", "crd-order-select", "crd-order-dispatch", "dtr-questionnaire-fetch", "pas-claim", "pas-claim-update", "pas-claim-inquire"}
	// The PAS content notification's request names the other patients its
	// decision names; its answer is the provider endpoint's, naming none.
	requestOnly := []string{"pas-subscription-notify"}
	for _, leg := range networkLegs() {
		request, answer := legInvolvement(leg)
		wantRequest, wantAnswer := slices.Contains(both, leg) || slices.Contains(requestOnly, leg), slices.Contains(both, leg)
		if request != wantRequest || answer != wantAnswer {
			t.Errorf("%s: involvement (request %v, answer %v), want (%v, %v)", leg, request, answer, wantRequest, wantAnswer)
		}
	}
	payload := []byte(`{"resourceType":"Patient","id":"m1"}`)
	for _, leg := range []string{"", "unknown", "PAS-CLAIM"} {
		if request, answer := legInvolvement(leg); request || answer {
			t.Errorf("%q: involvement (%v, %v), want neither", leg, request, answer)
		}
		if got := mustMembers(t)(namedMembers(payload, leg)); got != nil {
			t.Errorf("%q: members %v, want none", leg, got)
		}
	}
	if got := mustMembers(t)(namedMembers(payload, "crd-order-select")); len(got) != 1 || got[0].member != "m1" || string(got[0].scope) != string(payload) {
		t.Errorf("crd-order-select: members %+v, want [m1] bound from the whole request, through the PA adapter", got)
	}
}

// TestPARequestMembers_EachLegReadsAsItsBinding: the questionnaire package
// reads a reference as its own binding does (patientMember), which takes
// "Patient/" only at the start of a path segment; the other legs read it by
// FHIR's reference grammar, as the PAS and inquiry readers do
// (readPatientReference). A reference that only contains "Patient/" names no
// member on either.
func TestPARequestMembers_EachLegReadsAsItsBinding(t *testing.T) {
	payload := []byte(`{"resourceType":"Parameters","parameter":[{"name":"x","valueReference":{"reference":"urn:Patient/m9"}}]}`)
	if got := carriedMembers(payload, "dtr-questionnaire-fetch"); len(got) != 0 {
		t.Errorf("dtr-questionnaire-fetch: members %v, want none (the package's binding reads no Patient there)", got)
	}
	if got := carriedMembers(payload, "crd-order-select"); len(got) != 0 {
		t.Errorf("crd-order-select: members %v, want none (urn:Patient/m9 names no Patient)", got)
	}
}

// TestPARequestMembers_PASNamesACarriedPatientByItsReference: on PAS submit
// and update, a carried Patient is named by its entry's fullUrl, as those legs
// bind it; the inquiry names it by its id.
func TestPARequestMembers_PASNamesACarriedPatientByItsReference(t *testing.T) {
	payload := []byte(`{"resourceType":"Bundle","entry":[{"fullUrl":"http://x/fhir/Patient/m1","resource":{"resourceType":"Patient","id":"local"}}]}`)
	for leg, want := range map[string][]string{
		"pas-claim":         {"m1"},
		"pas-claim-update":  {"m1"},
		"pas-claim-inquire": {"local"},
	} {
		if got := carriedMembers(payload, leg); !slices.Equal(got, want) {
			t.Errorf("%s: members %v, want %v", leg, got, want)
		}
	}
}
