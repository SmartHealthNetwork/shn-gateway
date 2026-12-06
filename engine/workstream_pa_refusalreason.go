//go:build !shn_coreonly

package engine

// workstream_pa_refusalreason.go — the PA adapter's registered refusal
// reasons (refusalreason.go): its ingress routes' refusals before the request
// reaches the Hub.
const (
	reasonCDexSubmissionTwoWays            refusalReason = errCDexSubmissionTwoWays
	reasonCDexRequestTwoWays               refusalReason = errCDexRequestTwoWays
	reasonEligibilityTwoWays               refusalReason = "it can be read two ways, so it is not read"
	reasonEligibilityAnotherCase           refusalReason = "member names are case-sensitive, so the request names no patient to bind"
	reasonEligibilityReplacedValue         refusalReason = errEligibilityReplacedCharacter
	reasonEligibilityNamesNoOne            refusalReason = errEligibilityNamesNoOne
	reasonCDexNoMember                     refusalReason = errCDexNoMember
	reasonCDexRequestNotTask               refusalReason = errCDexRequestNotTask
	reasonCDexRequestCode                  refusalReason = errCDexRequestCode
	reasonCDexRequestNoPatient             refusalReason = errCDexRequestNoPatient
	reasonNextQuestionNotInput             refusalReason = errNextQuestionNotInput
	reasonNextQuestionTwoWays              refusalReason = errNextQuestionTwoWays
	reasonNextQuestionNoSubject            refusalReason = errNextQuestionNoSubject
	reasonNextQuestionNotPatient           refusalReason = errNextQuestionNotPatient
	reasonNoCoverage                       refusalReason = noCoverageInRequestOrSoR
	reasonNoCoverageToRouteBy              refusalReason = "no coverage to route by"
	reasonCoverageNotSearchable            refusalReason = msgCoverageNotSearchable
	reasonCoverageUnreadable               refusalReason = msgCoverageUnreadable
	reasonCoveragesNameTwoPayers           refusalReason = msgCoveragesNameTwoPayers
	reasonCRDLineUnchanged                 refusalReason = msgCRDLineUnchanged
	reasonDTRLineUnchanged                 refusalReason = msgDTRLineUnchanged
	reasonDTRCallLineUnchanged             refusalReason = msgDTRCallLineUnchanged
	reasonFramedDTRUnsupported             refusalReason = "payer gateway does not support framed DTR operations (upgrade required)"
	reasonCDexReturnPathNoPayer            refusalReason = errCDexReturnPathNoPayer
	reasonCDexSubmissionNoPayer            refusalReason = errCDexSubmissionNoPayer
	reasonCDexRequestNoProvider            refusalReason = errCDexRequestNoProvider
	reasonCDexRequestOwnerUnreadable       refusalReason = errCDexRequestOwnerUnreadable
	reasonCDexRequestOwnerNoProvider       refusalReason = errCDexRequestOwnerNoProvider
	reasonCDexRequestOwnerTwoProviders     refusalReason = errCDexRequestOwnerTwoProviders
	reasonEligibilityTwoPayers             refusalReason = eligibilityBatchTwoPayers
	reasonEligibilityNoPayer               refusalReason = "no payer to route the eligibility request by"
	reasonEligibilityRequestTwoPayers      refusalReason = eligibilityTwoPayers
	reasonEligibilityAmbiguousRef          refusalReason = "ambiguous reference for routing"
	reasonNextQuestionAddress              refusalReason = errNextQuestionAddress
	reasonNextQuestionNoPayer              refusalReason = errNextQuestionNoPayer
	reasonNextQuestionUnknownPayer         refusalReason = errNextQuestionUnknownPayer
	reasonNextQuestionNoSubpath            refusalReason = errNextQuestionNoSubpath
	reasonNextQuestionTwoAddresses         refusalReason = errNextQuestionTwoAddresses
	reasonNextQuestionIssuerConflicted     refusalReason = errNextQuestionIssuerConflicted
	reasonNextQuestionIssuerNotAPayer      refusalReason = errNextQuestionIssuerNotAPayer
	reasonNextQuestionIssuerTooMany        refusalReason = errNextQuestionIssuerTooMany
	reasonAttachmentBudget                 refusalReason = errAttachmentBudget
	reasonAttachmentOverDeclared           refusalReason = errAttachmentTooLarge
	reasonEligibilityBatchLimit            refusalReason = msgEligibilityBatchLimit
	reasonCDexReadPlainBase                refusalReason = errCDexReadPlainBase
	reasonCDexBaseUnknown                  refusalReason = errCDexBaseUnknown
	reasonCDexReadPath                     refusalReason = errCDexReadPath
	reasonCDexReadBody                     refusalReason = errCDexReadBody
	reasonPASBaseNoPayer                   refusalReason = errPASBaseNoPayer
	reasonPASSubscriptionPlainBase         refusalReason = errPASSubscriptionPlainBase
	reasonPASSubscriptionNotFound          refusalReason = errPASSubscriptionNotFound
	reasonPASSubscriptionPlainBaseNotTaken refusalReason = errPASSubscriptionPlainBaseNotTaken
	reasonPASSubscriptionNotFoundNotTaken  refusalReason = errPASSubscriptionNotFoundNotTaken
)

// The provider DTR ingress's refusals of a $questionnaire-package request it
// cannot read whole (workstream_pa_dtr_ingress.go), each made at every level
// on the network primitive named beside it.
const (
	// A request whose patient cannot be read (authority), or that repeats a
	// member name (integrity).
	reasonDTRPackageUnreadable refusalReason = errDTRPackageUnreadable
	// A request past the relay's carrying limits (limit); the answer adds
	// which limit.
	reasonDTRPackagePastLimits refusalReason = "questionnaire-package request is past the relay's carrying limits"
	// A request nothing in which names a patient (authority).
	reasonDTRCannotBind             refusalReason = errDTRCannotBind
	reasonDTRCoverageNamesNoPatient refusalReason = "questionnaire-package coverage names no patient"
	reasonDTROrderNamesNoPatient    refusalReason = "questionnaire-package order names no patient"
	// A coverage parameter that carries no resource, or whose resource is not
	// a Coverage: routing and addressing, not authority. On the provider's
	// side the Coverage names the payer the request is addressed to, so a
	// request whose Coverage cannot be read cannot be addressed (routing).
	reasonDTRCoverageNoResource  refusalReason = errDTRCoverageNoResource
	reasonDTRCoverageNotCoverage refusalReason = errDTRCoverageNotCoverage
	// A coverage's payor reference the resources read do not resolve, in a
	// request part of which could not be read: the payor may be in that
	// part, so the request cannot be addressed (routing), and nothing else is
	// asked, which could address a payer the request contradicts.
	reasonPayorMayBeUnread refusalReason = "the coverage's payor cannot be resolved: part of the request cannot be read, and the payor Organization may be in it"
)

// The provider PAS ingress's refusals of a Claim Bundle it cannot read, each
// on the network primitive named beside it (readConformantPASSubjects).
const (
	// A Bundle that is not one JSON document, whose entry list cannot be
	// read, or with an entry before its Claim that cannot be read: its
	// patient cannot be read (authority). One that repeats a member name
	// (integrity).
	reasonPASBundleUnreadable refusalReason = errPASBundleUnreadable
	reasonPASEntryUnreadable  refusalReason = errPASEntryUnreadable
	// A Bundle past the relay's carrying limits (limit); the answer adds which
	// limit.
	reasonPASBundlePastLimits refusalReason = "PAS request is past the relay's carrying limits"
	// A request that is not a Bundle, or whose Claim names no patient
	// (authority).
	reasonPASNotABundle     refusalReason = errPASNotABundle
	reasonPASNoClaimPatient refusalReason = errPASNoClaimPatient
	// A Bundle that carries no Coverage, or with an entry before its first
	// Coverage that cannot be read, which may be the Coverage the request is
	// routed by: on the provider's side the Coverage's payor addresses the
	// request, so it cannot be addressed (routing).
	reasonPASNoCoverage          refusalReason = errPASNoCoverage
	reasonPASCoverageMayBeUnread refusalReason = errPASCoverageMayBeUnread
	// A Bundle with an entry that cannot be read and may be a Claim, before
	// any Claim carrying related[] is read: whether the request amends a
	// prior authorization, and so which leg and authority it takes, cannot
	// be read (authority).
	reasonPASAmendmentMayBeUnread refusalReason = errPASAmendmentMayBeUnread
	// The update read's refusals on the leg-pick read at the provider's
	// ingress: an update bundle it cannot read, one that is no Bundle, and a
	// Claim whose related[] (the prior authorization an amendment binds, so
	// which leg the request takes) it cannot read (authority).
	reasonPASUpdateBundleUnreadable refusalReason = "parse claim update bundle failed"
	reasonPASUpdateNotABundle       refusalReason = "PAS update request is not a Bundle"
	reasonPASUpdateClaimUnreadable  refusalReason = "parse update Claim entry failed"
	// A URN Claim.patient an entry whose fullUrl cannot be read may answer
	// too: the patient cannot be identified (authority).
	reasonPASPatientReferenceAmbiguous refusalReason = errPASPatientReferenceAmbiguousText
	// A request that cannot be read: authority (no subject can be bound),
	// integrity (a member name repeated) or limit, by the error that read
	// it (unreadableRule, contentReadRule).
	reasonCRDRequestUnreadable        refusalReason = "parse cds request failed"
	reasonCRDNoPatientID              refusalReason = "missing context.patientId"
	reasonCRDUnknownService           refusalReason = "unknown CDS service"
	reasonEligibilityUnreadable       refusalReason = "parse eligibility request failed"
	reasonEligibilityMemberUnreadable refusalReason = "parse member failed"
	reasonPASInquiryUnreadable        refusalReason = "parse inquiry bundle failed"
	reasonPASInquiryNotABundle        refusalReason = "PAS inquiry is not a Bundle"
	reasonPASInquiryEntryUnreadable   refusalReason = "parse inquiry bundle entry failed"
	reasonPASInquiryClaimUnreadable   refusalReason = "parse inquiry Claim failed"
	reasonPASInquiryClaimNoPatient    refusalReason = "PAS inquiry Claim missing patient"
	reasonPASInquiryNoClaimPatient    refusalReason = "PAS inquiry Bundle missing Claim.patient"
)

// The refusals of module 1's scenario routes' requests, before any leg.
const (
	reasonScenarioNoMember          refusalReason = "member is required"
	reasonScenarioNoContinuation    refusalReason = "continuation is required"
	reasonContinuationUnknown       refusalReason = ContinuationUnknownMessage
	reasonContinuationLost          refusalReason = ContinuationLostMessage
	reasonScenarioNoCanaryTwin      refusalReason = "no canary twin for member"
	reasonScenarioUnknownPersonaSet refusalReason = "unknown personaSet"
	reasonScenarioUnknownBranch     refusalReason = "unknown branch"
	reasonScenarioNoPendingScenario refusalReason = "no such pending scenario"
)

// The refusals of a provider ingress route's scope (workstream_pa_routescope.go);
// the plain base's Subscriptions give the Subscription routes' own.
const (
	reasonScopeCDSService  refusalReason = "insufficient_scope: this route, a CDS service, takes a bearer granted " + ProviderUmbrellaScope + "; a resource or wildcard scope does not permit it"
	reasonScopeDTR         refusalReason = "insufficient_scope: this route takes a bearer granted a scope that permits reading a Questionnaire, such as system/Questionnaire.read, system/Questionnaire.r, system/*.read or " + ProviderUmbrellaScope + ", with no query"
	reasonScopePASSubmit   refusalReason = "insufficient_scope: this route takes a bearer granted a scope that permits creating a Claim, such as system/Claim.write, system/Claim.c, system/*.c or " + ProviderUmbrellaScope + ", with no query"
	reasonScopePASInquire  refusalReason = "insufficient_scope: this route takes a bearer granted a scope that permits reading a Claim, such as system/Claim.read, system/Claim.r, system/*.read or " + ProviderUmbrellaScope + ", with no query"
	reasonScopePASPayers   refusalReason = "insufficient_scope: this route lists the payers' PAS bases and takes a bearer granted a scope that a route under those bases takes, with no query, or " + ProviderUmbrellaScope
	reasonScopeCDexPayers  refusalReason = "insufficient_scope: this route lists the payers' attachment addresses and takes a bearer granted a scope that a route under those addresses takes, with no query, or " + ProviderUmbrellaScope
	reasonScopeEligibility refusalReason = "insufficient_scope: this route takes a bearer granted a scope that permits creating a CoverageEligibilityRequest, such as system/CoverageEligibilityRequest.write, system/CoverageEligibilityRequest.c, system/*.c or " + ProviderUmbrellaScope + ", with no query"
	reasonScopeAttachment  refusalReason = "insufficient_scope: this route takes a bearer granted a scope that permits creating a DocumentReference or a QuestionnaireResponse, such as system/DocumentReference.write, system/QuestionnaireResponse.write, system/*.c or " + ProviderUmbrellaScope + ", with no query"
	reasonScopeDTRExpand   refusalReason = "insufficient_scope: this route takes a bearer granted a scope that permits reading a ValueSet, such as system/ValueSet.read, system/ValueSet.r, system/valueset.rs, system/*.read or " + ProviderUmbrellaScope + ", with no query"
)

// The refusals of a DTR client's ValueSet $expand and its
// $log-questionnaire-errors report that only the provider's gateway makes
// (workstream_pa_dtr_terminology.go).
const (
	reasonDTRCallUnknownPayer   refusalReason = errDTRCallUnknownPayer
	reasonDTRExpandNoPayer      refusalReason = errDTRExpandNoPayer
	reasonDTRExpandConflicted   refusalReason = errDTRExpandConflicted
	reasonDTRExpandNotAPayer    refusalReason = errDTRExpandNotAPayer
	reasonDTRExpandTooMany      refusalReason = errDTRExpandTooMany
	reasonDTRErrorLogNoPayer    refusalReason = errDTRErrorLogNoPayer
	reasonDTRErrorLogConflicted refusalReason = errDTRErrorLogConflicted
	reasonDTRErrorLogNotAPayer  refusalReason = errDTRErrorLogNotAPayer
	reasonDTRErrorLogTooMany    refusalReason = errDTRErrorLogTooMany
)

// paRefusalReasons are the PA adapter's registered reasons.
func paRefusalReasons() []refusalReason {
	return []refusalReason{
		reasonCDexSubmissionTwoWays, reasonCDexRequestTwoWays, reasonEligibilityTwoWays,
		reasonEligibilityAnotherCase, reasonEligibilityReplacedValue, reasonEligibilityNamesNoOne, reasonCDexNoMember,
		reasonCDexRequestNotTask, reasonCDexRequestCode, reasonCDexRequestNoPatient,
		reasonNextQuestionNotInput, reasonNextQuestionTwoWays, reasonNextQuestionNoSubject, reasonNextQuestionNotPatient,
		reasonNoCoverage, reasonNoCoverageToRouteBy,
		reasonCoverageNotSearchable, reasonCoverageUnreadable, reasonCoveragesNameTwoPayers,
		reasonCRDLineUnchanged, reasonDTRLineUnchanged, reasonDTRCallLineUnchanged, reasonFramedDTRUnsupported,
		reasonCDexReturnPathNoPayer, reasonCDexSubmissionNoPayer, reasonCDexRequestNoProvider,
		reasonCDexRequestOwnerUnreadable, reasonCDexRequestOwnerNoProvider,
		reasonCDexRequestOwnerTwoProviders, reasonEligibilityTwoPayers, reasonEligibilityNoPayer,
		reasonEligibilityRequestTwoPayers, reasonEligibilityAmbiguousRef, reasonNextQuestionAddress,
		reasonNextQuestionNoPayer, reasonNextQuestionUnknownPayer, reasonNextQuestionNoSubpath, reasonNextQuestionTwoAddresses,
		reasonNextQuestionIssuerConflicted, reasonNextQuestionIssuerNotAPayer, reasonNextQuestionIssuerTooMany,
		reasonAttachmentBudget, reasonAttachmentOverDeclared,
		reasonEligibilityBatchLimit,
		reasonCDexReadPlainBase, reasonCDexBaseUnknown, reasonCDexReadPath, reasonCDexReadBody,
		reasonSubscriberHistory, reasonSubscriberTypeStatus, reasonSubscriberInteraction,
		reasonSubscriberSearch, reasonSubscriberOneEndpoint, reasonSubscriberBody, reasonSubscriberIfMatch, reasonSubscriberPrefer,
		reasonSubscriberEndpoint, reasonSubscriberEndpointLoop, reasonSubscriberSearchLoop, reasonSubscriberNotASubscription, reasonSubscriberHoldsResource,
		reasonCDexSubscriptionPlainCreate, reasonCDexSubscriptionPlainRead,
		reasonScopeSubscriptionCreate, reasonScopeSubscriptionRead, reasonScopeSubscriptionUpdate,
		reasonScopeSubscriptionDelete, reasonScopeSubscriptionSearch,
		reasonNotifyNotANotification, reasonNotifyContent, reasonNotifyShape, reasonNotifyContext, reasonNotifyAddress, reasonNotifyNotRekeyable,
		reasonPASBaseNoPayer, reasonPASSubscriptionPlainBase, reasonPASSubscriptionNotFound,
		reasonPASSubscriptionPlainBaseNotTaken, reasonPASSubscriptionNotFoundNotTaken,
		reasonPASNotifyNotANotification, reasonPASNotifyContext, reasonPASNotifyShape,
		reasonPASNotifyNotSubscribers, reasonPASNotifyNoPatient, reasonPASNotifyOverLimit,
		reasonScopeCDSService, reasonScopeDTR, reasonScopePASSubmit, reasonScopePASInquire,
		reasonScopePASPayers, reasonScopeCDexPayers, reasonScopeEligibility, reasonScopeAttachment,
		reasonScopeDTRExpand,
		reasonDTRCallUnknownPayer,
		reasonDTRExpandNoPayer, reasonDTRExpandConflicted, reasonDTRExpandNotAPayer, reasonDTRExpandTooMany,
		reasonDTRErrorLogNoPayer, reasonDTRErrorLogConflicted, reasonDTRErrorLogNotAPayer, reasonDTRErrorLogTooMany,
		reasonPASSubscriptionNoPayer,
		reasonDTRPackageUnreadable, reasonDTRPackagePastLimits, reasonDTRCannotBind,
		reasonDTRCoverageNamesNoPatient, reasonDTROrderNamesNoPatient,
		reasonDTRCoverageNoResource, reasonDTRCoverageNotCoverage, reasonPayorMayBeUnread,
		reasonPASBundleUnreadable, reasonPASEntryUnreadable, reasonPASBundlePastLimits,
		reasonPASNotABundle, reasonPASNoClaimPatient, reasonPASNoCoverage, reasonPASCoverageMayBeUnread,
		reasonPASAmendmentMayBeUnread,
		reasonPASUpdateBundleUnreadable, reasonPASUpdateNotABundle, reasonPASUpdateClaimUnreadable,
		reasonPASPatientReferenceAmbiguous,
		reasonCRDRequestUnreadable, reasonCRDNoPatientID, reasonCRDUnknownService,
		reasonEligibilityUnreadable, reasonEligibilityMemberUnreadable,
		reasonPASInquiryUnreadable, reasonPASInquiryNotABundle, reasonPASInquiryEntryUnreadable,
		reasonPASInquiryClaimUnreadable, reasonPASInquiryClaimNoPatient, reasonPASInquiryNoClaimPatient,
		reasonScenarioNoMember, reasonScenarioNoContinuation, reasonContinuationUnknown, reasonContinuationLost,
		reasonScenarioNoCanaryTwin, reasonScenarioUnknownPersonaSet, reasonScenarioUnknownBranch,
		reasonScenarioNoPendingScenario,
	}
}

// The subscriber's refusals of its system's Subscription interaction
// (workstream_pa_subscriber.go).
const (
	reasonSubscriberHistory      refusalReason = errSubscriberHistory
	reasonSubscriberTypeStatus   refusalReason = errSubscriberTypeStatus
	reasonSubscriberInteraction  refusalReason = errSubscriberInteraction
	reasonSubscriberSearch       refusalReason = errSubscriberSearch
	reasonSubscriberOneEndpoint  refusalReason = errSubscriberOneEndpoint
	reasonSubscriberBody         refusalReason = errSubscriberBody
	reasonSubscriberIfMatch      refusalReason = errSubscriberIfMatch
	reasonSubscriberPrefer       refusalReason = errSubscriberPrefer
	reasonSubscriberEndpoint     refusalReason = "channel.endpoint must be an absolute https URL with no userinfo, fragment, space or backslash, where notifications are delivered with the network's integrity; nothing was sent"
	reasonSubscriberEndpointLoop refusalReason = "channel.endpoint is a notification address of this network, which would deliver each notification back into the network; nothing was sent"
	reasonSubscriberSearchLoop   refusalReason = "the search's url is a notification address of this network, under which no Subscription of this system is registered (the channel.endpoint its Subscriptions name is its own endpoint); nothing was sent"
	// The body judged by its structure (subscription.ReadSubscription,
	// subscription.CheckNoResource): the leg carries a Subscription alone, and
	// one that holds no resource.
	reasonSubscriberNotASubscription refusalReason = "the body is a resource other than a Subscription, which this leg never carries (per-leg authority); nothing was sent"
	reasonSubscriberHoldsResource    refusalReason = "the Subscription holds a resource, which this leg, naming no patient on either side, never carries (per-leg authority); nothing was sent"
)

// The refusal reasons of the Subscription routes (refusalReasons).
const (
	reasonCDexSubscriptionPlainCreate refusalReason = errCDexSubscriptionPlainCreate
	reasonCDexSubscriptionPlainRead   refusalReason = errCDexSubscriptionPlainRead
	reasonScopeSubscriptionCreate     refusalReason = "insufficient_scope: this route takes a bearer granted a scope that permits creating a Subscription, such as " + SubscriptionWriteScope + ", system/Subscription.c, system/*.c or system/Subscription.*, with no query"
	reasonScopeSubscriptionRead       refusalReason = "insufficient_scope: this route takes a bearer granted a scope that permits reading a Subscription, such as " + SubscriptionReadScope + ", system/Subscription.r, system/*.r or system/Subscription.*, with no query"
	reasonScopeSubscriptionUpdate     refusalReason = "insufficient_scope: this route takes a bearer granted a scope that permits updating a Subscription, such as " + SubscriptionWriteScope + ", system/Subscription.u, system/*.u or system/Subscription.*, with no query"
	reasonScopeSubscriptionDelete     refusalReason = "insufficient_scope: this route takes a bearer granted a scope that permits deleting a Subscription, such as " + SubscriptionWriteScope + ", system/Subscription.d, system/*.d or system/Subscription.*, with no query"
	reasonScopeSubscriptionSearch     refusalReason = "insufficient_scope: this route takes a bearer granted a scope that permits searching Subscriptions, such as " + SubscriptionReadScope + ", system/Subscription.s, system/*.s or system/Subscription.*, with no query"
)

// The notification route's refusals (workstream_pa_cdex_notify.go).
const (
	reasonNotifyNotANotification refusalReason = errNotifyNotANotification
	reasonNotifyContent          refusalReason = errNotifyContent
	reasonNotifyContext          refusalReason = errNotifyContext
	reasonNotifyAddress          refusalReason = errNotifyAddress
	reasonNotifyNotRekeyable     refusalReason = errNotifyNotRekeyable
	reasonNotifyShape            refusalReason = errNotifyShape
)

// The PAS notification route's refusals (workstream_pa_pas_signal.go).
const (
	reasonPASNotifyNotANotification refusalReason = errPASNotifyNotANotification
	reasonPASNotifyContext          refusalReason = errPASNotifyContext
	reasonPASNotifyShape            refusalReason = errPASNotifyShape
	reasonPASNotifyNotSubscribers   refusalReason = errPASNotifyNotSubscribers
	reasonPASNotifyNoPatient        refusalReason = errPASNotifyNoPatient
	reasonPASNotifyOverLimit        refusalReason = errPASNotifyOverLimit
	reasonPASSubscriptionNoPayer    refusalReason = errPASSubscriptionNoPayer
)
