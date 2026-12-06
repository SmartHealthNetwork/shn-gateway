//go:build !shn_coreonly

package engine

import (
	"errors"

	"github.com/SmartHealthNetwork/shn-gateway/engine/relay"
)

// unreadableRule is the rule a request this gateway cannot read is refused
// on, decided by the error that read it, as the PAS and DTR ingresses
// decide theirs: past the relay's carrying limits, limit; a member name
// repeated, message integrity; anything else leaves the request's subject
// unread, so no patient can be bound: authority.
func unreadableRule(err error) string {
	var limit *relay.LimitError
	switch {
	case errors.As(err, &limit):
		return RefusalLimit
	case errors.Is(err, relay.ErrDuplicateKey):
		return RefusalIntegrity
	}
	return RefusalAuthority
}

// contentReadRule is the rule decodeContent's err refuses b on when its
// caller refuses at every level: one that cannot be read at all
// (unreadableRule); one whose subject path (core) cannot be read, authority;
// "" for a value of the wrong type off that path that the request-shape
// check refused, which named its own rule (conformance).
func contentReadRule(b []byte, core any, err error) string {
	if !valueTypeError(err) {
		return unreadableRule(err)
	}
	if decodeMessage(b, core) != nil {
		return RefusalAuthority
	}
	return ""
}
