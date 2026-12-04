//go:build !shn_coreonly

package engine

import (
	"bytes"
	"context"
	"net/http"
	"strings"
	"testing"

	shnsdk "github.com/SmartHealthNetwork/shn-sdk"
)

// The rows of a DTR questionnaire-package request the payer gateway's walk
// cannot read whole (bindPackageParameters). The request's subject is its
// first coverage's beneficiary, else the first patient it names, so where the
// walk stops before a coverage has bound the subject, whose request it is is
// unknown: the leg's authority cannot be bound, refused at every level and
// recorded as authority, never read as naming no patient. Once a coverage has
// bound the subject nothing unread can change it: the rest is the request's
// own shape (RuleRequestShape), carried as sent at none, recorded at observe,
// refused at structural and strict. A body that cannot be read one way only is
// refused on message integrity, and one past the relay's carrying limits on
// limit, both at every level.

// dtrStopOwn is the coverage that binds the request's subject.
var dtrStopOwn = resourceParam("coverage", dtrCoverage("cov-1", dtrFrameMember))

// dtrStops are the shapes the walk cannot read past, each as one parameter.
var dtrStops = map[string]struct {
	param string
	msg   string
}{
	"a parameter that is not an object": {`5`, errParseParameters.msg},
	"a resource that is not an object":  {resourceParam("order", `"x"`), errParseParameters.msg},
	"a coverage that is not an object":  {resourceParam("coverage", `"x"`), errNotCoverage.msg},
	"a part list that is not a list":    {`{"name":"x","part":{}}`, errParseParameters.msg},
	"a nested part that is not a list":  {`{"name":"x","part":[{"name":"y","part":5}]}`, errParseParameters.msg},
	"a Bundle whose entry is not a list": {resourceParam("x", `{"resourceType":"Bundle","type":"collection","entry":{"resource":{"resourceType":"Patient","id":"`+dtrOtherMember+`"}}}`),
		errParseParameters.msg},
	"a Bundle entry that is not an object": {resourceParam("x", `{"resourceType":"Bundle","type":"collection","entry":[5]}`), errParseParameters.msg},
	"a nested Parameters whose parameter is not a list": {resourceParam("x", `{"resourceType":"Parameters","parameter":{}}`),
		errParseParameters.msg},
}

// A request the walk cannot read past before a coverage binds its subject is
// refused at every level, recorded as authority: the first defect the walk
// kept before the stop answers it, else the stop's own.
func TestPayerDTRPackage_AStopBeforeTheSubjectIsBoundIsAuthority(t *testing.T) {
	t.Parallel()
	notPatient := resourceParam("coverage", `{"resourceType":"Coverage","id":"cov-9","status":"active","beneficiary":{"reference":"Group/g1"}}`)
	type row struct {
		body []byte
		msg  string
	}
	rows := map[string]row{
		// The parameter list itself.
		"the parameter list is not a list": {[]byte(`{"resourceType":"Parameters","parameter":{}}`), errParseParameters.msg},
		// A defect kept before the stop answers it, as strict would.
		"a beneficiary naming no Patient, then a stop": {dtrPackage(notPatient, `{"name":"x","part":{}}`), errNotPatientRef.msg},
		// An order names a patient first, but a coverage past the stop would
		// decide the subject.
		"an order's patient, then a stop, then the coverage": {dtrPackage(resourceParam("order", dtrOrder(dtrFrameMember)), `5`, dtrStopOwn), errParseParameters.msg},
		// A coverage inside a nested Parameters is not the request's: it
		// binds no subject, so the stop still comes before the request's own.
		"a nested Parameters' coverage, then a stop, then the coverage": {dtrPackage(dtrNestedCoverage(dtrOtherMember), `5`, dtrStopOwn), errParseParameters.msg},
	}
	for name, s := range dtrStops {
		rows["before the coverage: "+name] = row{dtrPackage(s.param, dtrStopOwn), s.msg}
	}
	for name, row := range rows {
		for _, level := range allLevels {
			t.Run(name+"/"+level.String(), func(t *testing.T) {
				t.Parallel()
				p, got := newRecordingLevelPayer(t, level)
				ans := p.send(t, "dtr-questionnaire-fetch", shnsdk.FrameOperationQuestionnairePackage, row.body)
				p.wantRefused(t, ans, http.StatusBadRequest, row.msg)
				wantRefusal(t, got.only(t), http.StatusBadRequest, partyAnswering("dtr-questionnaire-fetch"), RefusalAuthority)
			})
		}
	}
}

// Once a coverage has bound the request's subject, a shape the walk cannot
// read past is the request's own (RuleRequestShape): carried as sent, bound to
// the subject, at none; recorded and carried at observe; refused at structural
// and strict, recorded as conformance, with the first defect in document
// order, the stop's own last.
func TestPayerDTRPackage_AStopAfterTheSubjectIsBoundIsTheRequestsShape(t *testing.T) {
	t.Parallel()
	type row struct {
		body []byte
		msg  string
	}
	rows := map[string]row{
		"a defect, then a stop": {dtrPackage(dtrStopOwn, resourceParam("order", `{"resourceType":"ServiceRequest","status":"draft","intent":"order","subject":{"reference":"Group/g1"}}`), `{"name":"x","part":{}}`),
			errNotPatientRef.msg},
	}
	for name, s := range dtrStops {
		rows["after the coverage: "+name] = row{dtrPackage(dtrStopOwn, s.param), s.msg}
	}
	for name, row := range rows {
		for _, level := range allLevels {
			t.Run(name+"/"+level.String(), func(t *testing.T) {
				t.Parallel()
				p, got := newRecordingLevelPayer(t, level)
				ans := p.send(t, "dtr-questionnaire-fetch", shnsdk.FrameOperationQuestionnairePackage, row.body)
				p.wantRequestRow(t, "dtr-questionnaire-fetch", ans, row.body, packagePath, RuleRequestShape, http.StatusBadRequest, row.msg)
				rec := got.only(t)
				if refusesAt(level, RuleRequestShape) {
					wantRefusal(t, rec, http.StatusBadRequest, partyAnswering("dtr-questionnaire-fetch"), RefusalConformance)
					return
				}
				if rec.Outcome != ExchangeAnswered || rec.Rule != "" {
					t.Fatalf("at %s the request is answered by the participant's system: record %s rule %q", level, rec.Outcome, rec.Rule)
				}
				// Carried, it is bound to the patient its coverage names.
				if pci, status, msg := p.g.bindPackageParameters(context.Background(), row.body); status != 0 || pci != p.pci {
					t.Fatalf("at %s bound %q (%d %s), want the coverage's patient %q", level, pci, status, msg, p.pci)
				}
			})
		}
	}
}

// A Parameters with no parameter, at the root or nested, is read whole: it
// names no one (parameter is 0..* in FHIR). Nested, the request is carried at
// every level; at the root, the request names no coverage and no patient, so
// it is refused at every level on authority, saying it has no coverage.
func TestPayerDTRPackage_AParametersWithNoParameterIsReadAsEmpty(t *testing.T) {
	t.Parallel()
	nested := dtrPackage(dtrStopOwn, resourceParam("x", `{"resourceType":"Parameters"}`))
	for _, level := range allLevels {
		t.Run("nested/"+level.String(), func(t *testing.T) {
			t.Parallel()
			p, got := newRecordingLevelPayer(t, level)
			ans := p.send(t, "dtr-questionnaire-fetch", shnsdk.FrameOperationQuestionnairePackage, nested)
			if ans.status != http.StatusOK || !ans.framed || p.partner.lastPath != packagePath || !bytes.Equal(p.partner.lastBody, nested) {
				t.Fatalf("at %s the request must reach the participant's system as sent: %d %s (at %q)", level, ans.status, ans.body, p.partner.lastPath)
			}
			if fs := p.content(); len(fs) != 0 {
				t.Fatalf("at %s nothing is found, got %v", level, findingsText(fs))
			}
			if rec := got.only(t); rec.Outcome != ExchangeAnswered {
				t.Fatalf("record %s, want answered", rec.Outcome)
			}
		})
		t.Run("root/"+level.String(), func(t *testing.T) {
			t.Parallel()
			p, got := newRecordingLevelPayer(t, level)
			ans := p.send(t, "dtr-questionnaire-fetch", shnsdk.FrameOperationQuestionnairePackage, []byte(`{"resourceType":"Parameters"}`))
			p.wantRefused(t, ans, http.StatusBadRequest, "questionnaire-package request has no coverage")
			wantRefusal(t, got.only(t), http.StatusBadRequest, partyAnswering("dtr-questionnaire-fetch"), RefusalAuthority)
		})
	}
}

// A body the walk cannot read at all is refused at every level before
// anything is read from it, each on its network primitive: one that is not
// one JSON document, or not a Parameters, names no patient the gateway can
// read (authority); one that repeats a member name can be read two ways
// (integrity); one past the relay's carrying limits is refused on limit,
// saying which.
func TestPayerDTRPackage_ABodyThatCannotBeReadNamesItsPrimitive(t *testing.T) {
	t.Parallel()
	deep := []byte(`{"resourceType":"Parameters","parameter":[` + dtrStopOwn + `,{"name":"x","part":` + strings.Repeat("[", 70) + strings.Repeat("]", 70) + `}]}`)
	// Over a million tokens, well inside the relay's byte bound: each 0 and
	// each comma-separated value is one token.
	many := []byte(`{"resourceType":"Parameters","parameter":[` + dtrStopOwn + `,{"name":"x","valueString":"y","extension":[` + strings.Repeat("0,", 1_000_001) + `0]}]}`)
	for name, row := range map[string]struct {
		body   []byte
		rule   string
		status int
		msg    string
	}{
		"not one JSON document":      {[]byte(`{"resourceType":"Parameters",`), RefusalAuthority, http.StatusBadRequest, errParseParameters.msg},
		"not a Parameters":           {[]byte(`{"resourceType":"Bundle","type":"collection"}`), RefusalAuthority, http.StatusBadRequest, errParseParameters.msg},
		"a repeated member name":     {[]byte(`{"resourceType":"Parameters","resourceType":"Parameters","parameter":[` + dtrStopOwn + `]}`), RefusalIntegrity, http.StatusBadRequest, errParseParameters.msg},
		"nested past the limit":      {deep, RefusalLimit, http.StatusBadRequest, "questionnaire-package request nests deeper than 64 levels"},
		"more tokens than the limit": {many, RefusalLimit, http.StatusBadRequest, "questionnaire-package request holds more than 1,000,000 JSON tokens"},
	} {
		for _, level := range allLevels {
			t.Run(name+"/"+level.String(), func(t *testing.T) {
				t.Parallel()
				p, got := newRecordingLevelPayer(t, level)
				ans := p.send(t, "dtr-questionnaire-fetch", shnsdk.FrameOperationQuestionnairePackage, row.body)
				p.wantRefused(t, ans, row.status, row.msg)
				wantRefusal(t, got.only(t), row.status, partyAnswering("dtr-questionnaire-fetch"), row.rule)
			})
		}
	}
}

// A request read whole that names no patient through any coverage or
// resource is refused at every level on authority, with the first defect that
// left it unbound.
func TestPayerDTRPackage_ARequestReadWholeWithNoSubjectIsAuthority(t *testing.T) {
	t.Parallel()
	body := dtrPackage(resourceParam("coverage", `{"resourceType":"Coverage","id":"cov-9","status":"active","beneficiary":{"reference":"Group/g1"}}`))
	for _, level := range allLevels {
		t.Run(level.String(), func(t *testing.T) {
			t.Parallel()
			p, got := newRecordingLevelPayer(t, level)
			ans := p.send(t, "dtr-questionnaire-fetch", shnsdk.FrameOperationQuestionnairePackage, body)
			p.wantRefused(t, ans, http.StatusBadRequest, errNotPatientRef.msg)
			wantRefusal(t, got.only(t), http.StatusBadRequest, partyAnswering("dtr-questionnaire-fetch"), RefusalAuthority)
		})
	}
}

// dtrNestedCoverage is a parameter holding a nested Parameters whose own
// coverage parameter names member.
func dtrNestedCoverage(member string) string {
	return resourceParam("referenced", `{"resourceType":"Parameters","parameter":[`+resourceParam("coverage", dtrCoverage("cov-n", member))+`]}`)
}

// Only a top-level coverage parameter names the request's coverage: one inside
// a nested Parameters is another resource naming a patient. The request is
// bound to its own coverage's patient, and the nested one's other patient is
// the request's own consistency (RulePatientMixed), refused at strict.
func TestPayerDTRPackage_ANestedCoverageIsNotTheRequests(t *testing.T) {
	t.Parallel()
	body := dtrPackage(dtrNestedCoverage(dtrOtherMember), dtrStopOwn)
	for _, level := range allLevels {
		t.Run(level.String(), func(t *testing.T) {
			t.Parallel()
			p := newLevelPayer(t, level)
			got := p.send(t, "dtr-questionnaire-fetch", shnsdk.FrameOperationQuestionnairePackage, body)
			p.wantRequestRow(t, "dtr-questionnaire-fetch", got, body, packagePath, RulePatientMixed, http.StatusForbidden, "more than one patient")
			if refusesAt(level, RulePatientMixed) {
				return
			}
			if pci, status, msg := p.g.bindPackageParameters(context.Background(), body); status != 0 || pci != p.pci {
				t.Fatalf("at %s bound %q (%d %s), want the top-level coverage's patient %q", level, pci, status, msg, p.pci)
			}
		})
	}
}

// A nested Parameters is not the operation's input: the input profile's
// coverage cardinality and shape constrain only its top-level parameters, so
// a nested coverage parameter that is not a Coverage, or a Coverage with no
// beneficiary, is carried at every level and records nothing.
func TestPayerDTRPackage_ANestedCoverageParameterIsNotJudgedAsACoverage(t *testing.T) {
	t.Parallel()
	nested := func(resource string) string {
		return resourceParam("referenced", `{"resourceType":"Parameters","parameter":[`+resourceParam("coverage", resource)+`]}`)
	}
	for name, param := range map[string]string{
		"not a Coverage":                 nested(`{"resourceType":"Observation","id":"o1","status":"final","code":{"text":"x"}}`),
		"a Coverage with no beneficiary": nested(`{"resourceType":"Coverage","id":"cov-n","status":"active"}`),
	} {
		body := dtrPackage(dtrStopOwn, param)
		for _, level := range allLevels {
			t.Run(name+"/"+level.String(), func(t *testing.T) {
				t.Parallel()
				p, got := newRecordingLevelPayer(t, level)
				ans := p.send(t, "dtr-questionnaire-fetch", shnsdk.FrameOperationQuestionnairePackage, body)
				if ans.status != http.StatusOK || !ans.framed || p.partner.lastPath != packagePath || !bytes.Equal(p.partner.lastBody, body) {
					t.Fatalf("at %s the request must reach the participant's system as sent: %d %s (at %q)", level, ans.status, ans.body, p.partner.lastPath)
				}
				if fs := p.content(); len(fs) != 0 {
					t.Fatalf("at %s nothing is found, got %v", level, findingsText(fs))
				}
				if rec := got.only(t); rec.Outcome != ExchangeAnswered {
					t.Fatalf("record %s, want answered", rec.Outcome)
				}
				if pci, status, msg := p.g.bindPackageParameters(context.Background(), body); status != 0 || pci != p.pci {
					t.Fatalf("at %s bound %q (%d %s), want the coverage's patient %q", level, pci, status, msg, p.pci)
				}
			})
		}
	}
}
