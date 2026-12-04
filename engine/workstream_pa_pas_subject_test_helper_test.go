//go:build !shn_coreonly

package engine

import "context"

// ingressPASNativeSubjectPCI resolves the bound member of a conformant PAS bundle to a pci
// (origination side). Mirrors ingressCRDSubjectPCI. The subject (Claim.patient resolving to
// a pci, the unknown-member setting inside resolveSubjectPCI) and a bundle that cannot be read or routed
// refuse at every level; the bundle's own shape and consistency (readConformantPASSubjects)
// are not checked at none, recorded at observe and refused at strict.
// It answers a held refusal at once: the provider's ingress holds it until
// routing has judged the request (handlePASIngress), so only tests call it.
func (g *Gateway) ingressPASNativeSubjectPCIContext(ctx context.Context, bundleJSON []byte) (string, int, string) {
	pci, held, status, msg := g.ingressPASNativeSubject(ctx, bundleJSON)
	if status == 0 && held != nil {
		status, msg := answerPASHeld(ctx, held)
		return "", status, msg
	}
	return pci, status, msg
}
