// Package pastopic is the PAS topic as the network carries it: a provider's topic
// Subscription, at a
// payer's base, to the results of the prior authorizations its system sent.
// Its subscribe leg is pas-subscription-subscribe; a full-resource
// notification rides pas-subscription-notify, and every other notification
// (a handshake, a heartbeat, an id-only event) rides pas-subscription-signal.
package pastopic

import (
	"encoding/json"
	"net/http"
	"regexp"
	"slices"
	"strings"

	"github.com/SmartHealthNetwork/shn-gateway/internal/jsonmember"
	"github.com/SmartHealthNetwork/shn-gateway/pa/subscription"
	"github.com/SmartHealthNetwork/shn-gateway/recording"
)

const (
	// Canonical is the PAS topic's canonical, the same at every PAS line the
	// network carries (2.0.1, 2.1.0 and 2.2.1).
	Canonical = "http://hl7.org/fhir/us/davinci-pas/SubscriptionTopic/PASSubscriptionTopic"
	// TokenValue is the topic's notification-address segment and
	// subscription.Binding.Topic.
	TokenValue = "pas"
	// SubscribeLeg is the topic's subscribe leg.
	SubscribeLeg = "pas-subscription-subscribe"
	// ContentLeg is the topic's notify leg, which a full-resource
	// notification rides.
	ContentLeg = "pas-subscription-notify"
	// SignalLeg is the topic's signal leg, which every no-content
	// notification rides.
	SignalLeg = "pas-subscription-signal"
	// FilterParameter is the PAS specification's name for the one filter a
	// PAS Subscription names, the sending organization's identifier:
	// org-identifier (spec-58), as the reference payer reads it.
	FilterParameter = "org-identifier"
	// topicFilterParameter is the same filter as the PAS topic's own
	// canFilterBy names it, and the IG's example Subscriptions use it, at
	// 2.0.1, 2.1.0 and 2.2.1: orgIdentifier.
	topicFilterParameter = "orgIdentifier"
	// narrativeFilterParameter is the name PAS 2.0.1's narrative gives the
	// organization filter: identifier. The subscribe leg settles no IG line,
	// so the gateway cannot tell whether a payer's system reads it as the
	// organization filter, and it is never carried.
	narrativeFilterParameter = "identifier"
	// triggerResource is the one resource the PAS topic triggers on, its
	// eventTrigger's resource in Basic-PASSubscriptionTopic.json at 2.0.1,
	// 2.1.0 and 2.2.1 alike. A filter applies only to the resources it is
	// listed for (R5 Subscription.filterBy), so an organization filter scoped
	// to another resource would not hold the notifications to the
	// subscriber's own.
	triggerResource = "ClaimResponse"
)

// orgFilterNames are the names of the organization filter, each the same
// filter at every PAS line: the specification's and the topic's.
const orgFilterNames = FilterParameter + " or " + topicFilterParameter

// isOrgFilter reports whether name is the organization filter's, as the
// specification (FilterParameter) or the topic (topicFilterParameter) spells
// it, exactly.
func isOrgFilter(name string) bool {
	return name == FilterParameter || name == topicFilterParameter
}

// orgFilterKeys are the closed list of names the PAS IG gives the
// organization filter at any line, each as orgFilterKey reduces it.
var orgFilterKeys = []string{orgFilterKey(FilterParameter), orgFilterKey(topicFilterParameter), orgFilterKey(narrativeFilterParameter)}

// orgFilterKey reduces a parameter name as a lenient reader could take it:
// case folded, with its hyphens and underscores dropped.
func orgFilterKey(name string) string {
	return strings.NewReplacer("-", "", "_", "").Replace(strings.ToLower(name))
}

// readableAsOrgFilter reports whether a payer's system could read p as the
// organization filter: its name, or the name after a leading resource type
// and "." (the Backport IG's [resourceType].[filterParameter]), equals a
// name in orgFilterKeys as orgFilterKey reduces both, whatever its modifier.
// It compares whole names against a closed list; a chained name such as
// patient.identifier, whose first segment is a search parameter and not a
// resource type, is another parameter.
func readableAsOrgFilter(p subscription.FilterParam) bool {
	name := p.Name
	if rt, rest, ok := strings.Cut(name, "."); ok && resourceTypeName(rt) {
		name = rest
	}
	return slices.Contains(orgFilterKeys, orgFilterKey(name))
}

// resourceTypeSpelling is how a FHIR resource type is spelled: an ASCII
// capital, then ASCII letters.
var resourceTypeSpelling = regexp.MustCompile(`^[A-Z][A-Za-z]*$`)

// resourceTypeName reports whether s is spelled as a FHIR resource type is.
func resourceTypeName(s string) bool {
	return resourceTypeSpelling.MatchString(s)
}

// Topic is the PAS topic, as subscription.Topic.
type Topic struct{}

var _ subscription.Topic = Topic{}

// Token is the topic's notification-address segment.
func (Topic) Token() string { return TokenValue }

// Canonical is the topic's criteria canonical.
func (Topic) Canonical() string { return Canonical }

// Contents are full-resource and id-only: the network carries every line, and
// refusing a 2.0.1 pair's id-only for 2.2.1's full-resource rule would refuse
// a pair for its line. Which content a pair uses is the
// notifier's to accept or refuse by its line.
func (Topic) Contents() []string { return []string{"full-resource", "id-only"} }

// Extensions is none: the PAS Subscription profile (2.1.0 and 2.2.1; 2.0.1
// has none) constrains only the Backport IG's filter-criteria and
// payload-content extensions, so only the Backport IG's allowlisted
// extensions are carried.
func (Topic) Extensions() []string { return nil }

// CheckFilter is the filter rule for the PAS topic. A Subscription's filters
// are a conjunction (R5 Subscription.filterBy: every filter that applies to a
// resource must match), so beside the organization filter another parameter
// can only narrow what the payer sends, unless the payer's system could read
// it as the organization filter in place of the one checked here
// (readableAsOrgFilter). The filter names exactly one parameter a payer's
// system could read as the organization filter, and it is the organization
// filter itself: named org-identifier (the specification's spelling) or
// orgIdentifier (the topic's canFilterBy and the IG's examples), exactly, one
// filter at every line, with no modifier, in a filter-criteria that names no
// resource type or the topic's trigger resource, ClaimResponse, each of its
// values an identifier the registry attests for the authenticated provider
// (subscription.Holder.ProviderIDs). A system|value pair must equal an
// attested pair (subscription.MatchIdentifiers). A value with no system, as
// the PAS specification names the filter's values (spec-58: the sending
// system's identifier), must equal the value of an identifier attested for
// the provider, in whatever system it is attested. In a direct connection the
// payer enforces spec-59 because it knows its caller. Through the network the
// payer's gateway names the caller to the payer's system (the requester
// statement, engine.RequesterHeader), and the network still holds the value to
// the caller's attested identifiers: the filter is what keeps the network's
// delivery to the provider a notification is for. Today the registry attests NPIs only, so a
// value with no system is carried only when it is one of the provider's
// attested NPIs. Every value of a list is held to it, since a list is an OR.
// Anything else is refused 403, recorded authority: both spellings at once,
// which is the filter twice, and identifier, 2.0.1's narrative's name, beside
// either, among it. Every other parameter, with any modifier and any values,
// is carried, and the payer's own system answers it. A name or a value is
// never rewritten: a request that passes is carried as sent.
func (Topic) CheckFilter(subscriber subscription.Holder, params []subscription.FilterParam) *subscription.Refusal {
	var orgs []subscription.FilterParam
	for _, p := range params {
		if readableAsOrgFilter(p) {
			orgs = append(orgs, p)
		}
	}
	switch len(orgs) {
	case 0:
		return refusal("its filter names no " + orgFilterNames + ", which a Subscription to the PAS topic must")
	case 1:
	default:
		names := make([]string, len(orgs))
		for i, p := range orgs {
			names[i] = filterName(p)
		}
		return refusal("its filter names the organization filter (" + orgFilterNames + ") more than once, counting each name a payer's system could read as it: " + strings.Join(names, ", "))
	}
	o := orgs[0]
	if !isOrgFilter(o.Name) || o.Modifier != "" {
		return refusal("its filter names " + filterName(o) + ", which a payer's system could read as the organization filter; the organization filter is " + orgFilterNames + ", exactly, with no modifier")
	}
	if o.ResourceType != "" && o.ResourceType != triggerResource {
		return refusal("its organization filter is listed for " + o.ResourceType + ", a resource the PAS topic does not trigger on, so it would not hold the notifications to the subscriber's own; list it for no resource type, or " + triggerResource)
	}
	var pairs []subscription.FilterValue
	for _, v := range o.Values {
		if v.HasSystem {
			pairs = append(pairs, v)
			continue
		}
		if r := checkBare(subscriber, o.Name, v); r != nil {
			return r
		}
	}
	if len(pairs) == 0 && len(o.Values) > 0 {
		return nil
	}
	return subscription.MatchIdentifiers(pairs, subscriber.ProviderIDs)
}

// checkBare is CheckFilter's rule on one value with no system of the filter
// named name: it is carried when it equals the value of an identifier
// attested for the subscriber, and refused 403, recorded authority, otherwise.
func checkBare(subscriber subscription.Holder, name string, v subscription.FilterValue) *subscription.Refusal {
	if slices.ContainsFunc(subscriber.ProviderIDs, func(a subscription.Identifier) bool {
		return a.Value == v.Value
	}) {
		return nil
	}
	return &subscription.Refusal{Status: http.StatusForbidden, Primitive: recording.RefusalAuthority,
		Reason: "the Subscription's " + name + " names " + v.Value + " with no system, which is not an identifier attested for the subscriber; name one of its attested identifiers, with or without its system"}
}

func filterName(p subscription.FilterParam) string {
	if p.Modifier == "" {
		return p.Name
	}
	return p.Name + ":" + p.Modifier
}

func refusal(reason string) *subscription.Refusal {
	return &subscription.Refusal{Status: http.StatusForbidden, Primitive: recording.RefusalAuthority,
		Reason: "the Subscription is outside the shape this network carries: " + reason}
}

// SubscribeLeg is the subscribe leg's flat transaction type.
func (Topic) SubscribeLeg() string { return SubscribeLeg }

// ContentLeg is the notify leg's flat transaction type, which a full-resource
// notification rides.
func (Topic) ContentLeg() string { return ContentLeg }

// SignalLeg is the signal leg's flat transaction type.
func (Topic) SignalLeg() string { return SignalLeg }

// NotificationShape is the PAS topic's, as its pinned definitions declare
// it (Basic-PASSubscriptionTopic.json in hl7.fhir.us.davinci-pas 2.0.1, 2.1.0
// and 2.2.1, the packages gateway/deploy/validator pins): 2.1.0 and 2.2.1
// declare a notificationShape on Bundle (the PAS Response Bundle), and 2.0.1
// declares none and no resourceTrigger, its one eventTrigger naming
// ClaimResponse. A focus is either; no additional-context is declared, so any
// is refused.
func (Topic) NotificationShape() subscription.NotificationShape {
	return subscription.NotificationShape{Topic: Canonical, Focus: []string{"Bundle", "ClaimResponse"}}
}

// CheckContent is the authority check on a content notification, a network
// rule at every conformance level. It reads every ClaimResponse the
// notification carries, wherever it sits (subscription.Notification.Resources:
// an entry's resource, an entry of a PAS Response Bundle at any depth, a
// parameter's resource, an entry's response.outcome, a contained resource, any
// other member; its resourceType and every member name compared under case
// folding). Each receiver code one names, as its TransmissionIdentifiers
// extension's applicationReceiverCode, must name an identifier the registry
// attests for the subscriber, by CheckFilter's rule: a value with no system
// equals the value of an attested identifier, and a system|value pair equals
// an attested pair. The code is the provider's own sending-system code turned
// round, the value its Subscription's organization filter named, so a
// ClaimResponse it names as another's is not the subscriber's: a code that
// names another identifier, a receiver code with no string value or with a
// value[x] beside its valueString, extensions that are not an array of
// objects, and a notification whose resources cannot be read are each refused
// 403, recorded authority, and nothing reaches the subscriber. A notification
// that carries no ClaimResponse names no receiver to check; the content leg's
// patient bind refuses it, since the leg's patient is the one its
// ClaimResponse names.
//
// A ClaimResponse that names no receiver code is checked no further here: the
// extension is not in PAS 2.0.1 or 2.1.0 and is 0..1 at 2.2.1, so a payer's
// decision commonly names none. The notification address the payer's gateway
// minted for the one Subscription still holds it to that subscriber, and the
// payer's system chose the decision by that Subscription's own filter, as it
// does for a direct pair. It reads that one field to decide authority; it
// judges nothing else about the payload.
func (Topic) CheckContent(subscriber subscription.Holder, n *subscription.Notification) *subscription.Refusal {
	resources, rf := n.Resources()
	if rf != nil {
		return contentRefusal(rf.Reason)
	}
	for _, res := range resources {
		if !res.TypeIs("ClaimResponse") {
			continue
		}
		var r map[string]any
		if json.Unmarshal(res.Raw, &r) != nil {
			return contentRefusal("a ClaimResponse it carries cannot be read, so it cannot be shown to be the subscriber's")
		}
		codes, ok := receiverCodes(r)
		if !ok {
			return contentRefusal("a ClaimResponse names its " + ReceiverCode + " in a form the network cannot read (not an array of extension objects, or a value other than a lone valueString), so it cannot be shown to be the subscriber's")
		}
		for _, c := range codes {
			if !attested(subscriber, c) {
				return contentRefusal("a ClaimResponse's " + ReceiverCode + " " + c + " is not an identifier attested for the subscriber")
			}
		}
	}
	return nil
}

// TransmissionIdentifiersURL is the PAS extension a ClaimResponse names its
// sender and receiver codes in.
const TransmissionIdentifiersURL = "http://hl7.org/fhir/us/davinci-pas/StructureDefinition/extension-TransmissionIdentifiers"

// ReceiverCode is the TransmissionIdentifiers sub-extension that names the
// response's receiver.
const ReceiverCode = "applicationReceiverCode"

// receiverCodes are the applicationReceiverCode values r names, each the
// valueString of the sub-extension of its TransmissionIdentifiers extension,
// every member name compared under case folding, as a lenient reader takes
// them. ok is false when a receiver sub-extension names its value by no
// non-empty string, or carries a value[x] beside valueString (otherValue), or
// when r's extensions, or a TransmissionIdentifiers extension's own, are not
// an array of objects, as a lenient reader may still take a receiver from a
// lone object: a receiver the check cannot read, which fails closed. Only an
// absent (or null) extension member names no receiver.
func receiverCodes(r map[string]any) (codes []string, ok bool) {
	exts, ok := objects(folded(r, "extension"))
	if !ok {
		return nil, false
	}
	for _, em := range exts {
		if folded(em, "url") != TransmissionIdentifiersURL {
			continue
		}
		subs, ok := objects(folded(em, "extension"))
		if !ok {
			return nil, false
		}
		for _, sm := range subs {
			if folded(sm, "url") != ReceiverCode {
				continue
			}
			v, isString := folded(sm, "valueString").(string)
			if !isString || v == "" || otherValue(sm) {
				return nil, false
			}
			codes = append(codes, v)
		}
	}
	return codes, true
}

// objects reads v, an extension member, as FHIR's array of extension
// objects: nil (absent or null) is none, and anything else that is not an
// array whose every element is an object is unreadable (ok false).
func objects(v any) (ms []map[string]any, ok bool) {
	if v == nil {
		return nil, true
	}
	arr, isArray := v.([]any)
	if !isArray {
		return nil, false
	}
	for _, e := range arr {
		m, isObject := e.(map[string]any)
		if !isObject {
			return nil, false
		}
		ms = append(ms, m)
	}
	return ms, true
}

// otherValue reports whether sub-extension m carries a value[x] other than
// valueString (its member names folded): a receiver a reader could take
// from that value instead, which the check cannot read.
func otherValue(m map[string]any) bool {
	value, valueString := jsonmember.FoldedName("value"), jsonmember.FoldedName("valueString")
	for k := range m {
		if f := jsonmember.FoldedName(k); strings.HasPrefix(f, value) && f != valueString {
			return true
		}
	}
	return false
}

// folded is m's member whose name equals name under case folding
// (jsonmember.FoldedName), nil when it has none. The notification names no
// member twice under folding (subscription.ParseNotification refuses one
// that does), so there is at most one.
func folded(m map[string]any, name string) any {
	want := jsonmember.FoldedName(name)
	for k, v := range m {
		if jsonmember.FoldedName(k) == want {
			return v
		}
	}
	return nil
}

// attested reports whether code names an identifier attested for the
// subscriber, by CheckFilter's rule: system|value equals an attested pair,
// a value with no system the value of one.
func attested(subscriber subscription.Holder, code string) bool {
	system, value, pair := strings.Cut(code, "|")
	return slices.ContainsFunc(subscriber.ProviderIDs, func(a subscription.Identifier) bool {
		if pair {
			return a.System == system && a.Value == value
		}
		return a.Value == code
	})
}

func contentRefusal(reason string) *subscription.Refusal {
	return &subscription.Refusal{Status: http.StatusForbidden, Primitive: recording.RefusalAuthority,
		Reason: "the notification is not shown to be the subscriber's: " + reason}
}
