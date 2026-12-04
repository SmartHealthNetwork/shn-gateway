package pasgraph

import "strings"

// NPISystem is the NPI's identifier system.
const NPISystem = "http://hl7.org/fhir/sid/us-npi"

// ProviderRead is what ClaimProviderNPIs read of a PAS request's provider.
type ProviderRead int

const (
	// ProviderStatesNone: the Claim names no organization NPI to compare: no
	// provider, a provider named by an identifier alone, a reference that
	// resolves to no entry of the Bundle and no contained resource, a
	// PractitionerRole with no organization, or an Organization with no NPI.
	ProviderStatesNone ProviderRead = iota
	// ProviderStated: the organization the Claim's provider reaches states
	// the NPIs returned.
	ProviderStated
	// ProviderUnreadable: the Claim's provider, or the organization it
	// reaches, cannot be read: a Bundle with no one Claim, a provider that is
	// not a reference, a reference or an identifier of the wrong type, a
	// contained list that is not one, two contained resources holding the id
	// referenced, or a resource it reaches that is neither an Organization nor
	// a PractitionerRole.
	ProviderUnreadable
)

// ClaimProviderNPIs reads, from a PAS request Bundle (a submission, an
// update or an inquiry), the NPIs of the provider organization its Claim
// names, by structure:
//   - Claim.provider is a reference, resolved within the Bundle by the
//     entries' fullUrls (Graph.Target's rules), or, written #<id>, to the
//     resource of that id contained in the resource that makes the
//     reference;
//   - an Organization it resolves to states its own NPIs;
//   - a PractitionerRole it resolves to states the NPIs of the Organization
//     its organization reference resolves to, the same way, never its own
//     identifiers (typically the practitioner's individual NPI): the network
//     attests organizations. A contained PractitionerRole's #<id> names
//     another resource its container holds, as FHIR resolves it.
//
// A provider named by an identifier alone is not resolved, so states none:
// the sender is never matched by an identifier's text. It reads leniently,
// for an observation: the Bundle is never refused here, and only the entries
// and contained resources the reading reaches are read.
func ClaimProviderNPIs(raw []byte) ([]string, ProviderRead) {
	var bundle map[string]any
	if DecodeObject(raw, &bundle) != nil || bundle["resourceType"] != "Bundle" {
		return nil, ProviderUnreadable
	}
	entries, ok := bundle["entry"].([]any)
	if !ok {
		return nil, ProviderUnreadable
	}
	g := &Graph{Bundle: bundle, Entries: entries, ByURL: map[string]*Entry{}}
	// repeated are the identities two entries hold, and broken those of an
	// entry whose resource does not parse (not an object, or no resourceType):
	// a reference that reaches either cannot be read.
	repeated, broken := map[string]bool{}, map[string]bool{}
	var claim *Entry
	claims := 0
	for i, v := range entries {
		e, ok := v.(map[string]any)
		if !ok {
			continue
		}
		full, _ := e["fullUrl"].(string)
		r, rok := e["resource"].(map[string]any)
		typ, tok := r["resourceType"].(string)
		if !rok || !tok {
			if full != "" {
				if g.ByURL[full] != nil {
					repeated[full] = true
				}
				broken[full] = true
				g.ByURL[full] = &Entry{FullURL: full, Resource: map[string]any{}, Index: i}
			}
			continue
		}
		entry := &Entry{FullURL: full, Resource: r, Index: i}
		if typ == "Claim" {
			claims++
			claim = entry
		}
		if full == "" {
			continue
		}
		if g.ByURL[full] != nil {
			repeated[full] = true
		}
		g.ByURL[full] = entry
	}
	if claims != 1 || claim.FullURL == "" || repeated[claim.FullURL] {
		return nil, ProviderUnreadable
	}
	for full := range broken {
		repeated[full] = true
	}
	org, read := g.reaches(claim, claim.Resource["provider"], repeated, true)
	if read != ProviderStated {
		return nil, read
	}
	return organizationNPIs(org.Resource)
}

// reaches is the resource the reference v, written inside owner's resource or
// a resource it contains, resolves to: an Organization, or, where viaRole is
// set, a PractitionerRole's organization. The resource is returned with
// ProviderStated; otherwise what was read instead. An entry unreadable names
// one that cannot be read: repeated, or one whose resource does not parse.
func (g *Graph) reaches(owner *Entry, v any, unreadable map[string]bool, viaRole bool) (*Entry, ProviderRead) {
	if v == nil {
		return nil, ProviderStatesNone
	}
	ref, ok := v.(map[string]any)
	if !ok {
		return nil, ProviderUnreadable
	}
	raw, has := ref["reference"]
	if !has {
		if _, ok := ref["identifier"].(map[string]any); !ok && ref["identifier"] != nil {
			return nil, ProviderUnreadable
		}
		// Named by an identifier alone, or by nothing: not resolved within
		// the Bundle, so no organization NPI to compare.
		return nil, ProviderStatesNone
	}
	s, ok := raw.(string)
	if !ok {
		return nil, ProviderUnreadable
	}
	// next is the entry whose resource holds the references target's
	// resource makes: target itself, or, for a resource owner contains,
	// owner, whose fullUrl and contained resources they resolve against.
	var target, next *Entry
	if id, local := strings.CutPrefix(s, "#"); local {
		r, read := containedResource(owner, id)
		if read != ProviderStated {
			return nil, read
		}
		target, next = &Entry{FullURL: owner.FullURL, Resource: r, Index: owner.Index}, owner
	} else {
		var why string
		if target, why = g.Target(s, owner); why != "" {
			return nil, ProviderStatesNone
		}
		if unreadable[target.FullURL] {
			return nil, ProviderUnreadable
		}
		next = target
	}
	switch target.ResourceType() {
	case "Organization":
		return target, ProviderStated
	case "PractitionerRole":
		if !viaRole {
			return nil, ProviderUnreadable
		}
		return g.reaches(next, target.Resource["organization"], unreadable, false)
	}
	return nil, ProviderUnreadable
}

// containedResource is the resource of the given id owner's resource
// contains, with ProviderStated; "#" alone names owner's own resource.
// Otherwise it is what was read instead: none where owner contains no
// resource of that id, unreadable where its contained list is not one or two
// resources hold the id. An element that is not an object holds no id, so is
// skipped; one holding the id but naming no type is returned, and reads as
// neither an Organization nor a PractitionerRole.
func containedResource(owner *Entry, id string) (map[string]any, ProviderRead) {
	if id == "" {
		return owner.Resource, ProviderStated
	}
	v, has := owner.Resource["contained"]
	if !has {
		return nil, ProviderStatesNone
	}
	list, ok := v.([]any)
	if !ok {
		return nil, ProviderUnreadable
	}
	var found map[string]any
	for _, x := range list {
		r, ok := x.(map[string]any)
		if !ok || r["id"] != id {
			continue
		}
		if found != nil {
			return nil, ProviderUnreadable
		}
		found = r
	}
	if found == nil {
		return nil, ProviderStatesNone
	}
	return found, ProviderStated
}

// organizationNPIs are the NPIs an Organization's identifiers state, or what
// was read instead.
func organizationNPIs(org map[string]any) ([]string, ProviderRead) {
	v, has := org["identifier"]
	if !has {
		return nil, ProviderStatesNone
	}
	ids, ok := v.([]any)
	if !ok {
		return nil, ProviderUnreadable
	}
	var npis []string
	for _, x := range ids {
		id, ok := x.(map[string]any)
		if !ok {
			return nil, ProviderUnreadable
		}
		system, sok := id["system"].(string)
		if id["system"] != nil && !sok {
			return nil, ProviderUnreadable
		}
		if system != NPISystem {
			continue
		}
		value, ok := id["value"].(string)
		if !ok {
			return nil, ProviderUnreadable
		}
		npis = append(npis, value)
	}
	if len(npis) == 0 {
		return nil, ProviderStatesNone
	}
	return npis, ProviderStated
}
