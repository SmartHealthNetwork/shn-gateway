//go:build !shn_coreonly

package engine

import (
	"slices"
	"testing"

	"github.com/SmartHealthNetwork/shn-gateway/engine/relay"
)

// relayEditKind is the one kind of change a registered edit makes
// (relay.EditKind).
type relayEditKind = relay.EditKind

// relayEditByID returns the registered edit with the given id.
func relayEditByID(id relay.EditID) (relayEdit, bool) {
	for _, e := range relayEdits {
		if e.ID == id {
			return e, true
		}
	}
	return relayEdit{}, false
}

// TestRelayEditRegistryPinned holds the edit registry's content: ids,
// names, transmits, paths and kinds. Any change is a reviewed diff here.
func TestRelayEditRegistryPinned(t *testing.T) {
	type pin struct {
		id        relay.EditID
		name      string
		legs      []string
		role      relay.Role
		direction relay.Direction
		paths     []string
		kind      relayEditKind
	}
	crd := []string{"crd-order-dispatch", "crd-order-select"}
	want := []pin{
		{"E-01", "cds-callback-strip", crd, relay.RoleRequester, relay.DirectionRequest,
			[]string{"$.fhirServer", "$.fhirAuthorization"}, "remove-member"},
		{"E-02", "cds-prefetch-obtain", crd, relay.RoleRequester, relay.DirectionRequest,
			[]string{"$.prefetch", "$.prefetch.<key>"}, "insert-member"},
		{"E-04", "dtr-coverage-obtain", []string{"dtr-questionnaire-fetch"}, relay.RoleRequester, relay.DirectionRequest,
			[]string{"$.parameter"}, "array-append"},
		{"E-05", "dtr-patient-obtain", []string{"dtr-questionnaire-fetch"}, relay.RoleRequester, relay.DirectionRequest,
			[]string{"$.parameter"}, "array-append"},
		{"E-06", "evidence-subject-rekey", []string{"pas-claim", "pas-claim-update"}, relay.RoleRequester, relay.DirectionRequest,
			[]string{"DiagnosticReport.subject.reference", "Condition.subject.reference", "Observation.subject.reference",
				"ClinicalImpression.subject.reference", "Goal.subject.reference",
				"ServiceRequest.subject.reference", "DeviceRequest.subject.reference", "MedicationRequest.subject.reference",
				"NutritionOrder.patient.reference", "Encounter.subject.reference"}, "replace-value"},
		{"E-07", "cds-callback-coverage-carry", crd, relay.RoleRequester, relay.DirectionRequest,
			[]string{"$.prefetch", "$.prefetch.coverage"}, "insert-member"},
		{"E-08", "dtr-answer-line-names", []string{"dtr-questionnaire-fetch"}, relay.RoleRequester, relay.DirectionResponse,
			[]string{"$.parameter[<i>].name", "$.parameter[<i>].resource.entry[<j>].resource (a QuestionnaireResponse)"}, "replace-value"},
		{"E-09", "registered-transform", []string{"pas-claim", "pas-claim-update"}, relay.RoleRequester, relay.DirectionRequest,
			[]string{"$ (the whole Bundle)"}, "registered-transform"},
		{"E-10", "pas-pend-return-rekey", []string{"pas-claim", "pas-claim-inquire", "pas-claim-update"}, relay.RoleRequester, relay.DirectionResponse,
			[]string{"Task.input[i].valueUrl (the input whose type is PASTempCodes#payer-url)"}, "replace-value"},
		{"E-11", "cdex-task-return-rekey", []string{"cdex-attachment-request"}, relay.RoleRecipient, relay.DirectionRequest,
			[]string{"Task.input[i].valueUrl (the one input whose type is PASTempCodes#payer-url)"}, "replace-value"},
		{"E-12", "dtr-adaptive-address-rekey", []string{"dtr-questionnaire-fetch"}, relay.RoleRequester, relay.DirectionResponse,
			[]string{"Questionnaire.extension[i].valueUrl (the extension whose url is sdc-questionnaire-questionnaireAdaptive), " +
				"or its valueBoolean true, on any Questionnaire in the answer"}, "replace-value"},
		{"E-13", "dtr-adaptive-address-restore",
			[]string{"dtr-questionnaire-fetch", "cdex-attachment-submit", "pas-claim", "pas-claim-update", "pas-claim-inquire"},
			relay.RoleRecipient, relay.DirectionRequest,
			[]string{"Questionnaire.extension[i].valueUrl (the extension whose url is sdc-questionnaire-questionnaireAdaptive), " +
				"or its valueBoolean true written back, on any Questionnaire the request carries"}, "replace-value"},
		{"E-14", "facility-report-subject-rekey", []string{"pas-claim-update"}, relay.RoleRequester, relay.DirectionRequest,
			[]string{"DiagnosticReport.subject.reference"}, "replace-value"},
		// A header edit: no path, the header its row names.
		{"E-16", "cdex-task-location-rekey", []string{"cdex-attachment-request"}, relay.RoleRequester, relay.DirectionResponse,
			nil, "set-header"},
		{"E-17", "cdex-task-notification-address-rekey", []string{"cdex-task-signal"}, relay.RoleRecipient, relay.DirectionRequest,
			[]string{"Bundle.link[i].url", "Bundle.entry[i].fullUrl (not a urn:uuid)", "Bundle.entry[i].request.url",
				"Bundle.entry[i].response.location", "Bundle.entry[i].link[j].url",
				"Bundle.entry[0].resource.parameter[i].valueReference.reference (the parameter named subscription)",
				"Bundle.entry[0].resource.parameter[i].part[j].valueReference.reference (the part named focus of the parameter named notification-event)"}, "replace-value"},
		{"E-18", "subscription-header-seal", []string{"cdex-task-subscribe", "pas-subscription-subscribe"}, relay.RoleRequester, relay.DirectionRequest,
			[]string{"Subscription.channel.endpoint", "Subscription.channel.header"}, "remove-member"},
		{"E-19", "subscription-endpoint-rekey", []string{"cdex-task-subscribe", "pas-subscription-subscribe"}, relay.RoleRecipient, relay.DirectionRequest,
			[]string{"Subscription.channel.endpoint", "Subscription.channel.header"}, "replace-value"},
		{"E-20", "subscription-endpoint-restore", []string{"cdex-task-subscribe", "pas-subscription-subscribe"}, relay.RoleRequester, relay.DirectionResponse,
			[]string{"Subscription.channel.endpoint", "Subscription.channel.header",
				"Bundle.entry[i].resource.channel.endpoint (a Subscription)", "Bundle.entry[i].resource.channel.header (a Subscription)",
				"Bundle.entry[i].fullUrl", "Bundle.link[i].url"}, "replace-value"},
		// A query edit: the request's url search parameter, no body path.
		{"E-21", "subscription-url-search-rekey", []string{"cdex-task-subscribe", "pas-subscription-subscribe"}, relay.RoleRecipient, relay.DirectionRequest,
			[]string{"the url search parameter of GET [base]/Subscription"}, "rewrite-query"},
		{"E-22", "pas-notified-return-rekey", []string{"pas-subscription-notify"}, relay.RoleRecipient, relay.DirectionRequest,
			[]string{"Task.input[i].valueUrl (the input whose type is PASTempCodes#payer-url)"}, "replace-value"},
		// A header edit: no path, the header its row names.
		{"E-23", "subscription-location-rekey", []string{"cdex-task-subscribe", "pas-subscription-subscribe"}, relay.RoleRequester, relay.DirectionResponse,
			nil, "set-header"},
		// A header removal: no path, the header its row names.
		{"E-24", "answer-location-remove", []string{"cdex-attachment-submit", "coverage-eligibility", "crd-order-dispatch", "crd-order-select", "dtr-questionnaire-error-log", "dtr-questionnaire-fetch", "dtr-valueset-expand", "pas-claim", "pas-claim-inquire", "pas-claim-update"},
			relay.RoleRecipient, relay.DirectionResponse, nil, "remove-header"},
	}
	if len(relayEdits) != len(want) {
		t.Fatalf("registry has %d edits, want %d", len(relayEdits), len(want))
	}
	for i, w := range want {
		e := relayEdits[i]
		got := pin{e.ID, e.Name, e.Legs, e.Role, e.Direction, e.Paths, e.Kind}
		if got.id != w.id || got.name != w.name || !slices.Equal(got.legs, w.legs) || got.role != w.role ||
			got.direction != w.direction || !slices.Equal(got.paths, w.paths) || got.kind != w.kind {
			t.Errorf("edit %d:\n got %+v\nwant %+v", i, got, w)
		}
		if e.Precondition == "" || e.Authority == "" || e.Disclosure == "" {
			t.Errorf("%s: precondition, authority and disclosure are all required", e.ID)
		}
		if (e.Kind == relay.EditKindSetHeader) != (e.Header != "" && len(e.HeaderInputs) != 0) {
			t.Errorf("%s: a header edit names its header and inputs, and only a header edit does", e.ID)
		}
		if byID, ok := relayEditByID(e.ID); !ok || byID.Name != e.Name {
			t.Errorf("%s: lookup failed", e.ID)
		}
	}
	if _, ok := relayEditByID("E-99"); ok {
		t.Fatal("an unregistered id resolved")
	}
	// The registry and the relay package agree on the closed id set.
	ids := make([]relay.EditID, len(relayEdits))
	for i, e := range relayEdits {
		ids[i] = e.ID
	}
	if !slices.Equal(ids, relay.EditIDs()) {
		t.Fatalf("registry ids %v, relay ids %v", ids, relay.EditIDs())
	}
	// Every declared leg is a catalog leg.
	for _, e := range relayEdits {
		for _, leg := range e.Legs {
			if _, ok := legSpecFor(leg); !ok {
				t.Errorf("%s: unknown leg %q", e.ID, leg)
			}
		}
	}
}

// TestLegOwnershipCoversCatalog: the ownership table names exactly the legs
// the catalog defines, and every catalog leg has a refusal and a requester
// request row, so no leg can transmit outside the table.
func TestLegOwnershipCoversCatalog(t *testing.T) {
	catalog := catalogLegs()
	if !slices.Equal(relay.Legs(), catalog) {
		t.Fatalf("table legs %v, catalog legs %v", relay.Legs(), catalog)
	}
	table := relay.LegOwnership()
	for _, leg := range catalog {
		for _, k := range []relay.Key{
			{Leg: leg, Role: relay.RoleRequester, Direction: relay.DirectionResponse, Outcome: relay.OutcomeRefused},
			{Leg: leg, Role: relay.RoleRecipient, Direction: relay.DirectionResponse, Outcome: relay.OutcomeRefused},
			{Leg: leg, Role: relay.RoleRequester, Direction: relay.DirectionResponse, Outcome: relay.OutcomeUpstreamError},
		} {
			if _, ok := table[k]; !ok {
				t.Errorf("missing %s", k)
			}
		}
		originated := relay.Key{Leg: leg, Role: relay.RoleRequester, Direction: relay.DirectionRequest, Outcome: relay.OutcomeOriginated}
		carried := relay.Key{Leg: leg, Role: relay.RoleRequester, Direction: relay.DirectionRequest, Outcome: relay.OutcomeCarried}
		_, o := table[originated]
		_, c := table[carried]
		if !o && !c {
			t.Errorf("%s: no requester request row", leg)
		}
		answered := relay.Key{Leg: leg, Role: relay.RoleRecipient, Direction: relay.DirectionResponse, Outcome: relay.OutcomeAnswered}
		if _, ok := table[answered]; !ok {
			t.Errorf("missing %s", answered)
		}
	}
}
