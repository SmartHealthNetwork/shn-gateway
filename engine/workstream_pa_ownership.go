//go:build !shn_coreonly

package engine

import "github.com/SmartHealthNetwork/shn-gateway/engine/relay"

// paLegOwnership is the PA workstream's ownership rows: what each transmit of
// each PA leg carries today (relay.RegisterOwnership adds the rows every leg
// has: the requester's relayed application error and the refusals). A path
// that still rebuilt a participant's message would do so under an interim
// builder, permitted only where it is listed here; none remains.
//
// Transmits that are not exchange legs are outside the table: the gateway's
// discovery and conformance documents (CDS Services discovery,
// CapabilityStatement, the Da Vinci configuration document), its token and
// authorization endpoints, the call to the participant's own pre-population
// service, the reads that send no body (service discovery, a follow-up read
// of a pending decision), and the summaries a scenario endpoint returns to its
// caller.
var paLegOwnership = func() map[relay.Key]relay.Rule {
	k := func(leg string, role relay.Role, dir relay.Direction, outcome relay.Outcome) relay.Key {
		return relay.Key{Leg: leg, Role: role, Direction: dir, Outcome: outcome}
	}
	m := map[relay.Key]relay.Rule{
		// Requester to the network, carrying its participant's request.
		// A prior-authorization Bundle is relayed exactly; a CDS Hooks
		// request is relayed exactly or with the callback removed, absent
		// prefetch values added under the enrichment opt-in, and the coverage
		// read through the removed fhirServer to route by carried; a questionnaire package request is relayed
		// exactly or with the patient's Coverage added when it carries none (and,
		// under the unknown-member seam, the provider's own Patient record).
		k("crd-order-dispatch", relay.RoleRequester, relay.DirectionRequest, relay.OutcomeCarried): {
			Allowed: []relay.Ownership{relay.OwnershipRelayed, relay.OwnershipEdited}, Edits: []relay.EditID{relay.EditCDSCallbackStrip, relay.EditCDSPrefetchObtain, relay.EditCDSCoverageCarry},
		},
		k("crd-order-select", relay.RoleRequester, relay.DirectionRequest, relay.OutcomeCarried): {
			Allowed: []relay.Ownership{relay.OwnershipRelayed, relay.OwnershipEdited}, Edits: []relay.EditID{relay.EditCDSCallbackStrip, relay.EditCDSPrefetchObtain, relay.EditCDSCoverageCarry},
		},
		k("dtr-questionnaire-fetch", relay.RoleRequester, relay.DirectionRequest, relay.OutcomeCarried): {
			Allowed: []relay.Ownership{relay.OwnershipRelayed, relay.OwnershipEdited}, Edits: []relay.EditID{relay.EditDTRCoverageObtain, relay.EditDTRPatientObtain},
		},
		k("pas-claim", relay.RoleRequester, relay.DirectionRequest, relay.OutcomeCarried):         {Allowed: paRelayed},
		k("pas-claim-inquire", relay.RoleRequester, relay.DirectionRequest, relay.OutcomeCarried): {Allowed: paRelayed},
		// A coverage eligibility request the participant's own system submits
		// is relayed exactly, in the form it was submitted.
		k("coverage-eligibility", relay.RoleRequester, relay.DirectionRequest, relay.OutcomeCarried): {Allowed: paRelayed},
		k("pas-claim-update", relay.RoleRequester, relay.DirectionRequest, relay.OutcomeCarried):     {Allowed: paRelayed},
		// A CDex submission the participant's own system sends is relayed
		// exactly.
		k("cdex-attachment-submit", relay.RoleRequester, relay.DirectionRequest, relay.OutcomeCarried): {Allowed: paRelayed},
		// A payer's attachment-request Task, which its own system sends, is
		// relayed exactly.
		k("cdex-attachment-request", relay.RoleRequester, relay.DirectionRequest, relay.OutcomeCarried): {Allowed: paRelayed},
		// A payer's read of its Task, which its own system makes, is relayed
		// exactly: its body is empty, and its path is its frame's readPath.
		k("cdex-task-status", relay.RoleRequester, relay.DirectionRequest, relay.OutcomeCarried): {Allowed: paRelayed},
		// A payer's Subscription interaction, which its own system makes at
		// its gateway's per-provider base: a read, search, delete or $status
		// relayed exactly (it has no body), and a create or update with its
		// channel sealed (E-18).
		k("cdex-task-subscribe", relay.RoleRequester, relay.DirectionRequest, relay.OutcomeCarried): paSubscriptionSealed,
		// A provider's Subscription interaction on the PAS topic, sealed as a
		// payer's on the HRex Task topic is (E-18).
		k("pas-subscription-subscribe", relay.RoleRequester, relay.DirectionRequest, relay.OutcomeCarried): paSubscriptionSealed,
		// A provider's CDex Task notification, and a payer's PAS
		// notification, which its own system posts to the notification
		// address its gateway wrote, is relayed exactly.
		k("cdex-task-signal", relay.RoleRequester, relay.DirectionRequest, relay.OutcomeCarried):        {Allowed: paRelayed},
		k("pas-subscription-signal", relay.RoleRequester, relay.DirectionRequest, relay.OutcomeCarried): {Allowed: paRelayed},
		k("pas-subscription-notify", relay.RoleRequester, relay.DirectionRequest, relay.OutcomeCarried): {Allowed: paRelayed},
		// A DTR client's ValueSet $expand and its $log-questionnaire-errors
		// report, which its own system sends, are relayed exactly.
		k("dtr-valueset-expand", relay.RoleRequester, relay.DirectionRequest, relay.OutcomeCarried):         {Allowed: paRelayed},
		k("dtr-questionnaire-error-log", relay.RoleRequester, relay.DirectionRequest, relay.OutcomeCarried): {Allowed: paRelayed},

		// Requester to the network, with a request its own workflow makes.
		k("coverage-eligibility", relay.RoleRequester, relay.DirectionRequest, relay.OutcomeOriginated):    {Allowed: paAuthored, Builders: []relay.BuilderID{relay.BuilderSDKEligibility}},
		k("crd-order-dispatch", relay.RoleRequester, relay.DirectionRequest, relay.OutcomeOriginated):      {Allowed: paAuthored, Builders: []relay.BuilderID{relay.BuilderSDKCRDRequest}},
		k("crd-order-select", relay.RoleRequester, relay.DirectionRequest, relay.OutcomeOriginated):        {Allowed: paAuthored, Builders: []relay.BuilderID{relay.BuilderSDKCRDRequest}},
		k("dtr-questionnaire-fetch", relay.RoleRequester, relay.DirectionRequest, relay.OutcomeOriginated): {Allowed: paAuthored, Builders: []relay.BuilderID{relay.BuilderSDKDTRPackage, relay.BuilderDTRNextQuestion}},
		k("patient-dtr", relay.RoleRequester, relay.DirectionRequest, relay.OutcomeOriginated):             {Allowed: paAuthored, Builders: []relay.BuilderID{relay.BuilderSDKPatientDTR}},
		// A submission or update the gateway built is sent as built, or, built
		// at this gateway's line and carried to the payer's through the
		// registered transform (E-09), as the builder's message then that edit.
		k("pas-claim", relay.RoleRequester, relay.DirectionRequest, relay.OutcomeOriginated): {Allowed: paAuthoredOrTransformed, Edits: paTransform, Builders: []relay.BuilderID{relay.BuilderSDKPASSubmit}, InputEdits: paEvidenceInputEdits},
		// An inquiry the requester's own workflow makes: the gateway asks a payer
		// about an authorization it pended, on behalf of a participant whose
		// system is not the one asking. The participant's own inquiry is carried,
		// not authored, and has its own row above.
		k("pas-claim-inquire", relay.RoleRequester, relay.DirectionRequest, relay.OutcomeOriginated): {Allowed: paAuthored, Builders: []relay.BuilderID{relay.BuilderSDKPASInquiry}},
		k("pas-claim-update", relay.RoleRequester, relay.DirectionRequest, relay.OutcomeOriginated):  {Allowed: paAuthoredOrTransformed, Edits: paTransform, Builders: []relay.BuilderID{relay.BuilderSDKPASUpdate}, InputEdits: paUpdateInputEdits},

		// Requester to its participant's system: the recipient's answer,
		// exactly as it arrived, apart from one IG-line bridge.
		k("crd-order-dispatch", relay.RoleRequester, relay.DirectionResponse, relay.OutcomeAnswered): {Allowed: paRelayed},
		k("crd-order-select", relay.RoleRequester, relay.DirectionResponse, relay.OutcomeAnswered):   {Allowed: paRelayed},
		// A questionnaire package answer from another DTR line reaches the
		// requester's system under its own line's parameter names.
		// Its adaptive addresses are re-keyed to the network (E-12).
		k("dtr-questionnaire-fetch", relay.RoleRequester, relay.DirectionResponse, relay.OutcomeAnswered): {
			Allowed: []relay.Ownership{relay.OwnershipRelayed, relay.OwnershipEdited},
			Edits:   []relay.EditID{relay.EditDTRAnswerLineNames, relay.EditDTRAdaptiveAddressRekey},
		},
		// A PAS answer reaches the requester's system with a pend's
		// documentation return address re-keyed to the network; the answer
		// to a payer's attachment-request Task, with a Location naming the
		// Task at the payer gateway's base for the provider (E-16).
		k("pas-claim", relay.RoleRequester, relay.DirectionResponse, relay.OutcomeAnswered):               paPendRekeyed,
		k("pas-claim-inquire", relay.RoleRequester, relay.DirectionResponse, relay.OutcomeAnswered):       paPendRekeyed,
		k("coverage-eligibility", relay.RoleRequester, relay.DirectionResponse, relay.OutcomeAnswered):    {Allowed: paRelayed},
		k("pas-claim-update", relay.RoleRequester, relay.DirectionResponse, relay.OutcomeAnswered):        paPendRekeyed,
		k("cdex-attachment-submit", relay.RoleRequester, relay.DirectionResponse, relay.OutcomeAnswered):  {Allowed: paRelayed},
		k("cdex-attachment-request", relay.RoleRequester, relay.DirectionResponse, relay.OutcomeAnswered): paTaskLocated,
		k("cdex-task-status", relay.RoleRequester, relay.DirectionResponse, relay.OutcomeAnswered):        {Allowed: paRelayed},
		// The provider's answer to the payer's Subscription interaction,
		// relayed to the payer's system exactly, with its Subscriptions
		// restored and its addresses re-keyed (E-20), and a create's or
		// update's Location written (E-23).
		k("cdex-task-subscribe", relay.RoleRequester, relay.DirectionResponse, relay.OutcomeAnswered): paSubscriptionRestored,
		// The payer's answer to a provider's Subscription interaction, relayed
		// to the provider's system exactly, with its Subscriptions restored and
		// its addresses re-keyed (E-20), and a create's or update's Location
		// written (E-23).
		k("pas-subscription-subscribe", relay.RoleRequester, relay.DirectionResponse, relay.OutcomeAnswered): paSubscriptionRestored,
		// The payer endpoint's answer to a notification, relayed to the
		// provider's system exactly.
		k("cdex-task-signal", relay.RoleRequester, relay.DirectionResponse, relay.OutcomeAnswered):        {Allowed: paRelayed},
		k("pas-subscription-signal", relay.RoleRequester, relay.DirectionResponse, relay.OutcomeAnswered): {Allowed: paRelayed},
		k("pas-subscription-notify", relay.RoleRequester, relay.DirectionResponse, relay.OutcomeAnswered): {Allowed: paRelayed},
		// The payer's expansion, and its answer to an error report, reach the
		// DTR client exactly: no gateway reads or edits either.
		k("dtr-valueset-expand", relay.RoleRequester, relay.DirectionResponse, relay.OutcomeAnswered):         {Allowed: paRelayed},
		k("dtr-questionnaire-error-log", relay.RoleRequester, relay.DirectionResponse, relay.OutcomeAnswered): {Allowed: paRelayed},

		// Recipient to its participant's system, carrying the network's
		// request. A CDS Hooks request is relayed exactly. A
		// prior-authorization Bundle, an inquiry and a questionnaire
		// operation's own input can carry a questionnaire back to the payer:
		// each is relayed exactly, or with the adaptive addresses this payer
		// issued restored (E-13).
		k("crd-order-dispatch", relay.RoleRecipient, relay.DirectionRequest, relay.OutcomeCarried): {Allowed: paRelayed},
		k("crd-order-select", relay.RoleRecipient, relay.DirectionRequest, relay.OutcomeCarried):   {Allowed: paRelayed},
		k("dtr-questionnaire-fetch", relay.RoleRecipient, relay.DirectionRequest, relay.OutcomeCarried): {
			Allowed: []relay.Ownership{relay.OwnershipRelayed, relay.OwnershipEdited}, Edits: paAddressRestored,
		},
		k("pas-claim", relay.RoleRecipient, relay.DirectionRequest, relay.OutcomeCarried): {
			Allowed: []relay.Ownership{relay.OwnershipRelayed, relay.OwnershipEdited}, Edits: paAddressRestored,
		},
		k("pas-claim-update", relay.RoleRecipient, relay.DirectionRequest, relay.OutcomeCarried): {
			Allowed: []relay.Ownership{relay.OwnershipRelayed, relay.OwnershipEdited}, Edits: paAddressRestored,
		},
		k("pas-claim-inquire", relay.RoleRecipient, relay.DirectionRequest, relay.OutcomeCarried): {
			Allowed: []relay.Ownership{relay.OwnershipRelayed, relay.OwnershipEdited}, Edits: paAddressRestored,
		},
		// A coverage-eligibility request goes to the payer's own system only when
		// the payer declares its own eligibility endpoint, and then exactly.
		k("coverage-eligibility", relay.RoleRecipient, relay.DirectionRequest, relay.OutcomeCarried): {Allowed: paRelayed},
		// A CDex submission is sent to the payer's own $submit-attachment
		// exactly, or with the adaptive addresses this payer issued restored
		// (E-13).
		k("cdex-attachment-submit", relay.RoleRecipient, relay.DirectionRequest, relay.OutcomeCarried): {
			Allowed: []relay.Ownership{relay.OwnershipRelayed, relay.OwnershipEdited}, Edits: paAddressRestored,
		},
		// A payer's attachment-request Task goes to the provider's own Task
		// endpoint exactly, or with its payer-url re-keyed (E-11).
		k("cdex-attachment-request", relay.RoleRecipient, relay.DirectionRequest, relay.OutcomeCarried): paTaskRekeyed,
		// A payer's read of its Task goes to the provider's own system
		// exactly: a read with no body, at the path its frame names.
		k("cdex-task-status", relay.RoleRecipient, relay.DirectionRequest, relay.OutcomeCarried): {Allowed: paRelayed},
		// A payer's Subscription interaction goes to the provider's own
		// system exactly, or a create or update with its channel re-keyed to
		// this gateway's notification address (E-19), or a search with its
		// url re-keyed to that address (E-21). The subscriber's half (its
		// requester rows) comes with the release that serves it.
		k("cdex-task-subscribe", relay.RoleRecipient, relay.DirectionRequest, relay.OutcomeCarried): paSubscriptionRekeyed,
		// A provider's CDex Task notification goes to the payer's own
		// notification endpoint exactly, or with its addresses into the
		// provider's server re-keyed to this gateway's base for the provider
		// (E-17).
		k("cdex-task-signal", relay.RoleRecipient, relay.DirectionRequest, relay.OutcomeCarried): paNotificationRekeyed,
		// A PAS notification is delivered as the payer's system sent it: no
		// gateway edits one.
		k("pas-subscription-signal", relay.RoleRecipient, relay.DirectionRequest, relay.OutcomeCarried): {Allowed: paRelayed},
		// A PAS content notification is delivered with E-22 made on its
		// decision's payer-url, as E-10 is made on the payer's answer.
		k("pas-subscription-notify", relay.RoleRecipient, relay.DirectionRequest, relay.OutcomeCarried): paNotifiedRekeyed,
		// A provider's Subscription interaction on the PAS topic goes to the
		// payer's own system exactly, or with its channel (E-19) or its
		// search's url (E-21) re-keyed, as a payer's on the HRex Task topic
		// does at a provider. The subscriber's half comes with the release
		// that serves it.
		k("pas-subscription-subscribe", relay.RoleRecipient, relay.DirectionRequest, relay.OutcomeCarried): paSubscriptionRekeyed,
		// A DTR client's $expand and error report go to the payer's own DTR
		// base exactly.
		k("dtr-valueset-expand", relay.RoleRecipient, relay.DirectionRequest, relay.OutcomeCarried):         {Allowed: paRelayed},
		k("dtr-questionnaire-error-log", relay.RoleRecipient, relay.DirectionRequest, relay.OutcomeCarried): {Allowed: paRelayed},

		// Recipient to the network, answering. Patient-authored answers are
		// the gateway's own messages; eligibility is the
		// gateway's own answer from the payer's records, or the payer's answer
		// relayed when the payer declares its own endpoint; the others are the
		// participant's answer, relayed: on the CDS Hooks, DTR, PAS, relayed
		// eligibility and CDex submission legs, exactly, or without a Location
		// its system answered with (E-24).
		k("coverage-eligibility", relay.RoleRecipient, relay.DirectionResponse, relay.OutcomeAnswered): {
			Allowed:  []relay.Ownership{relay.OwnershipAuthored, relay.OwnershipRelayed, relay.OwnershipEdited},
			Edits:    []relay.EditID{relay.EditAnswerLocationRemove},
			Builders: []relay.BuilderID{relay.BuilderSDKEligibility},
		},
		k("crd-order-dispatch", relay.RoleRecipient, relay.DirectionResponse, relay.OutcomeAnswered):      paLocationRemoved,
		k("crd-order-select", relay.RoleRecipient, relay.DirectionResponse, relay.OutcomeAnswered):        paLocationRemoved,
		k("dtr-questionnaire-fetch", relay.RoleRecipient, relay.DirectionResponse, relay.OutcomeAnswered): paLocationRemoved,
		// The payer's expansion and its answer to an error report are its own
		// messages, relayed exactly or without a Location its system answered
		// with (E-24); nothing may author one.
		k("dtr-valueset-expand", relay.RoleRecipient, relay.DirectionResponse, relay.OutcomeAnswered):         paLocationRemoved,
		k("dtr-questionnaire-error-log", relay.RoleRecipient, relay.DirectionResponse, relay.OutcomeAnswered): paLocationRemoved,
		k("patient-dtr", relay.RoleRecipient, relay.DirectionResponse, relay.OutcomeAnswered):                 {Allowed: paAuthored, Builders: []relay.BuilderID{relay.BuilderSDKPatientDTR}},
		k("pas-claim", relay.RoleRecipient, relay.DirectionResponse, relay.OutcomeAnswered):                   paLocationRemoved,
		k("pas-claim-update", relay.RoleRecipient, relay.DirectionResponse, relay.OutcomeAnswered):            paLocationRemoved,
		// An inquiry's answer is the payer's own message, relayed. No builder is
		// listed: this leg has never rebuilt an answer, so nothing may author one.
		k("pas-claim-inquire", relay.RoleRecipient, relay.DirectionResponse, relay.OutcomeAnswered): paLocationRemoved,
		// A submission's answer is the payer's own message, relayed, or without
		// its Location (E-24); nothing may author one.
		k("cdex-attachment-submit", relay.RoleRecipient, relay.DirectionResponse, relay.OutcomeAnswered): paLocationRemoved,
		// The provider's answer to the Task is its own message, relayed; nothing
		// may author one.
		k("cdex-attachment-request", relay.RoleRecipient, relay.DirectionResponse, relay.OutcomeAnswered): {Allowed: paRelayed},
		// The Task the provider's system answers a read with is its own
		// message, relayed; nothing may author one. The network's 404 for a
		// Task the payer may not be delivered is this gateway's refusal.
		k("cdex-task-status", relay.RoleRecipient, relay.DirectionResponse, relay.OutcomeAnswered): {Allowed: paRelayed},
		// The provider's answer on a Subscription interaction is its own
		// message, relayed; nothing may author one. The network's 404 for a
		// Subscription not the subscriber's is this gateway's refusal.
		k("cdex-task-subscribe", relay.RoleRecipient, relay.DirectionResponse, relay.OutcomeAnswered): {Allowed: paRelayed},
		// The payer endpoint's answer to a notification is its own message,
		// relayed; nothing may author one.
		k("cdex-task-signal", relay.RoleRecipient, relay.DirectionResponse, relay.OutcomeAnswered):        {Allowed: paRelayed},
		k("pas-subscription-signal", relay.RoleRecipient, relay.DirectionResponse, relay.OutcomeAnswered): {Allowed: paRelayed},
		k("pas-subscription-notify", relay.RoleRecipient, relay.DirectionResponse, relay.OutcomeAnswered): {Allowed: paRelayed},
		// The payer's answer on a provider's Subscription interaction is its
		// own message, relayed; nothing may author one. The network's 404 for
		// a Subscription not the provider's is this gateway's refusal.
		k("pas-subscription-subscribe", relay.RoleRecipient, relay.DirectionResponse, relay.OutcomeAnswered): {Allowed: paRelayed},
	}
	// An application error from the participant's system is relayed exactly
	// as it answered (for coverage-eligibility, from a payer that declares its
	// own endpoint), an empty body included, to a requester that negotiated a
	// frame. A requester that did not cannot receive it: the gateway checks
	// the error under this key, then answers with its own refusal under the
	// refused key, so the participant's bytes never leave it unsealed.
	for _, leg := range []string{"cdex-attachment-request", "cdex-attachment-submit", "cdex-task-signal", "cdex-task-status", "cdex-task-subscribe", "coverage-eligibility", "crd-order-dispatch", "crd-order-select", "dtr-questionnaire-error-log", "dtr-questionnaire-fetch", "dtr-valueset-expand", "pas-claim", "pas-claim-inquire", "pas-claim-update", "pas-subscription-notify", "pas-subscription-signal", "pas-subscription-subscribe"} {
		m[k(leg, relay.RoleRecipient, relay.DirectionResponse, relay.OutcomeUpstreamError)] = relay.Rule{Allowed: paRelayed}
	}
	return m
}()

var (
	paRelayed = []relay.Ownership{relay.OwnershipRelayed}
	// paLocationRemoved is a participant's answer relayed exactly, or without
	// the Location its system answered with (E-24). The rule cannot see the
	// answer's headers: that a Location was stated is relayedAnswer's to
	// check (statesLocation), and the removal changes no byte either way.
	paLocationRemoved = relay.Rule{Allowed: []relay.Ownership{relay.OwnershipRelayed, relay.OwnershipEdited}, Edits: []relay.EditID{relay.EditAnswerLocationRemove}}
	paAuthored        = []relay.Ownership{relay.OwnershipAuthored}
	// paAuthoredOrTransformed and paTransform are the gateway's own message,
	// as built or carried to another IG line by the registered transform.
	paAuthoredOrTransformed = []relay.Ownership{relay.OwnershipAuthored, relay.OwnershipEdited}
	paTransform             = []relay.EditID{relay.EditRegisteredTransform}
	// paEvidenceInputEdits: a PAS submission or update the gateway builds may
	// carry a record from the participant's own system E-06 re-pointed
	// (relay.InputEdited).
	paEvidenceInputEdits = []relay.EditID{relay.EditEvidenceSubjectRekey}
	// paUpdateInputEdits: a PAS update the gateway builds may also carry a
	// facility's report E-14 re-pointed at the Claim's patient.
	paUpdateInputEdits = []relay.EditID{relay.EditEvidenceSubjectRekey, relay.EditFacilityReportSubjectRekey}
	// paAddressRestored is a request that can carry a questionnaire back to
	// the payer: relayed exactly, or with the adaptive addresses this payer
	// issued restored (E-13).
	paAddressRestored = []relay.EditID{relay.EditDTRAdaptiveAddressRestore}
	// paPendRekeyed is a PAS answer relayed exactly or with a pend's
	// payer-url re-keyed to the network return path.
	paPendRekeyed = relay.Rule{Allowed: []relay.Ownership{relay.OwnershipRelayed, relay.OwnershipEdited},
		Edits: []relay.EditID{relay.EditPASPendReturnRekey}}
	// paTaskLocated is the answer to a payer's attachment-request Task relayed
	// to its system exactly, or with a Location naming the Task at the payer
	// gateway's base for the provider (E-16), its body unchanged.
	paTaskLocated = relay.Rule{Allowed: []relay.Ownership{relay.OwnershipRelayed, relay.OwnershipEdited},
		Edits: []relay.EditID{relay.EditCDexTaskLocationRekey}}
	// paTaskRekeyed is a payer's attachment-request Task forwarded to the
	// provider's own system exactly or with its payer-url re-keyed to the
	// network return path (E-11).
	paTaskRekeyed = relay.Rule{Allowed: []relay.Ownership{relay.OwnershipRelayed, relay.OwnershipEdited},
		Edits: []relay.EditID{relay.EditCDexTaskReturnRekey}}
	// paSubscriptionRekeyed is a payer's Subscription interaction forwarded to
	// the provider's own system exactly, with a create's or update's channel
	// re-keyed (E-19), or with a search's url re-keyed (E-21).
	paSubscriptionRekeyed = relay.Rule{Allowed: []relay.Ownership{relay.OwnershipRelayed, relay.OwnershipEdited},
		Edits: []relay.EditID{relay.EditSubscriptionEndpointRekey, relay.EditSubscriptionURLSearchRekey}}
	// paSubscriptionSealed is a subscriber's Subscription interaction its
	// gateway sends exactly, or with a create's or update's channel sealed
	// (E-18).
	paSubscriptionSealed = relay.Rule{Allowed: []relay.Ownership{relay.OwnershipRelayed, relay.OwnershipEdited},
		Edits: []relay.EditID{relay.EditSubscriptionHeaderSeal}}
	// paNotificationRekeyed is a provider's CDex Task notification delivered
	// to the payer's own notification endpoint exactly, or with its addresses
	// into the provider's server re-keyed (E-17).
	paNotificationRekeyed = relay.Rule{Allowed: []relay.Ownership{relay.OwnershipRelayed, relay.OwnershipEdited},
		Edits: []relay.EditID{relay.EditCDexTaskNotificationAddressRekey}}
	// paNotifiedRekeyed is a payer's PAS content notification delivered to
	// the provider's system exactly, or with its decision's payer-url
	// re-keyed to the network return path (E-22).
	paNotifiedRekeyed = relay.Rule{Allowed: []relay.Ownership{relay.OwnershipRelayed, relay.OwnershipEdited},
		Edits: []relay.EditID{relay.EditPASNotifiedReturnRekey}}
	// paSubscriptionRestored is the notifier's answer on a Subscription
	// interaction relayed to the subscriber's system exactly, restored
	// (E-20), with a Location (E-23), or both.
	paSubscriptionRestored = relay.Rule{Allowed: []relay.Ownership{relay.OwnershipRelayed, relay.OwnershipEdited},
		Edits: []relay.EditID{relay.EditSubscriptionEndpointRestore, relay.EditSubscriptionLocationRekey}}
)
