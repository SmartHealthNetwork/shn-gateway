//go:build !shn_coreonly

package app

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	checks "github.com/SmartHealthNetwork/shn-gateway/checks"
	engine "github.com/SmartHealthNetwork/shn-gateway/engine"
	"github.com/SmartHealthNetwork/shn-gateway/pa/cdexroute"
	shnsdk "github.com/SmartHealthNetwork/shn-sdk"
	"github.com/SmartHealthNetwork/shn-sdk/health"
)

// env builds a getenv func from a map.
func env(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

// The fail-closed rule is a PURE decision — unit-test it directly via selectValidator,
// not through Run/build (whose LoadBundle+discovery steps run BEFORE the validator gate,
// so an empty-env call never reaches it). The INTEGRATED fail-closed assertion lives in the
// boot gate, which supplies a real bundle + a validator-less /discovery.

// No validator URL + no fake opt-in ⇒ error (FR-36 fail-closed) at every level
// that checks; the refusal names both remedies, a validator or the level that
// checks nothing. The unset default is none, which checks nothing, so it
// is not among them (TestSelectValidator_NoneNeedsNoValidator).
func TestSelectValidator_FailsClosed(t *testing.T) {
	for _, level := range []engine.ConformanceEnforcement{engine.EnforcementObserve, engine.EnforcementStructural, engine.EnforcementStrict} {
		_, err := selectValidator(env(map[string]string{}), "", level)
		if err == nil {
			t.Fatalf("%v: selectValidator(no url, no fake) = nil error, want fail-closed error", level)
		}
		if !strings.Contains(err.Error(), "set FHIR_VALIDATE_URL") || !strings.Contains(err.Error(), "or set CONFORMANCE_ENFORCEMENT=none") {
			t.Fatalf("%v: refusal %q names neither the validator nor the none level", level, err)
		}
		if strings.Contains(err.Error(), "SHN_FAKE_VALIDATOR") {
			t.Fatalf("%v: refusal hands the operator the test double: %v", level, err)
		}
	}
}

// At none a gateway checks no payload, so no validator URL boots with no
// validator; a URL is still used when one is configured.
func TestSelectValidator_NoneNeedsNoValidator(t *testing.T) {
	v, err := selectValidator(env(map[string]string{}), "", engine.EnforcementNone)
	if err != nil || v != nil {
		t.Fatalf("none, no url: v=%v err=%v, want no validator and no error", v, err)
	}
	if v, err := selectValidator(env(map[string]string{}), "http://validator.example/fhir", engine.EnforcementNone); err != nil || v == nil {
		t.Fatalf("none, url: v=%v err=%v, want the configured validator", v, err)
	}
}

// Explicit fake opt-in ⇒ fake validator, no error.
func TestSelectValidator_FakeOptIn(t *testing.T) {
	v, err := selectValidator(env(map[string]string{"SHN_FAKE_VALIDATOR": "1"}), "", engine.EnforcementObserve)
	if err != nil || v == nil {
		t.Fatalf("fake opt-in: v=%v err=%v, want non-nil validator, nil error", v, err)
	}
}

// Resolved URL ⇒ real operation-level validator.
func TestSelectValidator_RealWhenURL(t *testing.T) {
	v, err := selectValidator(env(map[string]string{}), "http://validator.example/fhir", engine.EnforcementObserve)
	if err != nil || v == nil {
		t.Fatalf("real url: v=%v err=%v, want non-nil validator, nil error", v, err)
	}
}

func TestLoadConfig_ParsesStoreDatabaseURL(t *testing.T) {
	env := map[string]string{
		"ROLE":                   "payer",
		"SHN_SECRETS":            "/etc/shn/bundles/payer",
		"SHN_DISCOVERY_URL":      "http://accounts:8088/discovery",
		"SHN_STORE_DATABASE_URL": "postgres://postgres:shn@postgres:5432/shn_gateway?sslmode=disable",
	}
	getenv := func(k string) string { return env[k] }
	cfg, err := loadConfig(getenv)
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	// A postgres:// DSN is NOT an http(s) URL — it must be carried, not rejected by
	// the http-URL validation loop.
	if cfg.StoreDatabaseURL != env["SHN_STORE_DATABASE_URL"] {
		t.Fatalf("StoreDatabaseURL = %q; want %q", cfg.StoreDatabaseURL, env["SHN_STORE_DATABASE_URL"])
	}
}

// TestLoadConfig_ObserverAddrLoopbackOnly: OBSERVER_ADDR must be loopback —
// fail-closed at config load, not a runtime warning: the observer stream
// carries edge payloads and must never be reachable off-host. Empty =
// off (the published-gateway default; the rejection row's config half).
func TestLoadConfig_ObserverAddrLoopbackOnly(t *testing.T) {
	cases := []struct {
		addr    string
		wantErr bool
	}{
		{"", false},                // off — the default
		{"127.0.0.1:9411", false},  // loopback ok
		{"localhost:9411", false},  // loopback ok
		{"[::1]:9411", false},      // v6 loopback ok
		{"0.0.0.0:9411", true},     // wildcard — refused
		{"192.168.1.5:9411", true}, // LAN — refused
		{"127.0.0.1", true},        // missing port — refused
	}
	for _, c := range cases {
		env := map[string]string{
			"ROLE":                      "provider",
			"SHN_SECRETS":               "/etc/shn/bundles/provider",
			"SHN_DISCOVERY_URL":         "http://accounts:8088/discovery",
			"OBSERVER_ADDR":             c.addr,
			"PROVIDER_DTR_POPULATE_URL": "https://populate.test/fhir/Questionnaire/$populate",
		}
		cfg, err := loadConfig(func(k string) string { return env[k] })
		if c.wantErr && err == nil {
			t.Fatalf("OBSERVER_ADDR=%q: want error, got cfg %+v", c.addr, cfg)
		}
		if !c.wantErr && err != nil {
			t.Fatalf("OBSERVER_ADDR=%q: unexpected error %v", c.addr, err)
		}
		if !c.wantErr && cfg.ObserverAddr != c.addr {
			t.Fatalf("OBSERVER_ADDR=%q: cfg.ObserverAddr = %q", c.addr, cfg.ObserverAddr)
		}
	}
}

// TestLoadConfig_TLSPairOrNeither: TLS is opt-in and both halves are required.
// One-without-the-other is a boot error, never a silent fallback to plaintext —
// an operator who set one and typoed the other must not get a plaintext listener.
func TestLoadConfig_TLSPairOrNeither(t *testing.T) {
	cases := []struct {
		name    string
		cert    string
		key     string
		wantErr bool
	}{
		{"neither — off, the default", "", "", false},
		{"both set", "/etc/shn/tls/tls.crt", "/etc/shn/tls/tls.key", false},
		{"cert without key", "/etc/shn/tls/tls.crt", "", true},
		{"key without cert", "", "/etc/shn/tls/tls.key", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			env := map[string]string{
				"ROLE":                      "provider",
				"SHN_SECRETS":               "/etc/shn/bundles/provider",
				"SHN_DISCOVERY_URL":         "http://accounts:8088/discovery",
				"TLS_CERT_FILE":             c.cert,
				"TLS_KEY_FILE":              c.key,
				"PROVIDER_DTR_POPULATE_URL": "https://populate.test/fhir/Questionnaire/$populate",
			}
			cfg, err := loadConfig(func(k string) string { return env[k] })
			if c.wantErr {
				if err == nil {
					t.Fatalf("want error, got cfg %+v", cfg)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error %v", err)
			}
			if cfg.TLSCertFile != c.cert || cfg.TLSKeyFile != c.key {
				t.Fatalf("cfg TLS = (%q, %q), want (%q, %q)",
					cfg.TLSCertFile, cfg.TLSKeyFile, c.cert, c.key)
			}
		})
	}
}

// TestLoadConfig_MetricsDefaults: METRICS_SERVICE off by default (the
// published-binary default); namespace/env still get their compiled defaults
// so an operator only has to set METRICS_SERVICE to opt in.
func TestLoadConfig_MetricsDefaults(t *testing.T) {
	env := map[string]string{
		"ROLE":                      "provider",
		"SHN_SECRETS":               "/etc/shn/bundles/provider",
		"SHN_DISCOVERY_URL":         "http://accounts:8088/discovery",
		"PROVIDER_DTR_POPULATE_URL": "https://populate.test/fhir/Questionnaire/$populate",
	}
	cfg, err := loadConfig(func(k string) string { return env[k] })
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if cfg.MetricsService != "" {
		t.Fatalf("MetricsService default must be empty (off), got %q", cfg.MetricsService)
	}
	if cfg.MetricsNamespace != "SHN/Preview" || cfg.MetricsEnv != "shn-preview" {
		t.Fatalf("metrics defaults wrong: ns=%q env=%q", cfg.MetricsNamespace, cfg.MetricsEnv)
	}
}

// TestLoadConfig_MetricsServiceReadThrough: METRICS_SERVICE/METRICS_NAMESPACE/
// METRICS_ENV are all read through verbatim when set.
func TestLoadConfig_MetricsServiceReadThrough(t *testing.T) {
	env := map[string]string{
		"ROLE":                      "provider",
		"SHN_SECRETS":               "/etc/shn/bundles/provider",
		"SHN_DISCOVERY_URL":         "http://accounts:8088/discovery",
		"METRICS_SERVICE":           "provider-data-gw",
		"METRICS_NAMESPACE":         "X",
		"METRICS_ENV":               "Y",
		"PROVIDER_DTR_POPULATE_URL": "https://populate.test/fhir/Questionnaire/$populate",
	}
	cfg, err := loadConfig(func(k string) string { return env[k] })
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if cfg.MetricsService != "provider-data-gw" || cfg.MetricsNamespace != "X" || cfg.MetricsEnv != "Y" {
		t.Fatalf("metrics read-through wrong: service=%q ns=%q env=%q", cfg.MetricsService, cfg.MetricsNamespace, cfg.MetricsEnv)
	}
}

// TestLoadConfigConformanceEnforcement: absent means OBSERVE — this is the ONE
// place in the tree where a non-strict level comes from an omission. Every
// other construction of engine.Config is strict by the zero value.
func TestLoadConfigConformanceEnforcement(t *testing.T) {
	base := map[string]string{
		"ROLE":                      "provider",
		"SHN_SECRETS":               "/etc/shn/bundles/provider",
		"SHN_DISCOVERY_URL":         "http://accounts:8088/discovery",
		"PROVIDER_DTR_POPULATE_URL": "https://populate.test/fhir/Questionnaire/$populate",
	}
	for _, tc := range []struct {
		env  string
		want engine.ConformanceEnforcement
	}{
		// THE default: absent means none. No payload check runs and
		// nothing is recorded; a participant opts in to observe, structural or
		// strict. Every SHN gateway pins its level explicitly instead
		// (the platform invariant suite's TestInvariant_EveryGateRunsStrict and
		// TestInvariant_EverySHNGatewayStatesItsLevel).
		{"", engine.EnforcementNone},
		{"none", engine.EnforcementNone},
		{"observe", engine.EnforcementObserve},
		{"strict", engine.EnforcementStrict},
	} {
		m := map[string]string{}
		for k, v := range base {
			m[k] = v
		}
		m["CONFORMANCE_ENFORCEMENT"] = tc.env
		cfg, err := loadConfig(env(m))
		if err != nil {
			t.Fatalf("CONFORMANCE_ENFORCEMENT=%q: %v", tc.env, err)
		}
		if cfg.ConformanceEnforcement != tc.want {
			t.Errorf("CONFORMANCE_ENFORCEMENT=%q loaded as %v, want %v", tc.env, cfg.ConformanceEnforcement, tc.want)
		}
		if unset := tc.env == ""; cfg.ConformanceEnforcementUnset != unset {
			t.Errorf("CONFORMANCE_ENFORCEMENT=%q: ConformanceEnforcementUnset=%v, want %v", tc.env, cfg.ConformanceEnforcementUnset, unset)
		}
	}
}

func TestLoadConfigConformanceEnforcementUnknownValueRefusesBoot(t *testing.T) {
	m := map[string]string{
		"ROLE":                      "provider",
		"SHN_SECRETS":               "/etc/shn/bundles/provider",
		"SHN_DISCOVERY_URL":         "http://accounts:8088/discovery",
		"PROVIDER_DTR_POPULATE_URL": "https://populate.test/fhir/Questionnaire/$populate",
		"CONFORMANCE_ENFORCEMENT":   "middle",
	}
	_, err := loadConfig(env(m))
	if err == nil {
		t.Fatal("an unknown level must refuse to boot")
	}
	if !strings.Contains(err.Error(), "none") || !strings.Contains(err.Error(), "observe") || !strings.Contains(err.Error(), "strict") {
		t.Fatalf("the boot error must name every accepted value, got %v", err)
	}
}

// TestBuildWiresConformanceEnforcementToGateway proves build()'s
// engine.Config literal actually carries CONFORMANCE_ENFORCEMENT through to
// the constructed Gateway — not just to loadConfig's own config struct.
// Deleting the "ConformanceEnforcement: cfg.ConformanceEnforcement," line in
// build() leaves this red: ConformanceLevelForTest would report strict at
// every row, since the Gateway's own field would stay at its zero value
// regardless of what loadConfig parsed.
func TestBuildWiresConformanceEnforcementToGateway(t *testing.T) {
	for _, tc := range []struct {
		env  string
		want engine.ConformanceEnforcement
	}{
		{"", engine.EnforcementNone},
		{"none", engine.EnforcementNone},
		{"observe", engine.EnforcementObserve},
		{"strict", engine.EnforcementStrict},
	} {
		extra := map[string]string{"PROVIDER_DTR_POPULATE_URL": "https://populate.test/fhir/Questionnaire/$populate"}
		if tc.env != "" {
			extra["CONFORMANCE_ENFORCEMENT"] = tc.env
		}
		b, _, err := buildProviderForPopulate(t, extra)
		if err != nil {
			t.Fatalf("CONFORMANCE_ENFORCEMENT=%q: build: %v", tc.env, err)
		}
		if got := b.gateway.ConformanceLevelForTest(); got != tc.want {
			t.Errorf("CONFORMANCE_ENFORCEMENT=%q: Gateway's own conformance level = %v, want %v", tc.env, got, tc.want)
		}
	}
}

// TestBuildWiresKnownMemberOptInToGateway proves REQUIRE_KNOWN_MEMBERS reaches
// the engine.Config build() hands to engine.New, and that carrying unknown
// members is the default. Deleting the
// "gwCfg.RequireKnownMembers = cfg.RequireKnownMembers" line, or the env read in
// loadConfig, leaves the "true" row red. That the engine honors the field is
// proven in the platform seeder's public-door integration test and the engine's
// subject-binding rows. A value outside true/false refuses to boot. The retired
// alias SHN_ACCEPT_UNKNOWN_MEMBERS is not read: it only warns, beside
// REQUIRE_KNOWN_MEMBERS=true too, which then governs alone.
func TestBuildWiresKnownMemberOptInToGateway(t *testing.T) {
	for _, tc := range []struct {
		name    string
		env     map[string]string
		want    bool
		wantErr string
		wantLog string
	}{
		{name: "unset carries unknown members"},
		{name: "false carries unknown members", env: map[string]string{"REQUIRE_KNOWN_MEMBERS": "false"}},
		{name: "true opts in", env: map[string]string{"REQUIRE_KNOWN_MEMBERS": "true"}, want: true, wantLog: "REQUIRE_KNOWN_MEMBERS=true"},
		{name: "the retired alias only warns", env: map[string]string{"SHN_ACCEPT_UNKNOWN_MEMBERS": "1"}, wantLog: acceptUnknownLeftoverLine},
		{name: "other value refuses to boot", env: map[string]string{"REQUIRE_KNOWN_MEMBERS": "yes"}, wantErr: "REQUIRE_KNOWN_MEMBERS must be true or false"},
		{name: "the retired alias beside opt-in only warns, and the opt-in governs", env: map[string]string{"SHN_ACCEPT_UNKNOWN_MEMBERS": "1", "REQUIRE_KNOWN_MEMBERS": "true"}, want: true, wantLog: acceptUnknownLeftoverLine},
	} {
		t.Run(tc.name, func(t *testing.T) {
			extra := map[string]string{"PROVIDER_DTR_POPULATE_URL": "https://populate.test/fhir/Questionnaire/$populate"}
			for k, v := range tc.env {
				extra[k] = v
			}
			var output bytes.Buffer
			previous := log.Writer()
			log.SetOutput(&output)
			defer log.SetOutput(previous)
			b, _, err := buildProviderForPopulate(t, extra)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("build err = %v, want %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("build: %v", err)
			}
			if got := b.requireKnownMembers; got != tc.want {
				t.Errorf("Gateway requires known members = %v, want %v", got, tc.want)
			}
			if tc.wantLog != "" && !strings.Contains(output.String(), tc.wantLog) {
				t.Errorf("boot log missing %q: %s", tc.wantLog, output.String())
			}
		})
	}
}

// TestBuildWiresSharedLineOptInToGateway proves REQUIRE_SHARED_LINE reaches
// the engine.Config build() hands to engine.New, and that carrying a pair
// that shares no IG line is the default. Deleting the
// "gwCfg.RequireSharedLine = cfg.RequireSharedLine" line, or the env read in
// loadConfig, leaves the "true" row red. That the engine honors the field is
// proven by the engine's line_carry_test.go rows. A value outside true/false
// refuses to boot.
func TestBuildWiresSharedLineOptInToGateway(t *testing.T) {
	for _, tc := range []struct {
		name    string
		env     map[string]string
		want    bool
		wantErr string
		wantLog string
	}{
		{name: "unset carries"},
		{name: "false carries", env: map[string]string{"REQUIRE_SHARED_LINE": "false"}},
		{name: "true opts in", env: map[string]string{"REQUIRE_SHARED_LINE": "true"}, want: true, wantLog: "REQUIRE_SHARED_LINE=true"},
		{name: "other value refuses to boot", env: map[string]string{"REQUIRE_SHARED_LINE": "yes"}, wantErr: "REQUIRE_SHARED_LINE must be true or false"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			extra := map[string]string{"PROVIDER_DTR_POPULATE_URL": "https://populate.test/fhir/Questionnaire/$populate"}
			for k, v := range tc.env {
				extra[k] = v
			}
			var output bytes.Buffer
			previous := log.Writer()
			log.SetOutput(&output)
			defer log.SetOutput(previous)
			b, _, err := buildProviderForPopulate(t, extra)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("build err = %v, want %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("build: %v", err)
			}
			if got := b.requireSharedLine; got != tc.want {
				t.Errorf("Gateway requires a shared line = %v, want %v", got, tc.want)
			}
			if tc.wantLog != "" && !strings.Contains(output.String(), tc.wantLog) {
				t.Errorf("boot log missing %q: %s", tc.wantLog, output.String())
			}
			if !tc.want && strings.Contains(output.String(), "REQUIRE_SHARED_LINE=true") {
				t.Errorf("boot log claims the opt-in unset: %s", output.String())
			}
		})
	}
}

// TestBuildWiresTranslationOptInToGateway proves TRANSLATE_IG_LINES reaches the
// engine.Config build() hands to engine.New, that translating nothing between
// IG lines is the default, and that the boot log states the opt-in only when
// it is on. Deleting the "gwCfg.TranslateIGLines = cfg.TranslateIGLines" line,
// or the env read in loadConfig, leaves the "true" row red. That the engine
// honors the field is proven by the engine's linebridge_test.go rows. A value
// outside true/false refuses to boot.
func TestBuildWiresTranslationOptInToGateway(t *testing.T) {
	for _, tc := range []struct {
		name    string
		env     map[string]string
		want    bool
		wantErr string
	}{
		{name: "unset translates nothing"},
		{name: "false translates nothing", env: map[string]string{"TRANSLATE_IG_LINES": "false"}},
		{name: "true opts in", env: map[string]string{"TRANSLATE_IG_LINES": "true"}, want: true},
		{name: "other value refuses to boot", env: map[string]string{"TRANSLATE_IG_LINES": "1"}, wantErr: "TRANSLATE_IG_LINES must be true or false"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			extra := map[string]string{"PROVIDER_DTR_POPULATE_URL": "https://populate.test/fhir/Questionnaire/$populate"}
			for k, v := range tc.env {
				extra[k] = v
			}
			var output bytes.Buffer
			previous := log.Writer()
			log.SetOutput(&output)
			defer log.SetOutput(previous)
			b, _, err := buildProviderForPopulate(t, extra)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("build err = %v, want %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("build: %v", err)
			}
			if got := b.translateIGLines; got != tc.want {
				t.Errorf("Gateway translates between IG lines = %v, want %v", got, tc.want)
			}
			if got := strings.Contains(output.String(), "TRANSLATE_IG_LINES=true"); got != tc.want {
				t.Errorf("boot log states the opt-in = %v, want %v: %s", got, tc.want, output.String())
			}
		})
	}
}

// TestBuildWiresEnrichmentOptInToGateway proves ENRICH_NATIVE_REQUESTS reaches
// the engine.Config build() hands to engine.New, and that carrying a native
// request as sent is the default. Deleting the
// "gwCfg.EnrichNativeRequests = cfg.EnrichNativeRequests" line, or the env read
// in loadConfig, leaves the "true" row red. That the engine honors the field is
// proven by the engine's enrich_native_test.go rows. A value outside true/false
// refuses to boot.
func TestBuildWiresEnrichmentOptInToGateway(t *testing.T) {
	for _, tc := range []struct {
		name    string
		env     map[string]string
		want    bool
		wantErr string
		wantLog string
	}{
		{name: "unset carries native requests as sent", wantLog: "ENRICH_NATIVE_REQUESTS=false"},
		{name: "false carries native requests as sent", env: map[string]string{"ENRICH_NATIVE_REQUESTS": "false"}, wantLog: "ENRICH_NATIVE_REQUESTS=false"},
		{name: "true opts in", env: map[string]string{"ENRICH_NATIVE_REQUESTS": "true"}, want: true, wantLog: "ENRICH_NATIVE_REQUESTS=true"},
		{name: "other value refuses to boot", env: map[string]string{"ENRICH_NATIVE_REQUESTS": "yes"}, wantErr: "ENRICH_NATIVE_REQUESTS must be true or false"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			extra := map[string]string{"PROVIDER_DTR_POPULATE_URL": "https://populate.test/fhir/Questionnaire/$populate"}
			for k, v := range tc.env {
				extra[k] = v
			}
			var output bytes.Buffer
			previous := log.Writer()
			log.SetOutput(&output)
			defer log.SetOutput(previous)
			b, _, err := buildProviderForPopulate(t, extra)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("build err = %v, want %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("build: %v", err)
			}
			if got := b.enrichNativeRequests; got != tc.want {
				t.Errorf("Gateway enriches native requests = %v, want %v", got, tc.want)
			}
			if tc.wantLog != "" && !strings.Contains(output.String(), tc.wantLog) {
				t.Errorf("boot log missing %q: %s", tc.wantLog, output.String())
			}
			if !tc.want && strings.Contains(output.String(), "ENRICH_NATIVE_REQUESTS=true") {
				t.Errorf("boot log claims enrichment at the default: %s", output.String())
			}
		})
	}
}

// TestBuildWiresFHIRServerReadToGateway proves CDS_FHIR_SERVER_READ reaches
// the engine.Config build() hands to engine.New, that the private read is the
// default, and that the boot log states the mode. Deleting the
// "gwCfg.FHIRServerRead = cfg.FHIRServerRead" line, or the env read in
// loadConfig, leaves the public and off rows red. That the engine honors the
// mode is proven by the engine's fhirserver_read_test.go rows. A value outside
// private/public/off, or a read set explicitly on a gateway without the CRD
// ingress, refuses to boot.
func TestBuildWiresFHIRServerReadToGateway(t *testing.T) {
	for _, tc := range []struct {
		name      string
		env       map[string]string
		noIngress bool
		want      string
		wantErr   string
		wantLog   string
	}{
		{name: "unset reads privately", wantLog: "CDS_FHIR_SERVER_READ=private (the default)"},
		{name: "private", env: map[string]string{"CDS_FHIR_SERVER_READ": "private"}, want: "private", wantLog: "CDS_FHIR_SERVER_READ=private"},
		{name: "public", env: map[string]string{"CDS_FHIR_SERVER_READ": "public"}, want: "public", wantLog: "CDS_FHIR_SERVER_READ=public"},
		{name: "off never reads", env: map[string]string{"CDS_FHIR_SERVER_READ": "off"}, want: "off", wantLog: "CDS_FHIR_SERVER_READ=off"},
		{name: "the retired any refuses to boot", env: map[string]string{"CDS_FHIR_SERVER_READ": "any"}, wantErr: "CDS_FHIR_SERVER_READ must be private, public or off"},
		{name: "other value refuses to boot", env: map[string]string{"CDS_FHIR_SERVER_READ": "true"}, wantErr: "CDS_FHIR_SERVER_READ must be private, public or off"},
		{name: "a case variant refuses to boot", env: map[string]string{"CDS_FHIR_SERVER_READ": "Public"}, wantErr: "CDS_FHIR_SERVER_READ must be private, public or off"},
		{name: "without the ingress refuses to boot", env: map[string]string{"CDS_FHIR_SERVER_READ": "public"}, noIngress: true, wantErr: "CDS_FHIR_SERVER_READ=public needs PROVIDER_DAVINCI_INGRESS"},
		{name: "unset without the ingress boots", noIngress: true},
		{name: "off without the ingress boots", env: map[string]string{"CDS_FHIR_SERVER_READ": "off"}, noIngress: true, want: "off"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			extra := map[string]string{"PROVIDER_DTR_POPULATE_URL": "https://populate.test/fhir/Questionnaire/$populate"}
			if !tc.noIngress {
				extra["PROVIDER_DAVINCI_INGRESS"] = "1"
				extra["PROVIDER_DAVINCI_INGRESS_BASE_URL"] = "https://gw.test"
				extra["INGRESS_CLIENTS_FILE"] = writeClientsFile(t, testValidClientsJSON(t))
			}
			for k, v := range tc.env {
				extra[k] = v
			}
			var output bytes.Buffer
			previous := log.Writer()
			log.SetOutput(&output)
			defer log.SetOutput(previous)
			b, _, err := buildProviderForPopulate(t, extra)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("build err = %v, want %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("build: %v", err)
			}
			if got := b.fhirServerRead; got != tc.want {
				t.Errorf("Gateway fhirServer read = %q, want %q", got, tc.want)
			}
			if tc.wantLog != "" && !strings.Contains(output.String(), tc.wantLog) {
				t.Errorf("boot log missing %q: %s", tc.wantLog, output.String())
			}
		})
	}
}

// TestBuildWiresConformanceEnforcementToNativeResponder proves build()'s
// NativeOption list actually gives the native CRD responder the SAME
// enforcement policy as the rest of the gateway (WithConformancePolicy,
// beside WithEndpointEvidenceObserver in the nativeOpts literal). Deleting
// that line leaves this red: the responder's own conformance level would stay
// strict regardless of CONFORMANCE_ENFORCEMENT — the responder's own
// CDS-answer certification would keep refusing under
// CONFORMANCE_ENFORCEMENT=none even though the rest of the gateway records
// and relays.
func TestBuildWiresConformanceEnforcementToNativeResponder(t *testing.T) {
	payer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer payer.Close()

	pub, _, _ := ed25519.GenerateKey(rand.Reader)
	keyBody := fmt.Sprintf(`{"pubkey":%q}`, base64.StdEncoding.EncodeToString(pub))
	keys := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(keyBody))
	}))
	defer keys.Close()
	disc := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{`+acceptingWire+`"endpoints":{},"authzPublicKeyURL":%q,"hubTransportKeyURL":%q}`, keys.URL, keys.URL)
	}))
	defer disc.Close()

	for _, tc := range []struct {
		env  string
		want engine.ConformanceEnforcement
	}{
		{"", engine.EnforcementNone},
		{"none", engine.EnforcementNone},
		// The observe and strict rows keep this a fence in every direction:
		// without them, hardcoding the responder's policy to none would pass
		// the absent and none rows.
		{"observe", engine.EnforcementObserve},
		{"strict", engine.EnforcementStrict},
	} {
		dir := t.TempDir()
		id, err := shnsdk.GenerateIdentity("h-test-payer-conformance-" + tc.env)
		if err != nil {
			t.Fatal(err)
		}
		if err := shnsdk.WriteBundle(dir, id, "payer", "https://holder.example"); err != nil {
			t.Fatal(err)
		}
		env := map[string]string{
			"ROLE":                         "payer",
			"SHN_SECRETS":                  dir,
			"SHN_DISCOVERY_URL":            disc.URL,
			"SHN_FAKE_VALIDATOR":           "1",
			"FHIR_DATA_URL":                "https://sor.example/fhir", // required on every role: the holder's own SoR
			"PAYER_DAVINCI_BASE_URL":       payer.URL,
			"PAYER_DAVINCI_CRD_SERVICE_ID": "svc",
		}
		if tc.env != "" {
			env["CONFORMANCE_ENFORCEMENT"] = tc.env
		}
		b, err := build(context.Background(), func(k string) string { return env[k] }, io.Discard, nil)
		if err != nil {
			t.Fatalf("CONFORMANCE_ENFORCEMENT=%q: build: %v", tc.env, err)
		}
		t.Cleanup(func() {
			if b.gateway != nil {
				_ = b.gateway.Close()
			}
		})
		if b.nativeResponder == nil {
			t.Fatalf("CONFORMANCE_ENFORCEMENT=%q: built.nativeResponder is nil — expected native-forward mode to build one (PAYER_DAVINCI_BASE_URL set)", tc.env)
		}
		reader, ok := b.nativeResponder.(interface {
			ConformanceLevelForTest() engine.ConformanceEnforcement
		})
		if !ok {
			t.Fatalf("CONFORMANCE_ENFORCEMENT=%q: nativeResponder %T does not expose ConformanceLevelForTest", tc.env, b.nativeResponder)
		}
		if got := reader.ConformanceLevelForTest(); got != tc.want {
			t.Errorf("CONFORMANCE_ENFORCEMENT=%q: native responder's conformance level = %v, want %v", tc.env, got, tc.want)
		}
	}
}

func TestResolveDiscovery_AnchorKeyURLOverride(t *testing.T) {
	// Discovery advertises one (public) key URL; the env override points at another.
	// The override must win (firstNonEmpty(env, discovery)).
	pub, _, _ := ed25519.GenerateKey(rand.Reader)
	keyBody := fmt.Sprintf(`{"pubkey":%q}`, base64.StdEncoding.EncodeToString(pub))

	var overrideHit bool
	override := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		overrideHit = true
		_, _ = w.Write([]byte(keyBody))
	}))
	defer override.Close()
	disc := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// /discovery doc points the anchor key URLs at a DIFFERENT (unused) place.
		fmt.Fprintf(w, `{`+acceptingWire+`"endpoints":{},"authzPublicKeyURL":"http://unused.invalid/pubkey","hubTransportKeyURL":%q}`, override.URL)
	}))
	defer disc.Close()

	cfg := config{
		DiscoveryURL:       disc.URL,
		AuthzPubkeyURL:     override.URL, // env override → must be used instead of the disc value
		HubTransportKeyURL: override.URL,
	}
	_, _, err := resolveDiscovery(context.Background(), shnsdk.NewClient(), cfg)
	if err != nil {
		t.Fatalf("resolveDiscovery: %v", err)
	}
	if !overrideHit {
		t.Fatal("anchor-key override URL was not fetched — env override did not win over discovery")
	}
}

func TestResolveDiscovery_ResolvesTrustPlanes(t *testing.T) {
	// /discovery advertises consent (and the audit and phg planes the gateway no
	// longer reads); the gateway resolves consent WITHOUT env.
	pub, _, _ := ed25519.GenerateKey(rand.Reader)
	keyBody := fmt.Sprintf(`{"pubkey":%q}`, base64.StdEncoding.EncodeToString(pub))
	keys := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(keyBody))
	}))
	defer keys.Close()
	disc := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{`+acceptingWire+`"endpoints":{"consent":"http://consent.invalid","audit":"http://audit.invalid","phg":"http://phg.invalid"},"authzPublicKeyURL":%q,"hubTransportKeyURL":%q}`, keys.URL, keys.URL)
	}))
	defer disc.Close()

	cfg := config{DiscoveryURL: disc.URL} // NO CONSENT_URL env
	_, ep, err := resolveDiscovery(context.Background(), shnsdk.NewClient(), cfg)
	if err != nil {
		t.Fatalf("resolveDiscovery: %v", err)
	}
	if ep.Consent != "http://consent.invalid" {
		t.Fatalf("consent not resolved from discovery: consent=%q", ep.Consent)
	}
}

// Whether the network's Hub reads the involved list, and a gateway's summary
// of it, is read from the descriptor's hubAccepts, each field on its own:
// listed means on; absent, or another field only, means off.
func TestResolveDiscovery_HubAcceptsInvolved(t *testing.T) {
	pub, _, _ := ed25519.GenerateKey(rand.Reader)
	keyBody := fmt.Sprintf(`{"pubkey":%q}`, base64.StdEncoding.EncodeToString(pub))
	keys := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(keyBody))
	}))
	defer keys.Close()
	for _, tc := range []struct {
		hubAccepts  string
		want        bool
		wantSummary bool
	}{
		{`,"hubAccepts":["involved"]`, true, false},
		{`,"hubAccepts":["involved","involved-summary"]`, true, true},
		{`,"hubAccepts":["involved-summary"]`, false, true},
		{``, false, false},
		{`,"hubAccepts":["somethingElse"]`, false, false},
	} {
		disc := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprintf(w, `{`+acceptingWire+`"authzPublicKeyURL":%q,"hubTransportKeyURL":%q%s}`, keys.URL, keys.URL, tc.hubAccepts)
		}))
		_, ep, err := resolveDiscovery(context.Background(), shnsdk.NewClient(), config{DiscoveryURL: disc.URL})
		disc.Close()
		if err != nil {
			t.Fatalf("resolveDiscovery: %v", err)
		}
		if ep.HubAcceptsInvolved != tc.want || ep.HubAcceptsInvolvedSummary != tc.wantSummary {
			t.Fatalf("hubAccepts %q: HubAcceptsInvolved = %v, HubAcceptsInvolvedSummary = %v, want %v and %v",
				tc.hubAccepts, ep.HubAcceptsInvolved, ep.HubAcceptsInvolvedSummary, tc.want, tc.wantSummary)
		}
	}
}

func TestFetchEd25519Key_BadStatus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "not found", http.StatusNotFound)
	}))
	defer srv.Close()
	if _, err := fetchEd25519Key(context.Background(), srv.Client(), srv.URL+"/missing"); err == nil {
		t.Error("expected error on 404, got nil")
	}
}

func TestFetchEd25519Key_WrongSize(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]string{"pubkey": base64.StdEncoding.EncodeToString(make([]byte, 16))}) //nolint:errcheck
	}))
	defer srv.Close()
	if _, err := fetchEd25519Key(context.Background(), srv.Client(), srv.URL+"/"); err == nil {
		t.Error("expected error on wrong key size, got nil")
	}
}

// resolveDiscovery surfaces disc.FHIRValidateURL into endpoints.FHIRValidate; the
// gateway then applies firstNonEmpty(cfg.FHIRValidateURL, endpoints.FHIRValidate) so an
// explicit env wins and the discovery value applies when env is empty.
func TestResolveDiscovery_SurfacesFHIRValidate(t *testing.T) {
	const wantURL = "https://validator.example/fhir"
	// resolveDiscovery fetches the trust-anchor keys BEFORE returning endpoints, so the
	// advertised key URLs must be reachable (mirrors TestResolveDiscovery_ResolvesTrustPlanes).
	pub, _, _ := ed25519.GenerateKey(rand.Reader)
	keyBody := fmt.Sprintf(`{"pubkey":%q}`, base64.StdEncoding.EncodeToString(pub))
	keys := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(keyBody))
	}))
	defer keys.Close()
	discSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(shnsdk.Discovery{ //nolint:errcheck
			WireProtocolVersion:          "1.1.0",
			WireProtocolVersionsAccepted: []string{"1.1.0", "2.0.0"},
			Endpoints:                    shnsdk.DiscoveryEndpoints{Registrar: "https://reg.example", Hub: "https://hub.example", Authz: "https://authz.example"},
			AuthzPublicKeyURL:            keys.URL,
			HubTransportKeyURL:           keys.URL,
			FHIRValidateURL:              wantURL,
		})
	}))
	defer discSrv.Close()
	_, endpoints, err := resolveDiscovery(context.Background(), discSrv.Client(), config{DiscoveryURL: discSrv.URL})
	if err != nil {
		t.Fatalf("resolveDiscovery: %v", err)
	}
	if endpoints.FHIRValidate != wantURL {
		t.Fatalf("endpoints.FHIRValidate = %q, want %q", endpoints.FHIRValidate, wantURL)
	}
	if got := firstNonEmpty("", endpoints.FHIRValidate); got != wantURL {
		t.Fatalf("env-empty precedence: got %q, want %q", got, wantURL)
	}
	const envURL = "https://local-validator.example/fhir"
	if got := firstNonEmpty(envURL, endpoints.FHIRValidate); got != envURL {
		t.Fatalf("explicit-env precedence: got %q, want %q", got, envURL)
	}
}

func TestLoadConfig_PayerDavinciPartialQuadIsError(t *testing.T) {
	env := map[string]string{
		"ROLE": "payer", "SHN_SECRETS": "/x", "SHN_DISCOVERY_URL": "https://d",
		"PAYER_DAVINCI_BASE_URL":  "https://payer.example",
		"PAYER_DAVINCI_TOKEN_URL": "https://payer.example/token",
		// CLIENT_ID / CLIENT_KEY deliberately missing → hard error.
	}
	_, err := loadConfig(func(k string) string { return env[k] })
	if err == nil || !strings.Contains(err.Error(), "PAYER_DAVINCI_TOKEN_URL requires") {
		t.Fatalf("want partial-quad error, got %v", err)
	}
}

func TestLoadConfig_PayerDavinciBaseOnlyIsOK(t *testing.T) {
	env := map[string]string{
		"ROLE": "payer", "SHN_SECRETS": "/x", "SHN_DISCOVERY_URL": "https://d",
		"PAYER_DAVINCI_BASE_URL": "https://payer.example", // zero creds → deliberate unauthenticated
	}
	cfg, err := loadConfig(func(k string) string { return env[k] })
	if err != nil {
		t.Fatalf("base-only should load: %v", err)
	}
	if cfg.PayerDavinciBaseURL != "https://payer.example" || cfg.PayerDavinciTokenURL != "" {
		t.Errorf("cfg = %+v", cfg)
	}
}

// TestLoadConfig_PayerDavinciContractVersions: the per-peer declared-versions
// block (the "seeded by config" evidence path). Tokens follow the
// registrar admission grammar; malformed or base-less declarations are BOOT
// failures, not runtime surprises.
func TestLoadConfig_PayerDavinciContractVersions(t *testing.T) {
	// happy: parsed, split, whitespace-trimmed
	env := map[string]string{
		"ROLE": "payer", "SHN_SECRETS": "/x", "SHN_DISCOVERY_URL": "https://d",
		"PAYER_DAVINCI_BASE_URL":          "https://payer.example",
		"PAYER_DAVINCI_CONTRACT_VERSIONS": "pa.pas@2.0, pa.crd@2.0",
	}
	cfg, err := loadConfig(func(k string) string { return env[k] })
	if err != nil {
		t.Fatalf("happy path should load: %v", err)
	}
	if len(cfg.PayerDavinciContractVersions) != 2 || cfg.PayerDavinciContractVersions[0] != "pa.pas@2.0" || cfg.PayerDavinciContractVersions[1] != "pa.crd@2.0" {
		t.Fatalf("parsed = %v", cfg.PayerDavinciContractVersions)
	}

	// malformed token → boot error
	env = map[string]string{
		"ROLE": "payer", "SHN_SECRETS": "/x", "SHN_DISCOVERY_URL": "https://d",
		"PAYER_DAVINCI_BASE_URL":          "https://payer.example",
		"PAYER_DAVINCI_CONTRACT_VERSIONS": "PA.PAS@2.0",
	}
	if _, err := loadConfig(func(k string) string { return env[k] }); err == nil || !strings.Contains(err.Error(), "PAYER_DAVINCI_CONTRACT_VERSIONS") {
		t.Fatalf("want malformed-token error, got %v", err)
	}

	// declared without a base URL → boot error (nothing to verify against)
	env = map[string]string{
		"ROLE": "payer", "SHN_SECRETS": "/x", "SHN_DISCOVERY_URL": "https://d",
		"PAYER_DAVINCI_CONTRACT_VERSIONS": "pa.pas@2.0",
	}
	if _, err := loadConfig(func(k string) string { return env[k] }); err == nil || !strings.Contains(err.Error(), "PAYER_DAVINCI_CONTRACT_VERSIONS") {
		t.Fatalf("want base-URL-required error, got %v", err)
	}
}

// TestBootRefusesRemovedPayerIdentitySettings: the payer identity mapping is
// removed (PAYER_DAVINCI_PAYOR_OWN and PAYER_DAVINCI_PAYOR_BACKEND). A gateway
// that sets either to a non-empty value does not start, and the refusal names
// the setting and what the payer's own system does instead, on every role. An
// empty value is unset: a gateway whose environment names either key with an
// empty value starts exactly as one that does not name it.
func TestBootRefusesRemovedPayerIdentitySettings(t *testing.T) {
	const (
		own     = "PAYER_DAVINCI_PAYOR_OWN"
		backend = "PAYER_DAVINCI_PAYOR_BACKEND"
		why     = " was removed and must be unset: the payer's gateway carries the payer identifiers a request names to the payer's own system as sent; that system handles every payer identifier the payer registers on the network"
	)
	base := map[string]string{
		"ROLE": "payer", "SHN_SECRETS": "/x", "SHN_DISCOVERY_URL": "https://d",
		"PAYER_DAVINCI_BASE_URL": "https://payer.example",
	}
	with := func(extra map[string]string) map[string]string {
		e := map[string]string{}
		for k, v := range base {
			e[k] = v
		}
		for k, v := range extra {
			e[k] = v
		}
		return e
	}
	control, err := loadConfig(env(base))
	if err != nil {
		t.Fatalf("control: %v", err)
	}
	for name, extra := range map[string]map[string]string{
		"both keys empty":      {own: "", backend: ""},
		"own alone, empty":     {own: ""},
		"backend alone, empty": {backend: ""},
	} {
		t.Run(name+": boots as unset", func(t *testing.T) {
			cfg, err := loadConfig(env(with(extra)))
			if err != nil {
				t.Fatalf("an empty value refused the boot: %v", err)
			}
			if !reflect.DeepEqual(cfg, control) {
				t.Fatalf("an empty value changed the configuration:\n got %+v\nwant %+v", cfg, control)
			}
		})
	}
	for name, row := range map[string]struct {
		extra map[string]string
		want  string
	}{
		"own alone, set":                   {map[string]string{own: "urn:shn:demo-payer|SHN-BRIDGE-DEMO"}, own},
		"backend alone, set":               {map[string]string{backend: "urn:oid:2.16.840.1.113883.6.300|00001"}, backend},
		"own set, backend empty":           {map[string]string{own: "urn:shn:demo-payer|SHN-BRIDGE-DEMO", backend: ""}, own},
		"backend set, own empty":           {map[string]string{own: "", backend: "urn:oid:2.16.840.1.113883.6.300|00001"}, backend},
		"both set: the first is named":     {map[string]string{own: "urn:shn:demo-payer|SHN-BRIDGE-DEMO", backend: "urn:oid:2.16.840.1.113883.6.300|00001"}, own},
		"a value that is not system|value": {map[string]string{backend: "x"}, backend},
	} {
		t.Run(name+": refused", func(t *testing.T) {
			_, err := loadConfig(env(with(row.extra)))
			if err == nil || err.Error() != "gateway: "+row.want+why {
				t.Fatalf("got %v\nwant gateway: %s%s", err, row.want, why)
			}
		})
	}
	t.Run("refused on every role", func(t *testing.T) {
		for _, role := range []string{"provider", "facility", "phg"} {
			e := map[string]string{"ROLE": role, "SHN_SECRETS": "/x", "SHN_DISCOVERY_URL": "https://d", own: "x"}
			if _, err := loadConfig(env(e)); err == nil || err.Error() != "gateway: "+own+why {
				t.Fatalf("%s: got %v", role, err)
			}
		}
	})
}

// SHN_DEMO_EGRESS_NATIVE_LINES: empty = unset (SHN_CONTRACT_VERSIONS parser
// precedent — a copycat parse must handle this deliberately); unknown line =
// boot refusal; valid lines land on engine Config.EgressNativeLines (via
// config.DemoEgressNativeLines, wired in build()). The boot log build() emits
// when the knob is set is NOT asserted here: build() fails before reaching
// gwCfg construction with this test file's minimal env (no live discovery),
// and no stdout-capturing build() harness exists yet elsewhere in this file —
// per the task brief, the config-field assertion below stands in for it
// rather than growing new harness machinery for one log line.
func TestDemoEgressNativeLinesEnv(t *testing.T) {
	baseEnv := map[string]string{
		"ROLE": "provider", "SHN_SECRETS": "/x", "SHN_DISCOVERY_URL": "https://d",
	}

	t.Run("empty is unset", func(t *testing.T) {
		env := map[string]string{}
		for k, v := range baseEnv {
			env[k] = v
		}
		env["SHN_DEMO_EGRESS_NATIVE_LINES"] = ""
		cfg, err := loadConfig(func(k string) string { return env[k] })
		if err != nil {
			t.Fatalf("empty env should load: %v", err)
		}
		if cfg.DemoEgressNativeLines != nil {
			t.Fatalf("DemoEgressNativeLines = %v, want nil (unset)", cfg.DemoEgressNativeLines)
		}
	})

	t.Run("unknown line refuses boot", func(t *testing.T) {
		env := map[string]string{}
		for k, v := range baseEnv {
			env[k] = v
		}
		env["SHN_DEMO_EGRESS_NATIVE_LINES"] = "9.9"
		_, err := loadConfig(func(k string) string { return env[k] })
		if err == nil || !strings.Contains(err.Error(), "SHN_DEMO_EGRESS_NATIVE_LINES") {
			t.Fatalf("want an SHN_DEMO_EGRESS_NATIVE_LINES-naming refusal, got %v", err)
		}
	})

	t.Run("set but no parseable line refuses boot", func(t *testing.T) {
		// "," (or any all-separator value) must never be a silent no-op: the
		// knob's whole premise is loudness, and a set-but-empty parse leaving
		// DemoEgressNativeLines nil would run un-narrowed while the operator
		// believes the demo narrowing is on.
		env := map[string]string{}
		for k, v := range baseEnv {
			env[k] = v
		}
		env["SHN_DEMO_EGRESS_NATIVE_LINES"] = ","
		_, err := loadConfig(func(k string) string { return env[k] })
		if err == nil || !strings.Contains(err.Error(), "SHN_DEMO_EGRESS_NATIVE_LINES") {
			t.Fatalf("want an SHN_DEMO_EGRESS_NATIVE_LINES-naming refusal for a no-line value, got %v", err)
		}
	})

	t.Run("valid narrows", func(t *testing.T) {
		env := map[string]string{}
		for k, v := range baseEnv {
			env[k] = v
		}
		env["SHN_DEMO_EGRESS_NATIVE_LINES"] = "2.0"
		cfg, err := loadConfig(func(k string) string { return env[k] })
		if err != nil {
			t.Fatalf("valid line should load: %v", err)
		}
		if len(cfg.DemoEgressNativeLines) != 1 || cfg.DemoEgressNativeLines[0] != "2.0" {
			t.Fatalf("DemoEgressNativeLines = %v, want [\"2.0\"]", cfg.DemoEgressNativeLines)
		}
	})
}

// SHN_DEMO_EDGE_CAPTURE: unset ⇒ false; "true" WITH OBSERVER_ADDR set ⇒
// true; any other value ⇒ false — the ordinary loadConfig bool idiom
// (`== "true"`), matching every other config bool (ProviderDTRNative
// et al.); unlike SHN_FAKE_VALIDATOR (build()-only, "1"), this one is a
// loadConfig-literal field like the rest. "true" WITHOUT OBSERVER_ADDR
// gates the EFFECTIVE field back to false — the capture store is only ever
// readable through the observer loopback listener, so capturing with no
// observer configured would silently burn memory on payloads nothing could
// ever retrieve. The boot log build() emits when the flag is set (enabled,
// or requested-but-disabled) is NOT asserted here, for the same reason
// TestDemoEgressNativeLinesEnv's doesn't: build() fails before reaching
// gwCfg construction with this test file's minimal env, and no
// stdout-capturing build() harness exists yet elsewhere in this file — the
// config-field assertion below stands in for it.
func TestDemoEdgeCaptureEnv(t *testing.T) {
	baseEnv := map[string]string{
		"ROLE": "provider", "SHN_SECRETS": "/x", "SHN_DISCOVERY_URL": "https://d",
	}

	t.Run("unset is false", func(t *testing.T) {
		env := map[string]string{}
		for k, v := range baseEnv {
			env[k] = v
		}
		cfg, err := loadConfig(func(k string) string { return env[k] })
		if err != nil {
			t.Fatalf("unset env should load: %v", err)
		}
		if cfg.DemoEdgeCapture {
			t.Fatal("DemoEdgeCapture = true, want false (unset)")
		}
	})

	t.Run("true with OBSERVER_ADDR enables", func(t *testing.T) {
		env := map[string]string{}
		for k, v := range baseEnv {
			env[k] = v
		}
		env["SHN_DEMO_EDGE_CAPTURE"] = "true"
		env["OBSERVER_ADDR"] = "127.0.0.1:9411"
		cfg, err := loadConfig(func(k string) string { return env[k] })
		if err != nil {
			t.Fatalf("true env should load: %v", err)
		}
		if !cfg.DemoEdgeCapture {
			t.Fatal("DemoEdgeCapture = false, want true (OBSERVER_ADDR is set, so a capture would be readable)")
		}
	})

	// Without OBSERVER_ADDR, a captured payload could never be read
	// back (GET /demo/capture/{correlationId} only exists on the observer
	// listener) — the flag must not take effect, and this must be a quiet
	// downgrade (no error), not a boot refusal, so an operator who forgot
	// OBSERVER_ADDR still gets a working (if capture-less) gateway.
	t.Run("true without OBSERVER_ADDR disables (nothing could read it)", func(t *testing.T) {
		env := map[string]string{}
		for k, v := range baseEnv {
			env[k] = v
		}
		env["SHN_DEMO_EDGE_CAPTURE"] = "true"
		cfg, err := loadConfig(func(k string) string { return env[k] })
		if err != nil {
			t.Fatalf("env should load (a quiet downgrade, not a boot refusal): %v", err)
		}
		if cfg.DemoEdgeCapture {
			t.Fatal("DemoEdgeCapture = true, want false (OBSERVER_ADDR unset — nothing could ever read a capture)")
		}
	})

	t.Run("any other value is false", func(t *testing.T) {
		env := map[string]string{}
		for k, v := range baseEnv {
			env[k] = v
		}
		env["SHN_DEMO_EDGE_CAPTURE"] = "1" // not the SHN_FAKE_VALIDATOR-only idiom
		env["OBSERVER_ADDR"] = "127.0.0.1:9411"
		cfg, err := loadConfig(func(k string) string { return env[k] })
		if err != nil {
			t.Fatalf("env should load: %v", err)
		}
		if cfg.DemoEdgeCapture {
			t.Fatal("DemoEdgeCapture = true, want false (only the literal \"true\" enables)")
		}
	})
}

func TestLoadConfig_ProviderDTRNativeRequiresPopulateURL(t *testing.T) {
	env := map[string]string{
		"ROLE": "provider", "SHN_SECRETS": "/x", "SHN_DISCOVERY_URL": "https://d",
		"PROVIDER_DTR_NATIVE": "true",
		// PROVIDER_DTR_POPULATE_URL deliberately unset.
	}
	_, err := loadConfig(func(k string) string { return env[k] })
	if err == nil {
		t.Fatal("want error: PROVIDER_DTR_NATIVE=true without PROVIDER_DTR_POPULATE_URL")
	}
}

// A malformed PROVIDER_DTR_POPULATE_URL fails loud at build (checkOptionalURL),
// consistent with every other URL field — and regardless of mode (the loop validates
// any set URL; NATIVE off here proves the well-formedness check is independent of the
// both-or-neither presence check).
func TestLoadConfig_ProviderDTRPopulateURLMalformed(t *testing.T) {
	env := map[string]string{
		"ROLE": "provider", "SHN_SECRETS": "/x", "SHN_DISCOVERY_URL": "https://d",
		"PROVIDER_DTR_POPULATE_URL": "notaurl", // scheme-less → rejected by checkOptionalURL
	}
	_, err := loadConfig(func(k string) string { return env[k] })
	if err == nil {
		t.Fatal("want error: malformed PROVIDER_DTR_POPULATE_URL")
	}
}

// ---- Ingress config tests ----

// baseProviderEnv returns the minimum env that reaches the ingress validation block:
// ROLE=provider, SHN_SECRETS (required by loadConfig), SHN_DISCOVERY_URL (required),
// and PROVIDER_DAVINCI_INGRESS=1 (enables the ingress block we want to test).
func baseProviderEnv() map[string]string {
	return map[string]string{
		"ROLE":                     "provider",
		"SHN_SECRETS":              "/etc/shn",
		"SHN_DISCOVERY_URL":        "https://disc.test",
		"PROVIDER_DAVINCI_INGRESS": "1",
	}
}

// writeClientsFile writes body to a temp file and returns its path.
func writeClientsFile(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "clients.json")
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// testValidClientsJSON generates a real ES384 SubjectPublicKeyInfo PEM, embeds it
// in a JSON registration array, and returns the JSON string. Generating the PEM in
// Go avoids truncated-PEM literals that wouldn't parse.
func testValidClientsJSON(t *testing.T) string {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	if err != nil {
		t.Fatalf("generate ES384 key: %v", err)
	}
	der, err := x509.MarshalPKIXPublicKey(&k.PublicKey)
	if err != nil {
		t.Fatalf("marshal PKIX pubkey: %v", err)
	}
	pemBytes := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})

	type clientEntry struct {
		ClientID     string   `json:"client_id"`
		Alg          string   `json:"alg"`
		PublicKeyPEM string   `json:"public_key_pem"`
		Scopes       []string `json:"scopes"`
	}
	entries := []clientEntry{
		{
			ClientID:     "br-provider",
			Alg:          "ES384",
			PublicKeyPEM: string(pemBytes),
			Scopes:       []string{"system/Davinci.write"},
		},
	}
	raw, err := json.Marshal(entries)
	if err != nil {
		t.Fatalf("marshal clients JSON: %v", err)
	}
	return string(raw)
}

// TestLoadConfig_IngressRequiresBaseURLAndClients: ingress on, but no base URL / no
// clients → hard boot error (all-or-nothing FR-G13 posture).
func TestLoadConfig_IngressRequiresBaseURLAndClients(t *testing.T) {
	e := baseProviderEnv()
	// No PROVIDER_DAVINCI_INGRESS_BASE_URL; no INGRESS_CLIENTS_FILE.
	if _, err := loadConfig(func(k string) string { return e[k] }); err == nil {
		t.Fatal("ingress enabled with no base URL/clients: want error, got nil")
	}
}

// TestLoadConfig_IngressBaseURLMalformed: a scheme-less base URL fails the
// checkOptionalURL loop before reaching the ingress block.
func TestLoadConfig_IngressBaseURLMalformed(t *testing.T) {
	e := baseProviderEnv()
	e["PROVIDER_DAVINCI_INGRESS_BASE_URL"] = "notaurl"
	e["INGRESS_CLIENTS_FILE"] = writeClientsFile(t, testValidClientsJSON(t))
	_, err := loadConfig(func(k string) string { return e[k] })
	if err == nil {
		t.Fatal("malformed PROVIDER_DAVINCI_INGRESS_BASE_URL: want error, got nil")
	}
	if !strings.Contains(err.Error(), "PROVIDER_DAVINCI_INGRESS_BASE_URL") {
		t.Fatalf("error should reference the env var name, got: %v", err)
	}
}

// TestLoadConfig_IngressBaseURLSetButNoClients: the most likely misconfig — operator
// sets PROVIDER_DAVINCI_INGRESS and PROVIDER_DAVINCI_INGRESS_BASE_URL but forgets
// INGRESS_CLIENTS_FILE → hard error on the zero-clients branch.
func TestLoadConfig_IngressBaseURLSetButNoClients(t *testing.T) {
	e := baseProviderEnv()
	e["PROVIDER_DAVINCI_INGRESS_BASE_URL"] = "https://gw.test"
	// INGRESS_CLIENTS_FILE deliberately unset.
	_, err := loadConfig(func(k string) string { return e[k] })
	if err == nil {
		t.Fatal("ingress with base URL but no clients file: want error, got nil")
	}
	if !strings.Contains(err.Error(), "INGRESS_CLIENTS_FILE") {
		t.Fatalf("error should reference INGRESS_CLIENTS_FILE, got: %v", err)
	}
}

// TestLoadConfig_IngressRejectsBadAlg: alg HS256 is rejected outright (only ES384|RS384 allowed).
func TestLoadConfig_IngressRejectsBadAlg(t *testing.T) {
	e := baseProviderEnv()
	e["PROVIDER_DAVINCI_INGRESS_BASE_URL"] = "https://gw.test"
	e["INGRESS_CLIENTS_FILE"] = writeClientsFile(t,
		`[{"client_id":"x","alg":"HS256","public_key_pem":"irrelevant"}]`)
	if _, err := loadConfig(func(k string) string { return e[k] }); err == nil {
		t.Fatal("bad-alg (HS256): want error, got nil")
	}
}

// TestLoadConfig_IngressRejectsBadPEM: valid alg (ES384) but malformed PEM → hard error.
func TestLoadConfig_IngressRejectsBadPEM(t *testing.T) {
	e := baseProviderEnv()
	e["PROVIDER_DAVINCI_INGRESS_BASE_URL"] = "https://gw.test"
	e["INGRESS_CLIENTS_FILE"] = writeClientsFile(t,
		`[{"client_id":"x","alg":"ES384","public_key_pem":"nope"}]`)
	if _, err := loadConfig(func(k string) string { return e[k] }); err == nil {
		t.Fatal("bad-PEM (ES384/nope): want error, got nil")
	}
}

// TestLoadConfig_IngressValid: base URL + a real ES384 registration → success.
func TestLoadConfig_IngressValid(t *testing.T) {
	e := baseProviderEnv()
	e["PROVIDER_DAVINCI_INGRESS_BASE_URL"] = "https://gw.test"
	e["INGRESS_CLIENTS_FILE"] = writeClientsFile(t, testValidClientsJSON(t))
	cfg, err := loadConfig(func(k string) string { return e[k] })
	if err != nil {
		t.Fatalf("valid ingress config: %v", err)
	}
	if len(cfg.IngressClients) != 1 {
		t.Fatalf("IngressClients: want 1, got %d", len(cfg.IngressClients))
	}
	if cfg.IngressBaseURL != "https://gw.test" {
		t.Fatalf("IngressBaseURL = %q, want %q", cfg.IngressBaseURL, "https://gw.test")
	}
}

// ---- provider-data origination config tests ----

// TestLoadConfig_ProviderDataRequiresPopulateURL: on a provider's gateway,
// ORIGINATION_PROFILE=provider-data or demo without PROVIDER_DTR_POPULATE_URL is a
// boot error (the operated $populate endpoint is the crux of both lanes).
func TestLoadConfig_ProviderDataRequiresPopulateURL(t *testing.T) {
	// An unset ROLE is a provider's gateway, so it refuses too.
	for _, role := range []string{"provider", ""} {
		for _, profile := range []string{"provider-data", "demo"} {
			e := map[string]string{
				"ROLE":                role,
				"SHN_SECRETS":         "/x",
				"SHN_DISCOVERY_URL":   "https://d",
				"ORIGINATION_PROFILE": profile,
				// PROVIDER_DTR_POPULATE_URL deliberately unset.
			}
			_, err := loadConfig(func(k string) string { return e[k] })
			if err == nil {
				t.Errorf("ROLE=%q: want error: ORIGINATION_PROFILE=%s without PROVIDER_DTR_POPULATE_URL", role, profile)
				continue
			}
			if !strings.Contains(err.Error(), "PROVIDER_DTR_POPULATE_URL") {
				t.Errorf("ROLE=%q ORIGINATION_PROFILE=%s: error should reference PROVIDER_DTR_POPULATE_URL, got: %v", role, profile, err)
			}
		}
	}
}

// TestLoadConfig_ProviderDataWithPopulateURLIsOK: the minimum valid provider-data config
// loads cleanly and the OriginationProfile is carried.
func TestLoadConfig_ProviderDataWithPopulateURLIsOK(t *testing.T) {
	e := map[string]string{
		"ROLE":                      "provider",
		"SHN_SECRETS":               "/x",
		"SHN_DISCOVERY_URL":         "https://d",
		"ORIGINATION_PROFILE":       "provider-data",
		"PROVIDER_DTR_POPULATE_URL": "https://populate.test/fhir/Questionnaire/$populate",
	}
	cfg, err := loadConfig(func(k string) string { return e[k] })
	if err != nil {
		t.Fatalf("valid provider-data config: %v", err)
	}
	if cfg.OriginationProfile != "provider-data" {
		t.Fatalf("OriginationProfile = %q, want %q", cfg.OriginationProfile, "provider-data")
	}
	if cfg.ProviderDTRPopulateURL != "https://populate.test/fhir/Questionnaire/$populate" {
		t.Fatalf("ProviderDTRPopulateURL = %q, want full URL", cfg.ProviderDTRPopulateURL)
	}
}

// TestLoadConfig_ResponderProfileNeedsNoPopulateURL: only a provider originates, so a
// payer's or facility's gateway that sets an origination profile boots without
// PROVIDER_DTR_POPULATE_URL. The provider still refuses without it
// (TestLoadConfig_ProviderDataRequiresPopulateURL).
func TestLoadConfig_ResponderProfileNeedsNoPopulateURL(t *testing.T) {
	for _, role := range []string{"payer", "facility"} {
		for _, profile := range []string{"demo", "provider-data"} {
			e := map[string]string{
				"ROLE":                role,
				"SHN_SECRETS":         "/x",
				"SHN_DISCOVERY_URL":   "https://d",
				"ORIGINATION_PROFILE": profile,
				// PROVIDER_DTR_POPULATE_URL deliberately unset.
			}
			cfg, err := loadConfig(func(k string) string { return e[k] })
			if err != nil {
				t.Errorf("ROLE=%s ORIGINATION_PROFILE=%s without PROVIDER_DTR_POPULATE_URL: %v", role, profile, err)
				continue
			}
			if cfg.OriginationProfile != profile {
				t.Errorf("ROLE=%s: OriginationProfile = %q, want %q", role, cfg.OriginationProfile, profile)
			}
		}
	}
}

// TestRequiresOperatedPopulate_ProviderOnly pins the predicate both the boot check and
// the populate wiring read.
func TestRequiresOperatedPopulate_ProviderOnly(t *testing.T) {
	for _, row := range []struct {
		role, profile string
		want          bool
	}{
		{"provider", "demo", true},
		{"provider", "provider-data", true},
		{"provider", "", false},
		{"payer", "demo", false},
		{"payer", "provider-data", false},
		{"facility", "demo", false},
		{"phg", "provider-data", false},
	} {
		if got := requiresOperatedPopulate(row.role, row.profile); got != row.want {
			t.Errorf("requiresOperatedPopulate(%q, %q) = %v, want %v", row.role, row.profile, got, row.want)
		}
	}
}

// TestLoadConfig_UnsetOriginationProfileIsModuleOneOff: a provider that
// declares no ORIGINATION_PROFILE runs no module 1, so it boots with no module 1
// configuration at all: no profile, no operated $populate, no NPI and no
// /scenario callers. Its profile stays unset; before v1.0.0 it was normalized to
// "demo", which required PROVIDER_DTR_POPULATE_URL of every provider.
func TestLoadConfig_UnsetOriginationProfileIsModuleOneOff(t *testing.T) {
	e := map[string]string{
		"ROLE":              "provider",
		"SHN_SECRETS":       "/x",
		"SHN_DISCOVERY_URL": "https://d",
	}
	cfg, err := loadConfig(func(k string) string { return e[k] })
	if err != nil {
		t.Fatalf("a provider with no module 1 configuration: %v", err)
	}
	if cfg.OriginationProfile != "" {
		t.Fatalf("OriginationProfile = %q, want unset (module 1 off)", cfg.OriginationProfile)
	}
}

// TestLoadConfig_RefusesUnknownOriginationProfile: ORIGINATION_PROFILE takes only the
// lanes the engine implements. Any other value — a retired lane name, a typo, or a known
// name in another case or with surrounding whitespace (the value is compared exactly,
// never folded) — would reach the engine as a lane no origination path recognises, and
// the PAS request it built would carry a payer Organization the payer's own system never
// supplied. The gateway refuses to boot instead, on every role, naming the accepted
// values. PROVIDER_DTR_POPULATE_URL is set so the refusal is this guard's, not the
// operated-$populate requirement's.
func TestLoadConfig_RefusesUnknownOriginationProfile(t *testing.T) {
	unknown := []string{
		"relay-only", "unknown-lane", "payer-data", "provider_data", "provider",
		"Demo", "DEMO", "Provider-Data",
		" demo", "demo ", "\tprovider-data\n", " ",
	}
	for _, role := range []string{"provider", "payer", "facility", "phg"} {
		for _, v := range unknown {
			t.Run(role+"/"+v, func(t *testing.T) {
				e := map[string]string{
					"ROLE":                      role,
					"SHN_SECRETS":               "/x",
					"SHN_DISCOVERY_URL":         "https://d",
					"PROVIDER_DTR_POPULATE_URL": "https://populate.test/fhir/Questionnaire/$populate",
					"ORIGINATION_PROFILE":       v,
				}
				_, err := loadConfig(env(e))
				want := fmt.Sprintf("gateway: invalid ORIGINATION_PROFILE %q (must be demo|provider-data, or unset)", v)
				if err == nil || err.Error() != want {
					t.Fatalf("ORIGINATION_PROFILE=%q on ROLE=%s: err = %v, want %q", v, role, err, want)
				}
			})
		}
	}
}

// TestLoadConfig_AcceptedOriginationProfilesBoot: the accepted values, and unset, load
// on every role, as given: unset is module 1 off, on every role.
func TestLoadConfig_AcceptedOriginationProfilesBoot(t *testing.T) {
	for _, tc := range []struct{ role, value, want string }{
		{"provider", "", ""},
		{"provider", "demo", "demo"},
		{"provider", "provider-data", "provider-data"},
		{"payer", "", ""},
		{"payer", "demo", "demo"},
		{"payer", "provider-data", "provider-data"},
		{"facility", "", ""},
		{"facility", "demo", "demo"},
		{"facility", "provider-data", "provider-data"},
		{"phg", "", ""},
		{"phg", "demo", "demo"},
		{"phg", "provider-data", "provider-data"},
	} {
		t.Run(tc.role+"/"+tc.value, func(t *testing.T) {
			e := map[string]string{
				"ROLE":                      tc.role,
				"SHN_SECRETS":               "/x",
				"SHN_DISCOVERY_URL":         "https://d",
				"PROVIDER_DTR_POPULATE_URL": "https://populate.test/fhir/Questionnaire/$populate",
			}
			if tc.value != "" {
				e["ORIGINATION_PROFILE"] = tc.value
			}
			cfg, err := loadConfig(env(e))
			if err != nil {
				t.Fatalf("ORIGINATION_PROFILE=%q on ROLE=%s: %v", tc.value, tc.role, err)
			}
			if cfg.OriginationProfile != tc.want {
				t.Fatalf("OriginationProfile = %q, want %q", cfg.OriginationProfile, tc.want)
			}
		})
	}
}

// TestLoadConfig_SetButEmptyOriginationProfileIsUnset documents ORIGINATION_PROFILE set
// to the empty string: unset, module 1 off, on every role, never refused. getenv cannot tell set-but-empty from unset (the binary reads its
// environment with os.Getenv, which returns "" for both), so this is the unset rule
// stated for the deployment that writes ORIGINATION_PROFILE= explicitly.
func TestLoadConfig_SetButEmptyOriginationProfileIsUnset(t *testing.T) {
	for _, tc := range []struct{ role, want string }{
		{"provider", ""},
		{"payer", ""},
	} {
		t.Run(tc.role+"/set-but-empty", func(t *testing.T) {
			e := map[string]string{
				"ROLE":                      tc.role,
				"SHN_SECRETS":               "/x",
				"SHN_DISCOVERY_URL":         "https://d",
				"PROVIDER_DTR_POPULATE_URL": "https://populate.test/fhir/Questionnaire/$populate",
				"ORIGINATION_PROFILE":       "",
			}
			cfg, err := loadConfig(env(e))
			if err != nil {
				t.Fatalf("ORIGINATION_PROFILE=\"\" on ROLE=%s: %v", tc.role, err)
			}
			if cfg.OriginationProfile != tc.want {
				t.Fatalf("OriginationProfile = %q, want %q", cfg.OriginationProfile, tc.want)
			}
		})
	}
}

// TestLoadConfig_DispatchEnvVars: PAYER_DAVINCI_DISPATCH_SERVICE_ID is carried
// into the config field WithCRDDispatchService reads (the crd-order-dispatch leg).
func TestLoadConfig_DispatchEnvVars(t *testing.T) {
	e := map[string]string{
		"ROLE":                              "payer",
		"SHN_SECRETS":                       "/x",
		"SHN_DISCOVERY_URL":                 "https://d",
		"PAYER_DAVINCI_DISPATCH_SERVICE_ID": "order-dispatch-crd",
	}
	cfg, err := loadConfig(func(k string) string { return e[k] })
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if cfg.PayerDavinciDispatchServiceID != "order-dispatch-crd" {
		t.Fatalf("PayerDavinciDispatchServiceID = %q; want %q", cfg.PayerDavinciDispatchServiceID, "order-dispatch-crd")
	}
}

// TestBootRefusesRemovedSetting: a deployment that still sets a removed
// setting does not start, and the refusal names the setting and what replaced
// it, so the change is never silent.
func TestBootRefusesRemovedSetting(t *testing.T) {
	base := map[string]string{
		"ROLE":                              "payer",
		"SHN_SECRETS":                       "/x",
		"SHN_DISCOVERY_URL":                 "https://d",
		"PAYER_DAVINCI_CRD_SERVICE_ID":      "order-sign-crd",
		"PAYER_DAVINCI_DISPATCH_SERVICE_ID": "order-dispatch-crd",
	}
	if _, err := loadConfig(env(base)); err != nil {
		t.Fatalf("control: %v", err)
	}
	for key, want := range map[string]string{
		"PAYER_DAVINCI_CRD_COVERAGE_BUNDLE": "gateway: PAYER_DAVINCI_CRD_COVERAGE_BUNDLE was removed and must be unset: the payer receives the CDS Hooks request as the provider's system sent it; a coverage prefetch template that is a search is answered with a searchset Bundle",
		"PAYER_DAVINCI_CRD_HOOK":            "gateway: PAYER_DAVINCI_CRD_HOOK was removed and must be unset: the request's hook is never changed; the payer's CDS service is chosen by the request's hook (PAYER_DAVINCI_CRD_SERVICE_ID still names one)",
		"PAYER_DAVINCI_DISPATCH_HOOK":       "gateway: PAYER_DAVINCI_DISPATCH_HOOK was removed and must be unset: the request's hook is never changed; the payer's CDS service is chosen by the request's hook (PAYER_DAVINCI_DISPATCH_SERVICE_ID still names one)",
	} {
		for _, value := range []string{"true", "order-sign", "false"} {
			t.Run(key+"="+value, func(t *testing.T) {
				e := map[string]string{key: value}
				for k, v := range base {
					e[k] = v
				}
				_, err := loadConfig(env(e))
				if err == nil || err.Error() != want {
					t.Fatalf("got %v\nwant %s", err, want)
				}
			})
		}
		t.Run(key+" on every role", func(t *testing.T) {
			e := map[string]string{"ROLE": "provider", "SHN_SECRETS": "/x", "SHN_DISCOVERY_URL": "https://d", key: "x"}
			if _, err := loadConfig(env(e)); err == nil || err.Error() != want {
				t.Fatalf("got %v", err)
			}
		})
	}
	t.Run("several removed settings name the first in order", func(t *testing.T) {
		e := map[string]string{"PAYER_DAVINCI_DISPATCH_HOOK": "x", "PAYER_DAVINCI_CRD_HOOK": "x"}
		for k, v := range base {
			e[k] = v
		}
		if _, err := loadConfig(env(e)); err == nil || !strings.HasPrefix(err.Error(), "gateway: PAYER_DAVINCI_CRD_HOOK was removed") {
			t.Fatalf("got %v", err)
		}
	})
}

// TestConvergeRegistry_CarriesPayerIDs verifies convergeRegistry copies a fed
// holder's PayerIDs onto the resulting RegistryEntry (FR-G41) — the gateway's
// converged in-memory registry is FeedPayerRouter's index source, so a payer
// holder's claims must survive the /holders → Registry snapshot.
func TestConvergeRegistry_CarriesPayerIDs(t *testing.T) {
	var enc [32]byte
	enc[0], enc[31] = 7, 9
	var signPub [ed25519.PublicKeySize]byte
	signPub[0] = 3
	holder := shnsdk.Holder{
		ID:       "payer-b",
		Role:     "payer",
		EncPub:   base64.StdEncoding.EncodeToString(enc[:]),
		SignPub:  base64.StdEncoding.EncodeToString(signPub[:]),
		BaseURL:  "https://payer-b.example",
		PayerIDs: []shnsdk.PayerIdentifier{{System: "urn:oid:2.16.840.1.113883.6.300", Value: "00078"}},
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode([]shnsdk.Holder{holder})
	}))
	defer srv.Close()

	reg := shnsdk.NewRegistry()
	if _, err := convergeRegistry(context.Background(), http.DefaultClient, srv.URL, reg); err != nil {
		t.Fatalf("convergeRegistry: %v", err)
	}
	entry, ok := reg.Lookup("payer-b")
	if !ok {
		t.Fatal("payer-b missing from converged registry")
	}
	if len(entry.PayerIDs) != 1 || entry.PayerIDs[0] != holder.PayerIDs[0] {
		t.Fatalf("PayerIDs not converged: want %+v, got %+v", holder.PayerIDs, entry.PayerIDs)
	}
}

// TestConvergeRegistry_CarriesProviderIDs: a provider holder's
// operator-attested organization identifiers survive the /holders → Registry
// snapshot, the index the payer's gateway routes an attachment-request Task by.
// A holder with none converges with none.
func TestConvergeRegistry_CarriesProviderIDs(t *testing.T) {
	var enc [32]byte
	enc[0], enc[31] = 7, 9
	var signPub [ed25519.PublicKeySize]byte
	signPub[0] = 3
	attested := shnsdk.Holder{
		ID:          "provider-b",
		Role:        "provider",
		EncPub:      base64.StdEncoding.EncodeToString(enc[:]),
		SignPub:     base64.StdEncoding.EncodeToString(signPub[:]),
		BaseURL:     "https://provider-b.example",
		ProviderIDs: []shnsdk.ProviderIdentifier{{System: "http://hl7.org/fhir/sid/us-npi", Value: "1234567893"}},
	}
	bare := attested
	bare.ID, bare.ProviderIDs = "provider-c", nil
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode([]shnsdk.Holder{attested, bare})
	}))
	defer srv.Close()

	reg := shnsdk.NewRegistry()
	if _, err := convergeRegistry(context.Background(), http.DefaultClient, srv.URL, reg); err != nil {
		t.Fatalf("convergeRegistry: %v", err)
	}
	entry, ok := reg.Lookup("provider-b")
	if !ok || len(entry.ProviderIDs) != 1 || entry.ProviderIDs[0] != attested.ProviderIDs[0] {
		t.Fatalf("ProviderIDs not converged: want %+v, got %+v (%v)", attested.ProviderIDs, entry.ProviderIDs, ok)
	}
	if e, _ := reg.Lookup("provider-c"); e.ProviderIDs != nil {
		t.Fatalf("a holder attested for none converged %+v", e.ProviderIDs)
	}
}

// TestConvergeRegistry_CarriesMessageFrames verifies convergeRegistry copies a
// fed holder's MessageFrames onto the resulting RegistryEntry — the peer cache
// must thread the feed's self-declared frame capability so the responder-side
// reader (Gateway.frameNegotiated, which looks the requester's entry up in this
// registry) can negotiate on it (the opaque-payload frame contract). This test proves
// the field survives the /holders → Registry snapshot that reader depends on.
func TestConvergeRegistry_CarriesMessageFrames(t *testing.T) {
	var enc [32]byte
	enc[0], enc[31] = 7, 9
	var signPub [ed25519.PublicKeySize]byte
	signPub[0] = 3
	holder := shnsdk.Holder{
		ID:            "payer-b",
		Role:          "payer",
		EncPub:        base64.StdEncoding.EncodeToString(enc[:]),
		SignPub:       base64.StdEncoding.EncodeToString(signPub[:]),
		BaseURL:       "https://payer-b.example",
		MessageFrames: []string{"v1"},
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode([]shnsdk.Holder{holder})
	}))
	defer srv.Close()

	reg := shnsdk.NewRegistry()
	if _, err := convergeRegistry(context.Background(), http.DefaultClient, srv.URL, reg); err != nil {
		t.Fatalf("convergeRegistry: %v", err)
	}
	entry, ok := reg.Lookup("payer-b")
	if !ok {
		t.Fatal("payer-b missing from converged registry")
	}
	if !shnsdk.SupportsMessageFrameV1(entry.MessageFrames) {
		t.Fatalf("MessageFrames not converged: want v1 support, got %v", entry.MessageFrames)
	}
}

// TestConvergeRegistry_CarriesContractVersions verifies convergeRegistry copies
// a fed holder's ContractVersions onto the resulting RegistryEntry — the peer
// cache must thread the feed's self-declared contract lines so the
// version-aware recipient filter can read them.
func TestConvergeRegistry_CarriesContractVersions(t *testing.T) {
	var enc [32]byte
	enc[0], enc[31] = 7, 9
	var signPub [ed25519.PublicKeySize]byte
	signPub[0] = 3
	holder := shnsdk.Holder{
		ID:               "payer-b",
		Role:             "payer",
		EncPub:           base64.StdEncoding.EncodeToString(enc[:]),
		SignPub:          base64.StdEncoding.EncodeToString(signPub[:]),
		BaseURL:          "https://payer-b.example",
		ContractVersions: []string{"pa.pas@2.0"},
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode([]shnsdk.Holder{holder})
	}))
	defer srv.Close()

	reg := shnsdk.NewRegistry()
	if _, err := convergeRegistry(context.Background(), http.DefaultClient, srv.URL, reg); err != nil {
		t.Fatalf("convergeRegistry: %v", err)
	}
	entry, ok := reg.Lookup("payer-b")
	if !ok {
		t.Fatal("payer-b missing from converged registry")
	}
	if len(entry.ContractVersions) != 1 || entry.ContractVersions[0] != "pa.pas@2.0" {
		t.Fatalf("ContractVersions not converged: got %v", entry.ContractVersions)
	}
}

// TestConvergeRegistry_ReturnsCount verifies the count return equals the number
// of holders actually converged into reg (successful reg.Set iterations) — the
// count feeds cell.RecordSuccess(n) so /health's registrar-poller check reports
// a real feed size, not just "no error".
func TestConvergeRegistry_ReturnsCount(t *testing.T) {
	var enc1, enc2 [32]byte
	enc1[0] = 1
	enc2[0] = 2
	holders := []shnsdk.Holder{
		{ID: "h1", Role: "provider", EncPub: base64.StdEncoding.EncodeToString(enc1[:]), BaseURL: "https://h1.example"},
		{ID: "h2", Role: "payer", EncPub: base64.StdEncoding.EncodeToString(enc2[:]), BaseURL: "https://h2.example"},
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(holders)
	}))
	defer srv.Close()

	reg := shnsdk.NewRegistry()
	n, err := convergeRegistry(context.Background(), http.DefaultClient, srv.URL, reg)
	if err != nil {
		t.Fatalf("convergeRegistry: %v", err)
	}
	if n != 2 {
		t.Fatalf("n = %d, want 2", n)
	}
	if _, ok := reg.Lookup("h1"); !ok {
		t.Fatal("h1 missing from converged registry")
	}
	if _, ok := reg.Lookup("h2"); !ok {
		t.Fatal("h2 missing from converged registry")
	}
}

// TestPollFeed_RecordsCell drives pollFeed against a flip-flop feed (first tick
// 500s, second tick returns a valid one-holder /holders JSON) and asserts the
// PollerCell sees BOTH the transient error (this path's first-ever error
// visibility) and the eventual success.
func TestPollFeed_RecordsCell(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	allowSuccess := make(chan struct{})
	var calls int32
	var enc [32]byte
	enc[0] = 1
	holder := shnsdk.Holder{ID: "h1", Role: "provider", EncPub: base64.StdEncoding.EncodeToString(enc[:]), BaseURL: "https://h1.example"}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if atomic.AddInt32(&calls, 1) == 1 {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		// Keep the error observable until the test acknowledges it. A scheduler
		// delay must not let the next success erase the state under inspection.
		select {
		case <-allowSuccess:
		case <-r.Context().Done():
			return
		}
		_ = json.NewEncoder(w).Encode([]shnsdk.Holder{holder})
	}))

	cell := health.NewPollerCell("registrar-poller", time.Minute)
	reg := shnsdk.NewRegistry()
	feed := newFeedFreshness(time.Now)
	done := make(chan struct{})
	go func() {
		defer close(done)
		pollFeed(ctx, srv.Client(), srv.URL, reg, 5*time.Millisecond, cell, feed)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
		srv.Close()
	})

	var sawError bool
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		c := cell.Check(context.Background())
		if !sawError && c.Status == health.StatusDegraded && c.LastError != "" {
			sawError = true
			// MON-R26: a failed read leaves the feed with no fresh read.
			if _, _, ok := feed.read(); ok {
				t.Fatal("the feed's freshness recorded a failed read")
			}
			close(allowSuccess)
		}
		if c.LastSuccess != "" && c.HolderCount == 1 {
			break
		}
		time.Sleep(2 * time.Millisecond)
	}
	if !sawError {
		t.Fatal("expected the first (500) tick to record a degraded/error state on the cell before success")
	}
	final := cell.Check(context.Background())
	if final.LastSuccess == "" || final.HolderCount != 1 {
		t.Fatalf("final cell state = %+v, want a recorded success with holderCount 1", final)
	}
	if _, ok := reg.Lookup("h1"); !ok {
		t.Fatal("h1 missing from registry after pollFeed converged")
	}
	if _, peers, ok := feed.read(); !ok || peers != 1 {
		t.Fatalf("feed freshness = ok %v peers %d, want the success with 1 holder", ok, peers)
	}
}

func TestLoadConfig_PayerDavinciSecretOnlyIsOK(t *testing.T) {
	env := map[string]string{
		"ROLE": "payer", "SHN_SECRETS": "/x", "SHN_DISCOVERY_URL": "https://d",
		"PAYER_DAVINCI_BASE_URL":      "https://payer.example",
		"PAYER_DAVINCI_TOKEN_URL":     "https://payer.example/token",
		"PAYER_DAVINCI_CLIENT_ID":     "gw",
		"PAYER_DAVINCI_CLIENT_SECRET": "s3cret",
	}
	cfg, err := loadConfig(func(k string) string { return env[k] })
	if err != nil {
		t.Fatalf("secret-only block should load: %v", err)
	}
	if cfg.PayerDavinciClientSecret != "s3cret" {
		t.Errorf("cfg = %+v", cfg)
	}
}

func TestLoadConfig_PayerDavinciMixedModesIsError(t *testing.T) {
	env := map[string]string{
		"ROLE": "payer", "SHN_SECRETS": "/x", "SHN_DISCOVERY_URL": "https://d",
		"PAYER_DAVINCI_BASE_URL":      "https://payer.example",
		"PAYER_DAVINCI_TOKEN_URL":     "https://payer.example/token",
		"PAYER_DAVINCI_CLIENT_ID":     "gw",
		"PAYER_DAVINCI_CLIENT_KEY":    "/keys/k.pem",
		"PAYER_DAVINCI_CLIENT_ALG":    "ES384",
		"PAYER_DAVINCI_CLIENT_SECRET": "s3cret",
	}
	_, err := loadConfig(func(k string) string { return env[k] })
	if err == nil || !strings.Contains(err.Error(), "not both") {
		t.Fatalf("want mixed-modes error, got %v", err)
	}
}

func TestLoadConfig_PayerDavinciAlgAlongsideSecretIsError(t *testing.T) {
	env := map[string]string{
		"ROLE": "payer", "SHN_SECRETS": "/x", "SHN_DISCOVERY_URL": "https://d",
		"PAYER_DAVINCI_BASE_URL":      "https://payer.example",
		"PAYER_DAVINCI_TOKEN_URL":     "https://payer.example/token",
		"PAYER_DAVINCI_CLIENT_ID":     "gw",
		"PAYER_DAVINCI_CLIENT_ALG":    "ES384", // jwt-mode var without its KEY, plus SECRET
		"PAYER_DAVINCI_CLIENT_SECRET": "s3cret",
	}
	_, err := loadConfig(func(k string) string { return env[k] })
	if err == nil || !strings.Contains(err.Error(), "not both") {
		t.Fatalf("want mixed-modes error, got %v", err)
	}
}

func TestLoadConfig_FHIRSecretOnlyIsOK(t *testing.T) {
	env := map[string]string{
		"ROLE": "provider", "SHN_SECRETS": "/x", "SHN_DISCOVERY_URL": "https://d",
		"FHIR_DATA_URL":             "https://sor.example/fhir",
		"FHIR_TOKEN_URL":            "https://sor.example/token",
		"FHIR_CLIENT_ID":            "gw",
		"FHIR_CLIENT_SECRET":        "s3cret",
		"PROVIDER_DTR_POPULATE_URL": "https://populate.test/fhir/Questionnaire/$populate",
	}
	cfg, err := loadConfig(func(k string) string { return env[k] })
	if err != nil {
		t.Fatalf("secret-only FHIR block should load: %v", err)
	}
	if cfg.FHIRClientSecret != "s3cret" {
		t.Errorf("cfg = %+v", cfg)
	}
}

func TestLoadConfig_FHIRMixedModesIsError(t *testing.T) {
	env := map[string]string{
		"ROLE": "provider", "SHN_SECRETS": "/x", "SHN_DISCOVERY_URL": "https://d",
		"FHIR_DATA_URL":      "https://sor.example/fhir",
		"FHIR_TOKEN_URL":     "https://sor.example/token",
		"FHIR_CLIENT_ID":     "gw",
		"FHIR_CLIENT_KEY":    "/keys/k.pem",
		"FHIR_CLIENT_ALG":    "ES384",
		"FHIR_CLIENT_SECRET": "s3cret",
	}
	_, err := loadConfig(func(k string) string { return env[k] })
	if err == nil || !strings.Contains(err.Error(), "not both") {
		t.Fatalf("want mixed-modes error, got %v", err)
	}
}

// buildEnvWithBundle writes a real registration bundle with the given role into a
// temp dir and returns the minimal env for build(). SHN_DISCOVERY_URL points at a
// closed local port — hermetic, no live network. A caller that reaches
// discovery points it at a server instead (unreachableDiscovery): a refused
// boot fetch is tried again.
func buildEnvWithBundle(t *testing.T, bundleRole, envRole string) map[string]string {
	t.Helper()
	dir := t.TempDir()
	id, err := shnsdk.GenerateIdentity("h-test")
	if err != nil {
		t.Fatal(err)
	}
	if err := shnsdk.WriteBundle(dir, id, bundleRole, "https://holder.example"); err != nil {
		t.Fatal(err)
	}
	return map[string]string{
		"ROLE": envRole, "SHN_SECRETS": dir, "SHN_DISCOVERY_URL": "http://127.0.0.1:1",
	}
}

func TestBuild_RoleBundleMismatchFailsFast(t *testing.T) {
	env := buildEnvWithBundle(t, "payer", "provider")
	_, err := build(context.Background(), func(k string) string { return env[k] }, io.Discard, nil)
	if err == nil || !strings.Contains(err.Error(), "bundle registered as payer") {
		t.Fatalf("want role-mismatch boot error, got %v", err)
	}
}

// unreachableDiscovery is a discovery URL whose server answers 404, which the
// boot fetch does not try again, so build() fails fast at discovery.
func unreachableDiscovery(t *testing.T) string {
	t.Helper()
	srv := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(srv.Close)
	return srv.URL
}

func TestBuild_RoleBundleMatchPassesCheck(t *testing.T) {
	env := buildEnvWithBundle(t, "provider", "provider")
	env["SHN_DISCOVERY_URL"] = unreachableDiscovery(t)
	_, err := build(context.Background(), func(k string) string { return env[k] }, io.Discard, nil)
	// build() then fails at discovery (404) — but NOT with the role error.
	if err == nil || strings.Contains(err.Error(), "registered as") {
		t.Fatalf("matching role must pass the bundle check, got %v", err)
	}
}

func TestBuild_EmptyBundleRoleSkipsCheck(t *testing.T) {
	env := buildEnvWithBundle(t, "", "provider")
	env["SHN_DISCOVERY_URL"] = unreachableDiscovery(t)
	_, err := build(context.Background(), func(k string) string { return env[k] }, io.Discard, nil)
	if err == nil || strings.Contains(err.Error(), "registered as") {
		t.Fatalf("pre-role-stamp bundle must skip the check, got %v", err)
	}
}

// writeTestCert generates a self-signed localhost cert into t.TempDir() and
// returns (certPath, keyPath, pool). Hermetic: no network, no fixture files.
func writeTestCert(t *testing.T) (string, string, *x509.CertPool) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	tmpl := x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "localhost"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(24 * time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames:              []string{"localhost"},
		IPAddresses:           []net.IP{net.ParseIP("127.0.0.1")},
		IsCA:                  true,
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, &tmpl, &tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatalf("create cert: %v", err)
	}
	dir := t.TempDir()
	certPath := filepath.Join(dir, "tls.crt")
	keyPath := filepath.Join(dir, "tls.key")

	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	if err := os.WriteFile(certPath, certPEM, 0o600); err != nil {
		t.Fatalf("write cert: %v", err)
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatalf("marshal key: %v", err)
	}
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
	if err := os.WriteFile(keyPath, keyPEM, 0o600); err != nil {
		t.Fatalf("write key: %v", err)
	}

	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(certPEM) {
		t.Fatal("append cert to pool")
	}
	return certPath, keyPath, pool
}

// TestLoadTLSCert_OffWhenUnset: no config, no cert, no error — TLS is opt-in.
func TestLoadTLSCert_OffWhenUnset(t *testing.T) {
	cert, err := loadTLSCert("", "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cert != nil {
		t.Fatalf("cert = %v, want nil when unconfigured", cert)
	}
}

// TestLoadTLSCert_FailsFastOnBadPath: an unreadable cert is a boot error, not a
// serve-time surprise after the gateway already logged "listening".
func TestLoadTLSCert_FailsFastOnBadPath(t *testing.T) {
	_, err := loadTLSCert(filepath.Join(t.TempDir(), "nope.crt"), filepath.Join(t.TempDir(), "nope.key"))
	if err == nil {
		t.Fatal("want error for missing cert files, got nil")
	}
}

// TestServerFor_PlainWhenNoCert: nil cert => no TLSConfig, unchanged default.
func TestServerFor_PlainWhenNoCert(t *testing.T) {
	s := serverFor("127.0.0.1:0", http.NewServeMux(), nil, nil)
	if s.TLSConfig != nil {
		t.Fatalf("TLSConfig = %v, want nil for a plaintext listener", s.TLSConfig)
	}
}

// TestApp_ChecksEndpoint_TokenGatedAndHealthUnaffected boots the app for real
// (build(), not Run() — no live listener/registrar poller needed) with
// CHECKS_TOKEN set and a fake FHIR SoR, then drives /internal/checks and
// /health over the SAME wrapped handler build() returns (the health.Wrap
// seam checks.Handler is spliced into, app.go build()). Asserts: an
// unauthenticated request is refused; a bearer-authenticated POST runs the
// probes and surfaces a CapabilityStatement result for FHIR_DATA_URL; and
// /health stays healthy even though CONSENT_URL — a well-formed but
// unreachable target, probed as plain "reachable" per checkTargets'
// kind overlay — fails its probe, because checks are never registered as a
// health.Check.
func TestApp_ChecksEndpoint_TokenGatedAndHealthUnaffected(t *testing.T) {
	fhirSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/metadata") {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"resourceType":"CapabilityStatement","fhirVersion":"4.0.1"}`))
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer fhirSrv.Close()

	pub, _, _ := ed25519.GenerateKey(rand.Reader)
	keyBody := fmt.Sprintf(`{"pubkey":%q}`, base64.StdEncoding.EncodeToString(pub))
	keys := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(keyBody))
	}))
	defer keys.Close()
	disc := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{`+acceptingWire+`"endpoints":{},"authzPublicKeyURL":%q,"hubTransportKeyURL":%q}`, keys.URL, keys.URL)
	}))
	defer disc.Close()

	dir := t.TempDir()
	id, err := shnsdk.GenerateIdentity("h-test")
	if err != nil {
		t.Fatal(err)
	}
	if err := shnsdk.WriteBundle(dir, id, "provider", "https://holder.example"); err != nil {
		t.Fatal(err)
	}

	env := map[string]string{
		"ROLE":                      "provider",
		"SHN_SECRETS":               dir,
		"SHN_DISCOVERY_URL":         disc.URL,
		"SHN_FAKE_VALIDATOR":        "1",
		"FHIR_DATA_URL":             fhirSrv.URL,
		"CHECKS_TOKEN":              "t",
		"CONSENT_URL":               "http://127.0.0.1:1",                               // well-formed, unreachable
		"PROVIDER_DTR_POPULATE_URL": "https://127.0.0.1:1/fhir/Questionnaire/$populate", // probed: unreachable, never resolved
	}
	getenv := func(k string) string { return env[k] }

	b, err := build(context.Background(), getenv, io.Discard, nil)
	t.Cleanup(func() {
		if b.gateway != nil {
			_ = b.gateway.Close()
		}
	})
	if err != nil {
		t.Fatalf("build: %v", err)
	}

	srv := httptest.NewServer(b.handler)
	defer srv.Close()

	resp, err := http.Get(srv.URL + "/internal/checks")
	if err != nil {
		t.Fatalf("GET /internal/checks: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated GET status = %d, want 401", resp.StatusCode)
	}

	postReq, err := http.NewRequest(http.MethodPost, srv.URL+"/internal/checks", nil)
	if err != nil {
		t.Fatal(err)
	}
	postReq.Header.Set("Authorization", "Bearer t")
	resp, err = http.DefaultClient.Do(postReq)
	if err != nil {
		t.Fatalf("POST /internal/checks: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("authenticated POST status = %d, want 200", resp.StatusCode)
	}
	var body struct {
		Results []checks.Result `json:"results"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	var sawFHIR, sawConsent bool
	for _, r := range body.Results {
		switch r.ID {
		case "FHIR_DATA_URL":
			sawFHIR = true
			if !r.OK || !strings.Contains(r.Detail, "CapabilityStatement") {
				t.Errorf("FHIR_DATA_URL result = %+v, want OK with a CapabilityStatement detail", r)
			}
		case "CONSENT_URL":
			sawConsent = true
			if r.OK {
				t.Errorf("CONSENT_URL result = %+v, want !OK (unreachable target)", r)
			}
		}
	}
	if !sawFHIR {
		t.Fatalf("no FHIR_DATA_URL result in %+v", body.Results)
	}
	if !sawConsent {
		t.Fatalf("no CONSENT_URL result in %+v", body.Results)
	}

	healthResp, err := http.Get(srv.URL + "/health")
	if err != nil {
		t.Fatalf("GET /health: %v", err)
	}
	defer healthResp.Body.Close()
	if healthResp.StatusCode != http.StatusOK {
		t.Fatalf("/health status = %d, want 200 (healthy) despite the failing CONSENT_URL probe", healthResp.StatusCode)
	}
}

// TestProbeEvidenceReachesResponder (per-line endpoint evidence): the REAL
// app-wiring hook, end to end — build() wires checksRunner.OnResults into
// the native responder's SetEndpointEvidence (gateway/app/app.go, right
// after checksRunner is constructed, since the responder is built earlier at
// the PAYER_DAVINCI_BASE_URL block above it); a genuine POST /internal/checks
// (the SAME live path an operator or the hosted control plane drives) runs the probes for
// real against a fake payer serving davinci-configuration, and the evidence
// must land on the built native responder — read back via
// EndpointEvidenceForTest, never injected through a second, test-only route.
func TestProbeEvidenceReachesResponder(t *testing.T) {
	var payerURL string
	payer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/.well-known/davinci-configuration" {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprintf(w, `{"endpoints":{"davinci_dtr_qpackage_endpoint#2.2":%q}}`,
				payerURL+"/dtr22")
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer payer.Close()
	payerURL = payer.URL

	pub, _, _ := ed25519.GenerateKey(rand.Reader)
	keyBody := fmt.Sprintf(`{"pubkey":%q}`, base64.StdEncoding.EncodeToString(pub))
	keys := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(keyBody))
	}))
	defer keys.Close()
	disc := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{`+acceptingWire+`"endpoints":{},"authzPublicKeyURL":%q,"hubTransportKeyURL":%q}`, keys.URL, keys.URL)
	}))
	defer disc.Close()

	dir := t.TempDir()
	id, err := shnsdk.GenerateIdentity("h-test-payer")
	if err != nil {
		t.Fatal(err)
	}
	if err := shnsdk.WriteBundle(dir, id, "payer", "https://holder.example"); err != nil {
		t.Fatal(err)
	}

	env := map[string]string{
		"ROLE":                         "payer",
		"SHN_SECRETS":                  dir,
		"SHN_DISCOVERY_URL":            disc.URL,
		"SHN_FAKE_VALIDATOR":           "1",
		"FHIR_DATA_URL":                "https://127.0.0.1:1/fhir", // required on every role: the holder's own SoR; unreachable, never resolved
		"PAYER_DAVINCI_BASE_URL":       payer.URL,
		"PAYER_DAVINCI_CRD_SERVICE_ID": "svc", // names the payer's CDS service (the listing is read at boot, best effort)
		"CHECKS_TOKEN":                 "t",
	}
	getenv := func(k string) string { return env[k] }

	b, err := build(context.Background(), getenv, io.Discard, nil)
	t.Cleanup(func() {
		if b.gateway != nil {
			_ = b.gateway.Close()
		}
	})
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	if b.nativeResponder == nil {
		t.Fatal("built.nativeResponder is nil — expected native-forward mode to build one (PAYER_DAVINCI_BASE_URL set)")
	}
	reader, ok := b.nativeResponder.(interface{ EndpointEvidenceForTest() map[string]string })
	if !ok {
		t.Fatalf("nativeResponder %T does not expose EndpointEvidenceForTest", b.nativeResponder)
	}
	if got := reader.EndpointEvidenceForTest(); len(got) != 0 {
		t.Fatalf("evidence before any checks cycle = %v, want empty", got)
	}

	srv := httptest.NewServer(b.handler)
	defer srv.Close()

	postReq, err := http.NewRequest(http.MethodPost, srv.URL+"/internal/checks", nil)
	if err != nil {
		t.Fatal(err)
	}
	postReq.Header.Set("Authorization", "Bearer t")
	resp, err := http.DefaultClient.Do(postReq)
	if err != nil {
		t.Fatalf("POST /internal/checks: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /internal/checks status = %d, want 200", resp.StatusCode)
	}

	want := payerURL + "/dtr22"
	got := reader.EndpointEvidenceForTest()
	if got["pa.dtr@2.2"] != want {
		t.Fatalf("evidence after the checks cycle = %v, want pa.dtr@2.2 -> %q", got, want)
	}
}

// TestFhirTokenFetch_MintsFreshTokenPerInvocation pins the fix for a
// credential-caching defect: the /internal/checks credential-check
// closure must construct a FRESH *smartauth.TokenSource on every invocation,
// never a shared one hoisted outside the closure — a shared TokenSource
// would serve its cached (still-valid) token instead of re-authenticating,
// so a mid-window secret rotation or IdP outage would go unreported for up
// to TTL-RefreshSkew. Calls the closure directly twice in immediate
// succession (nothing at this layer imposes the Runner's 30s cooldown —
// that cooldown is what bounds real-world mint frequency, per
// checks.Runner.Run) and asserts the token endpoint was hit twice: this test
// FAILS if fhirTokenFetch reverts to a shared/hoisted TokenSource (hits
// would be 1, the second call served from cache).
func TestFhirTokenFetch_MintsFreshTokenPerInvocation(t *testing.T) {
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"tok","expires_in":3600}`))
	}))
	defer srv.Close()

	cfg := config{
		FHIRTokenURL:     srv.URL,
		FHIRClientID:     "gw",
		FHIRClientSecret: "s3cret",
		FHIRClientScope:  "system/*.read",
	}
	fetch := fhirTokenFetch(cfg)

	if err := fetch(context.Background()); err != nil {
		t.Fatalf("first fetch: %v", err)
	}
	if err := fetch(context.Background()); err != nil {
		t.Fatalf("second fetch: %v", err)
	}
	if got := atomic.LoadInt32(&hits); got != 2 {
		t.Fatalf("token endpoint hits = %d, want 2 (each invocation must mint fresh, not serve a cached token)", got)
	}
}

// TestPayerDavinciTokenFetch_MintsFreshTokenPerInvocation is
// TestFhirTokenFetch_MintsFreshTokenPerInvocation's PAYER_DAVINCI_*
// counterpart — same fix, same regression shape.
func TestPayerDavinciTokenFetch_MintsFreshTokenPerInvocation(t *testing.T) {
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"tok","expires_in":3600}`))
	}))
	defer srv.Close()

	cfg := config{
		PayerDavinciTokenURL:     srv.URL,
		PayerDavinciClientID:     "gw",
		PayerDavinciClientSecret: "s3cret",
		PayerDavinciScope:        "system/*.read",
	}
	fetch := payerDavinciTokenFetch(cfg)

	if err := fetch(context.Background()); err != nil {
		t.Fatalf("first fetch: %v", err)
	}
	if err := fetch(context.Background()); err != nil {
		t.Fatalf("second fetch: %v", err)
	}
	if got := atomic.LoadInt32(&hits); got != 2 {
		t.Fatalf("token endpoint hits = %d, want 2 (each invocation must mint fresh, not serve a cached token)", got)
	}
}

// TestServerFor_RealTLSHandshake: a real client completes a real handshake
// against the configured cert and gets the handler's response. Loopback only.
func TestServerFor_RealTLSHandshake(t *testing.T) {
	certPath, keyPath, pool := writeTestCert(t)
	cert, err := loadTLSCert(certPath, keyPath)
	if err != nil {
		t.Fatalf("loadTLSCert: %v", err)
	}
	if cert == nil {
		t.Fatal("cert = nil, want a loaded keypair")
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/ping", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("pong"))
	})

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	srv := serverFor(ln.Addr().String(), mux, cert, nil)
	if srv.TLSConfig == nil {
		t.Fatal("TLSConfig = nil, want TLS configured")
	}
	if srv.TLSConfig.MinVersion != tls.VersionTLS12 {
		t.Fatalf("MinVersion = %x, want TLS 1.2 (%x)", srv.TLSConfig.MinVersion, tls.VersionTLS12)
	}
	go func() { _ = srv.ServeTLS(ln, "", "") }()
	t.Cleanup(func() { _ = srv.Close() })

	client := &http.Client{Transport: &http.Transport{
		TLSClientConfig: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12},
	}}
	resp, err := client.Get("https://" + ln.Addr().String() + "/ping")
	if err != nil {
		t.Fatalf("https GET: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
}

// TestCheckTargets_PayerDavinciWellKnown: checkTargets derives the
// PAYER_DAVINCI_WELL_KNOWN companion target from PAYER_DAVINCI_BASE_URL —
// same URL, same DeclaredVersions, KindDavinciConfig — alongside the base
// target itself (KindFHIRMetadata). Neither target's URL is independently
// configured (app.go's one-table invariant).
func TestCheckTargets_PayerDavinciWellKnown(t *testing.T) {
	find := func(targets []checks.Target, id string) (checks.Target, bool) {
		for _, tgt := range targets {
			if tgt.ID == id {
				return tgt, true
			}
		}
		return checks.Target{}, false
	}

	t.Run("base set", func(t *testing.T) {
		cfg := config{
			PayerDavinciBaseURL:          "https://payer.example/fhir",
			PayerDavinciContractVersions: []string{"pa.pas@2.2", "pa.dtr@2.0"},
		}
		targets := checkTargets(cfg)

		base, ok := find(targets, "PAYER_DAVINCI_BASE_URL")
		if !ok {
			t.Fatal("PAYER_DAVINCI_BASE_URL target missing")
		}
		if base.Kind != checks.KindFHIRMetadata {
			t.Fatalf("base Kind = %q, want %q", base.Kind, checks.KindFHIRMetadata)
		}
		if base.URL != cfg.PayerDavinciBaseURL {
			t.Fatalf("base URL = %q, want %q", base.URL, cfg.PayerDavinciBaseURL)
		}
		if strings.Join(base.DeclaredVersions, ",") != strings.Join(cfg.PayerDavinciContractVersions, ",") {
			t.Fatalf("base DeclaredVersions = %v, want %v", base.DeclaredVersions, cfg.PayerDavinciContractVersions)
		}

		wellKnown, ok := find(targets, "PAYER_DAVINCI_WELL_KNOWN")
		if !ok {
			t.Fatal("PAYER_DAVINCI_WELL_KNOWN target missing")
		}
		if wellKnown.Kind != checks.KindDavinciConfig {
			t.Fatalf("well-known Kind = %q, want %q", wellKnown.Kind, checks.KindDavinciConfig)
		}
		if wellKnown.URL != cfg.PayerDavinciBaseURL {
			t.Fatalf("well-known URL = %q, want %q (same base URL)", wellKnown.URL, cfg.PayerDavinciBaseURL)
		}
		if strings.Join(wellKnown.DeclaredVersions, ",") != strings.Join(cfg.PayerDavinciContractVersions, ",") {
			t.Fatalf("well-known DeclaredVersions = %v, want %v", wellKnown.DeclaredVersions, cfg.PayerDavinciContractVersions)
		}
	})

	t.Run("base unset", func(t *testing.T) {
		targets := checkTargets(config{})
		if _, ok := find(targets, "PAYER_DAVINCI_BASE_URL"); ok {
			t.Fatal("PAYER_DAVINCI_BASE_URL target present with no base URL configured")
		}
		if _, ok := find(targets, "PAYER_DAVINCI_WELL_KNOWN"); ok {
			t.Fatal("PAYER_DAVINCI_WELL_KNOWN target present with no base URL configured")
		}
	})
}

// ---- Shared-state (multi-replica) wiring ----

// TestLoadConfig_ExchangeTTL: EXCHANGE_TTL defaults to 168h, accepts any positive
// Go duration, and is a hard boot error (naming the variable) when it is zero,
// negative or unparsable — a silently-zero TTL would expire every exchange record
// the moment it was written.
func TestLoadConfig_ExchangeTTL(t *testing.T) {
	cases := []struct {
		raw     string
		want    time.Duration
		wantErr bool
	}{
		{"", 168 * time.Hour, false},
		{"24h", 24 * time.Hour, false},
		{"0", 0, true},
		{"-1h", 0, true},
		{"seven days", 0, true},
	}
	for _, c := range cases {
		e := baseProviderEnv()
		// The ingress block is unrelated to EXCHANGE_TTL and its all-or-nothing
		// validation would error first on baseProviderEnv's bare opt-in.
		delete(e, "PROVIDER_DAVINCI_INGRESS")
		e["EXCHANGE_TTL"] = c.raw
		cfg, err := loadConfig(func(k string) string { return e[k] })
		if c.wantErr {
			if err == nil || !strings.Contains(err.Error(), "EXCHANGE_TTL") {
				t.Errorf("EXCHANGE_TTL=%q: want an error naming the variable, got %v", c.raw, err)
			}
			continue
		}
		if err != nil {
			t.Errorf("EXCHANGE_TTL=%q: %v", c.raw, err)
			continue
		}
		if cfg.ExchangeTTL != c.want {
			t.Errorf("EXCHANGE_TTL=%q: got %v want %v", c.raw, cfg.ExchangeTTL, c.want)
		}
	}
}

// TestLoadConfig_StoreMaxConns: SHN_STORE_MAX_CONNS defaults to 8, accepts any
// positive integer up to math.MaxInt32, and is a hard boot error (naming the variable)
// when it is zero, negative, unparsable or past that bound. The default is explicit for a reason: pgx's own default is
// max(4, NumCPU), which on a 0.25-vCPU task floors at 4 connections for four
// consumers — and AppendLeg pins one for the length of its transaction, so modest
// ingress concurrency queues replay checks behind it until the store context expires.
// 8 rather than more: every gateway sharing one database multiplies this number, and
// the fleet's burst ceiling has to stay under the instance's own connection limit.
func TestLoadConfig_StoreMaxConns(t *testing.T) {
	cases := []struct {
		raw     string
		want    int32
		wantErr bool
	}{
		{"", 8, false},
		{"4", 4, false},
		{"64", 64, false},
		{"0", 0, true},
		{"-2", 0, true},
		{"lots", 0, true},
		{"8.5", 0, true},
		// The pool field is an int32. A value past its range must be a boot error
		// naming the variable, never a silent wrap: 2147483648 truncates to -2147483648,
		// which pgxpool rejects at connect time with an error that says nothing about
		// this variable — and 2147483649 would wrap to 1, a one-connection pool that
		// looks like it booted fine.
		{"2147483648", 0, true},
		{"2147483647", 2147483647, false},
	}
	for _, c := range cases {
		e := baseProviderEnv()
		delete(e, "PROVIDER_DAVINCI_INGRESS") // unrelated all-or-nothing block; it would error first
		e["SHN_STORE_MAX_CONNS"] = c.raw
		cfg, err := loadConfig(func(k string) string { return e[k] })
		if c.wantErr {
			if err == nil || !strings.Contains(err.Error(), "SHN_STORE_MAX_CONNS") {
				t.Errorf("SHN_STORE_MAX_CONNS=%q: want an error naming the variable, got %v", c.raw, err)
			}
			continue
		}
		if err != nil {
			t.Errorf("SHN_STORE_MAX_CONNS=%q: %v", c.raw, err)
			continue
		}
		if cfg.StoreMaxConns != c.want {
			t.Errorf("SHN_STORE_MAX_CONNS=%q: got %d want %d", c.raw, cfg.StoreMaxConns, c.want)
		}
	}
}

// TestBuild_NoDSN_StatesInProcessStateAndNoRefresh: without a DSN, build starts no
// refresh loop (there is nothing shared to refresh) and states the single-instance
// posture on the boot log, so an operator who scales to two replicas can see why
// the second one hands out bearers the first will not accept.
func TestBuild_NoDSN_StatesInProcessStateAndNoRefresh(t *testing.T) {
	dir := t.TempDir()
	id, err := shnsdk.GenerateIdentity("h-test")
	if err != nil {
		t.Fatal(err)
	}
	if err := shnsdk.WriteBundle(dir, id, "provider", "https://holder.example"); err != nil {
		t.Fatal(err)
	}
	pub, _, _ := ed25519.GenerateKey(rand.Reader)
	keyBody := fmt.Sprintf(`{"pubkey":%q}`, base64.StdEncoding.EncodeToString(pub))
	keys := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(keyBody)) }))
	defer keys.Close()
	disc := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{`+acceptingWire+`"endpoints":{},"authzPublicKeyURL":%q,"hubTransportKeyURL":%q}`, keys.URL, keys.URL)
	}))
	defer disc.Close()
	env := map[string]string{
		"ROLE": "provider", "SHN_SECRETS": dir, "SHN_DISCOVERY_URL": disc.URL, "SHN_FAKE_VALIDATOR": "1",
		"FHIR_DATA_URL":             "https://fhir.test",
		"PROVIDER_DTR_POPULATE_URL": "https://populate.test/fhir/Questionnaire/$populate",
	}
	// Swaps the process-global logger: relies on gateway/app having no t.Parallel()
	// test (true today) — a parallel test in this package would race this buffer.
	var logBuf bytes.Buffer
	log.SetOutput(&logBuf)
	defer log.SetOutput(os.Stderr)
	b, err := build(context.Background(), func(k string) string { return env[k] }, io.Discard, nil)
	t.Cleanup(func() {
		if b.gateway != nil {
			_ = b.gateway.Close()
		}
	})
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	if b.keyRefresh != nil {
		t.Fatal("no DSN: keyRefresh must be nil (nothing to refresh)")
	}
	if !strings.Contains(logBuf.String(), "gateway: shared state: in-process (ephemeral ingress key; single-instance only") {
		t.Fatalf("boot line missing the in-process posture:\n%s", logBuf.String())
	}
}

// TestStorePoolConfig_SizingAndConnectBound: the shared-state pool's posture, asserted on
// the parsed config (ParseConfig opens nothing, so this needs no database). The connect
// bound is the load-bearing half: each store call bounds its QUERY with storeTimeout, but
// an acquire that has to open a connection first waits for pgx's default — which is the
// operating system's TCP timeout — so a database that accepts packets and never completes
// a handshake blows every request-path budget the seams believe they have. MinConns never
// exceeds MaxConns: an operator who pins the pool to one connection gets one.
func TestStorePoolConfig_SizingAndConnectBound(t *testing.T) {
	const dsn = "postgres://u:p@db.example:5432/shn_gateway?sslmode=disable"
	cfg, err := storePoolConfig(dsn, defaultStoreMaxConns)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.MaxConns != defaultStoreMaxConns {
		t.Errorf("MaxConns = %d, want %d", cfg.MaxConns, defaultStoreMaxConns)
	}
	if cfg.MinConns != storeMinConns {
		t.Errorf("MinConns = %d, want %d", cfg.MinConns, storeMinConns)
	}
	if cfg.ConnConfig.ConnectTimeout != storeConnectTimeout {
		t.Errorf("ConnConfig.ConnectTimeout = %v, want %v — an unbounded connect outlives every store call's own timeout", cfg.ConnConfig.ConnectTimeout, storeConnectTimeout)
	}
	one, err := storePoolConfig(dsn, 1)
	if err != nil {
		t.Fatal(err)
	}
	if one.MaxConns != 1 || one.MinConns != 1 {
		t.Errorf("MaxConns/MinConns at a pinned pool of 1 = %d/%d, want 1/1", one.MaxConns, one.MinConns)
	}
	// A DSN the pool cannot parse is a boot error naming the variable, not a silent default.
	if _, err := storePoolConfig("://not a dsn", defaultStoreMaxConns); err == nil || !strings.Contains(err.Error(), "SHN_STORE_DATABASE_URL") {
		t.Errorf("unparsable DSN error = %v, want one naming SHN_STORE_DATABASE_URL", err)
	}
}

// TestLoadConfig_PayerDavinciPerOperationBases: the per-operation
// DTR/PAS bases are OVERRIDES of PAYER_DAVINCI_BASE_URL — parsed when set,
// empty by default (the responder falls back to the shared base), and a boot
// error when either is set without the shared base they fall back to. A
// malformed value fails the same well-formedness loop every URL field rides.
func TestLoadConfig_PayerDavinciPerOperationBases(t *testing.T) {
	base := map[string]string{
		"ROLE": "payer", "SHN_SECRETS": "/x", "SHN_DISCOVERY_URL": "https://d",
		"PAYER_DAVINCI_BASE_URL": "https://payer.example/pas",
	}
	load := func(extra map[string]string) (config, error) {
		env := map[string]string{}
		for k, v := range base {
			env[k] = v
		}
		for k, v := range extra {
			env[k] = v
		}
		return loadConfig(func(k string) string { return env[k] })
	}

	cfg, err := load(map[string]string{
		"PAYER_DAVINCI_DTR_BASE_URL": "https://payer.example/dtr",
		"PAYER_DAVINCI_PAS_BASE_URL": "https://payer.example/pas/v2",
	})
	if err != nil {
		t.Fatalf("both set: %v", err)
	}
	if cfg.PayerDavinciDTRBaseURL != "https://payer.example/dtr" || cfg.PayerDavinciPASBaseURL != "https://payer.example/pas/v2" {
		t.Fatalf("parsed = %q / %q", cfg.PayerDavinciDTRBaseURL, cfg.PayerDavinciPASBaseURL)
	}

	cfg, err = load(nil)
	if err != nil {
		t.Fatalf("neither set: %v", err)
	}
	if cfg.PayerDavinciDTRBaseURL != "" || cfg.PayerDavinciPASBaseURL != "" {
		t.Fatalf("unset bases must stay empty (the responder owns the fallback), got %q / %q", cfg.PayerDavinciDTRBaseURL, cfg.PayerDavinciPASBaseURL)
	}

	for _, key := range []string{"PAYER_DAVINCI_DTR_BASE_URL", "PAYER_DAVINCI_PAS_BASE_URL"} {
		env := map[string]string{
			"ROLE": "provider", "SHN_SECRETS": "/x", "SHN_DISCOVERY_URL": "https://d",
			key: "https://payer.example/split",
		}
		if _, err := loadConfig(func(k string) string { return env[k] }); err == nil || !strings.Contains(err.Error(), key+" set requires PAYER_DAVINCI_BASE_URL") {
			t.Fatalf("%s without the shared base: want base-required boot error, got %v", key, err)
		}
		if _, err := load(map[string]string{key: "not a url"}); err == nil || !strings.Contains(err.Error(), key) {
			t.Fatalf("%s malformed: want well-formedness boot error naming it, got %v", key, err)
		}
	}
}

// TestCheckTargets_PayerDavinciPerOperationBases: a configured
// per-operation base is probed as a plain reachability target (the one-table
// rule: it rides optionalURLs, so it is boot-validated AND probed), and an
// unset one is not a target at all. The well-known probe stays derived from
// the shared base only.
func TestCheckTargets_PayerDavinciPerOperationBases(t *testing.T) {
	find := func(targets []checks.Target, id string) (checks.Target, bool) {
		for _, tgt := range targets {
			if tgt.ID == id {
				return tgt, true
			}
		}
		return checks.Target{}, false
	}
	cfg := config{
		PayerDavinciBaseURL:    "https://payer.example/pas",
		PayerDavinciDTRBaseURL: "https://payer.example/dtr",
	}
	targets := checkTargets(cfg)
	dtr, ok := find(targets, "PAYER_DAVINCI_DTR_BASE_URL")
	if !ok {
		t.Fatal("PAYER_DAVINCI_DTR_BASE_URL target missing")
	}
	if dtr.Kind != checks.KindReachable || dtr.URL != cfg.PayerDavinciDTRBaseURL {
		t.Fatalf("DTR base target = %+v, want reachable probe of %s", dtr, cfg.PayerDavinciDTRBaseURL)
	}
	if _, ok := find(targets, "PAYER_DAVINCI_PAS_BASE_URL"); ok {
		t.Fatal("PAYER_DAVINCI_PAS_BASE_URL target present while unset")
	}
	wellKnown, ok := find(targets, "PAYER_DAVINCI_WELL_KNOWN")
	if !ok || wellKnown.URL != cfg.PayerDavinciBaseURL {
		t.Fatalf("well-known target = %+v, want derived from the shared base only", wellKnown)
	}
}

// PAYER_DAVINCI_BACKEND_HEADERS: fixed request headers for a partner system
// that routes on one. Parsed at boot into the headers every partner request
// carries; anything that is not a well-formed, non-reserved HTTP field
// refuses the boot rather than sending a malformed or overriding header.
func TestLoadConfig_PayerDavinciBackendHeaders(t *testing.T) {
	baseEnv := map[string]string{
		"ROLE": "payer", "SHN_SECRETS": "/x", "SHN_DISCOVERY_URL": "https://d",
		"PAYER_DAVINCI_BASE_URL": "https://payer.example",
	}
	load := func(extra map[string]string) (config, error) {
		env := map[string]string{}
		for k, v := range baseEnv {
			env[k] = v
		}
		for k, v := range extra {
			env[k] = v
		}
		return loadConfig(func(k string) string { return env[k] })
	}

	t.Run("unset: no headers", func(t *testing.T) {
		cfg, err := load(nil)
		if err != nil {
			t.Fatal(err)
		}
		if len(cfg.PayerDavinciBackendHeaders) != 0 {
			t.Errorf("headers = %v, want none", cfg.PayerDavinciBackendHeaders)
		}
	})

	t.Run("two fields, whitespace tolerated, names canonical", func(t *testing.T) {
		cfg, err := load(map[string]string{"PAYER_DAVINCI_BACKEND_HEADERS": " x-route-key : plan-7 ,X-Tenant:t-1 "})
		if err != nil {
			t.Fatal(err)
		}
		if got := cfg.PayerDavinciBackendHeaders.Get("X-Route-Key"); got != "plan-7" {
			t.Errorf("X-Route-Key = %q", got)
		}
		if got := cfg.PayerDavinciBackendHeaders.Get("X-Tenant"); got != "t-1" {
			t.Errorf("X-Tenant = %q", got)
		}
		if n := len(cfg.PayerDavinciBackendHeaders); n != 2 {
			t.Errorf("%d headers, want 2: %v", n, cfg.PayerDavinciBackendHeaders)
		}
	})

	t.Run("requires the partner base", func(t *testing.T) {
		env := map[string]string{"ROLE": "payer", "SHN_SECRETS": "/x", "SHN_DISCOVERY_URL": "https://d", "PAYER_DAVINCI_BACKEND_HEADERS": "X-Route-Key: plan-7"}
		_, err := loadConfig(func(k string) string { return env[k] })
		if err == nil || !strings.Contains(err.Error(), "PAYER_DAVINCI_BACKEND_HEADERS") || !strings.Contains(err.Error(), "PAYER_DAVINCI_BASE_URL") {
			t.Fatalf("want a requires-base error naming both, got %v", err)
		}
	})

	for _, row := range []struct{ name, value, want string }{
		{"no colon", "X-Route-Key plan-7", "name: value"},
		{"empty name", ": plan-7", "empty header name"},
		{"empty value", "X-Route-Key:", "empty header value"},
		{"space in name", "X Route: plan-7", "not a valid HTTP field name"},
		{"non-ascii name", "X-Ä: a", "not a valid HTTP field name"},
		{"CR LF in value", "X-Route-Key: plan-7\r\nInjected: 1", "not a valid HTTP field value"},
		{"authorization reserved", "Authorization: Bearer x", "reserved"},
		{"content-type reserved", "content-type: text/plain", "reserved"},
		{"accept reserved", "Accept: */*", "reserved"},
		{"host reserved", "Host: other.example", "reserved"},
		{"correlation id reserved", "x-correlation-id: fixed", "reserved"},
		{"hop-by-hop connection", "Connection: close", "reserved"},
		{"hop-by-hop transfer-encoding", "Transfer-Encoding: chunked", "reserved"},
		{"hop-by-hop upgrade", "Upgrade: h2c", "reserved"},
		{"duplicate name", "X-Route-Key: a, x-route-key: b", "repeated"},
		{"set but empty", " , ", "names no header"},
	} {
		t.Run("refused: "+row.name, func(t *testing.T) {
			_, err := load(map[string]string{"PAYER_DAVINCI_BACKEND_HEADERS": row.value})
			if err == nil || !strings.Contains(err.Error(), "PAYER_DAVINCI_BACKEND_HEADERS") || !strings.Contains(err.Error(), row.want) {
				t.Fatalf("want a boot error naming PAYER_DAVINCI_BACKEND_HEADERS and %q, got %v", row.want, err)
			}
		})
	}
	// A header the gateway sets itself that the boot does not refuse is
	// dropped, never sent, and named in a boot warning, in any case and
	// beside a routing header that is kept.
	for _, row := range []struct{ name, value, canon string }{
		{"the requester statement", "X-SHN-Requester: provider-x", "X-Shn-Requester"},
		{"the requester statement, any case", `x-shn-requester: provider-x; identifiers="http://hl7.org/fhir/sid/us-npi|1234567893"`, "X-Shn-Requester"},
		{"the edit disclosure", "X-SHN-Edited: E-11", "X-Shn-Edited"},
		{"a subscriber's if-match", `If-Match: W/"1"`, "If-Match"},
		{"a subscriber's prefer", "Prefer: return=minimal", "Prefer"},
	} {
		t.Run("dropped with a warning: "+row.name, func(t *testing.T) {
			cfg, err := load(map[string]string{"PAYER_DAVINCI_BACKEND_HEADERS": "X-Route-Key: plan-7, " + row.value})
			if err != nil {
				t.Fatalf("want the boot to go on, got %v", err)
			}
			if _, kept := cfg.PayerDavinciBackendHeaders[row.canon]; kept || cfg.PayerDavinciBackendHeaders.Get("X-Route-Key") != "plan-7" {
				t.Fatalf("headers %v, want X-Route-Key alone", cfg.PayerDavinciBackendHeaders)
			}
			lines := backendHeaderDroppedLines(cfg)
			if len(lines) != 1 || !strings.Contains(lines[0], "WARNING PAYER_DAVINCI_BACKEND_HEADERS names "+row.canon) || !strings.Contains(lines[0], "dropped") {
				t.Fatalf("boot warnings %q, want one naming %s dropped", lines, row.canon)
			}
		})
	}
	t.Run("dropped with a warning: only headers the gateway sets", func(t *testing.T) {
		cfg, err := load(map[string]string{"PAYER_DAVINCI_BACKEND_HEADERS": "X-SHN-Requester: a, Prefer: b"})
		if err != nil {
			t.Fatalf("want the boot to go on, got %v", err)
		}
		if len(cfg.PayerDavinciBackendHeaders) != 0 || len(backendHeaderDroppedLines(cfg)) != 2 {
			t.Fatalf("headers %v and warnings %q, want none kept and two warnings", cfg.PayerDavinciBackendHeaders, backendHeaderDroppedLines(cfg))
		}
	})
	t.Run("dropped and repeated", func(t *testing.T) {
		if _, err := load(map[string]string{"PAYER_DAVINCI_BACKEND_HEADERS": "Prefer: a, prefer: b"}); err == nil || !strings.Contains(err.Error(), "repeated") {
			t.Fatalf("want a boot error naming Prefer repeated, got %v", err)
		}
	})
	// Every header the gateway sets on a request to the partner's system
	// (engine.BackendRequestHeaders), a name added to that list included,
	// either refuses the boot or is dropped with a warning: never kept.
	for _, name := range engine.BackendRequestHeaders() {
		t.Run("never kept: the gateway's own "+name, func(t *testing.T) {
			cfg, err := load(map[string]string{"PAYER_DAVINCI_BACKEND_HEADERS": name + ": configured"})
			if err != nil {
				if !strings.Contains(err.Error(), name+" is reserved") {
					t.Fatalf("want a boot error naming %s reserved, or the boot to go on, got %v", name, err)
				}
				return
			}
			if _, kept := cfg.PayerDavinciBackendHeaders[name]; kept || !slices.Contains(cfg.PayerDavinciBackendHeadersDropped, name) {
				t.Fatalf("headers %v, dropped %v: want %s dropped", cfg.PayerDavinciBackendHeaders, cfg.PayerDavinciBackendHeadersDropped, name)
			}
		})
	}
}

// The partner's fixed headers ride on every probe of the partner's bases and on
// the derived well-known probe, and on nothing else: not the token endpoint, not
// any target outside native-forward mode. Dropping the wiring, or attaching the
// headers to the token target too, fails this row.
func TestCheckTargets_PayerDavinciBackendHeaders(t *testing.T) {
	hdr := http.Header{"X-Route-Key": {"plan-7"}}
	cfg := config{
		FHIRDataURL:                "https://sor.example/fhir",
		FHIRTokenURL:               "https://sor.example/token",
		HubURL:                     "https://hub.example",
		PayerDavinciBaseURL:        "https://payer.example",
		PayerDavinciDTRBaseURL:     "https://payer.example/dtr",
		PayerDavinciPASBaseURL:     "https://payer.example/pas",
		PayerDavinciTokenURL:       "https://payer.example/token",
		PayerDavinciClientID:       "c1",
		PayerDavinciClientSecret:   "s1",
		PayerDavinciBackendHeaders: hdr,
		// This gateway's own ingress base shares the name prefix and is no
		// partner base.
		PayerDavinciIngressBaseURL: "https://payer-gw.example/fhir",
	}
	withHeaders := map[string]bool{
		"PAYER_DAVINCI_BASE_URL": true, "PAYER_DAVINCI_DTR_BASE_URL": true,
		"PAYER_DAVINCI_PAS_BASE_URL": true, "PAYER_DAVINCI_WELL_KNOWN": true,
	}
	seen := map[string]bool{}
	for _, tgt := range checkTargets(cfg) {
		seen[tgt.ID] = true
		if withHeaders[tgt.ID] {
			if got := tgt.Headers.Get("X-Route-Key"); got != "plan-7" {
				t.Errorf("%s: X-Route-Key = %q, want plan-7", tgt.ID, got)
			}
			continue
		}
		if tgt.Headers != nil {
			t.Errorf("%s carries the partner headers %v; only the partner's bases may", tgt.ID, tgt.Headers)
		}
	}
	for id := range withHeaders {
		if !seen[id] {
			t.Errorf("target %s missing", id)
		}
	}
	for _, id := range []string{"PAYER_DAVINCI_TOKEN_URL", "PAYER_DAVINCI_INGRESS_BASE_URL", "FHIR_DATA_URL", "FHIR_TOKEN_URL", "HUB_URL"} {
		if !seen[id] {
			t.Errorf("control target %s missing", id)
		}
	}
}

// TestLoadConfig_PayerEligibilityURL: a payer declares its own eligibility
// endpoint as an absolute http(s) URL on a payer gateway that forwards to its
// payer's system; anything else refuses to boot. Unset is the default: the
// gateway answers eligibility from the payer's records.
func TestLoadConfig_PayerEligibilityURL(t *testing.T) {
	base := func(extra map[string]string) map[string]string {
		env := map[string]string{
			"ROLE": "payer", "SHN_SECRETS": "/x", "SHN_DISCOVERY_URL": "https://d",
			"PAYER_DAVINCI_BASE_URL": "https://payer.example",
		}
		for k, v := range extra {
			env[k] = v
		}
		return env
	}
	for _, tc := range []struct {
		name    string
		env     map[string]string
		want    string
		wantErr string
	}{
		{name: "unset answers from the records", env: base(nil)},
		{name: "declared", env: base(map[string]string{"PAYER_ELIGIBILITY_URL": "https://payer.example/fhir/CoverageEligibilityRequest/$submit"}),
			want: "https://payer.example/fhir/CoverageEligibilityRequest/$submit"},
		{name: "relative refuses", env: base(map[string]string{"PAYER_ELIGIBILITY_URL": "/CoverageEligibilityRequest"}), wantErr: "absolute http(s) URL"},
		{name: "other scheme refuses", env: base(map[string]string{"PAYER_ELIGIBILITY_URL": "ftp://payer.example/elig"}), wantErr: "absolute http(s) URL"},
		{name: "without the payer's base refuses", env: func() map[string]string {
			e := base(map[string]string{"PAYER_ELIGIBILITY_URL": "https://payer.example/elig"})
			delete(e, "PAYER_DAVINCI_BASE_URL")
			return e
		}(), wantErr: "requires PAYER_DAVINCI_BASE_URL"},
		{name: "a provider gateway refuses", env: map[string]string{
			"ROLE": "provider", "SHN_SECRETS": "/x", "SHN_DISCOVERY_URL": "https://d",
			"PROVIDER_DTR_POPULATE_URL": "https://populate.test/fhir/Questionnaire/$populate",
			"PAYER_ELIGIBILITY_URL":     "https://payer.example/elig",
		}, wantErr: "payer gateway setting"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg, err := loadConfig(func(k string) string { return tc.env[k] })
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("err = %v, want %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("load: %v", err)
			}
			if cfg.PayerEligibilityURL != tc.want {
				t.Fatalf("PayerEligibilityURL = %q, want %q", cfg.PayerEligibilityURL, tc.want)
			}
		})
	}
}

// TestBuildWiresEligibilityURLToNativeResponder proves build() gives the
// native responder the payer's declared eligibility endpoint and states the
// posture on the boot line in both states. Deleting the WithEligibilityURL
// append in build() leaves the declared row red.
func TestBuildWiresEligibilityURLToNativeResponder(t *testing.T) {
	payer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer payer.Close()
	pub, _, _ := ed25519.GenerateKey(rand.Reader)
	keyBody := fmt.Sprintf(`{"pubkey":%q}`, base64.StdEncoding.EncodeToString(pub))
	keys := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(keyBody))
	}))
	defer keys.Close()
	disc := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{`+acceptingWire+`"endpoints":{},"authzPublicKeyURL":%q,"hubTransportKeyURL":%q}`, keys.URL, keys.URL)
	}))
	defer disc.Close()
	for _, tc := range []struct {
		name, url, wantLog string
	}{
		{"unset", "", "PAYER_ELIGIBILITY_URL unset"},
		{"declared", payer.URL + "/fhir/CoverageEligibilityRequest/$submit", "PAYER_ELIGIBILITY_URL set"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			id, err := shnsdk.GenerateIdentity("h-test-payer-eligibility-" + tc.name)
			if err != nil {
				t.Fatal(err)
			}
			if err := shnsdk.WriteBundle(dir, id, "payer", "https://holder.example"); err != nil {
				t.Fatal(err)
			}
			env := map[string]string{
				"ROLE": "payer", "SHN_SECRETS": dir, "SHN_DISCOVERY_URL": disc.URL, "SHN_FAKE_VALIDATOR": "1",
				"FHIR_DATA_URL": "https://sor.example/fhir", "PAYER_DAVINCI_BASE_URL": payer.URL,
				"PAYER_DAVINCI_CRD_SERVICE_ID": "svc", "PAYER_ELIGIBILITY_URL": tc.url,
			}
			var out bytes.Buffer
			b, err := build(context.Background(), func(k string) string { return env[k] }, &out, nil)
			if err != nil {
				t.Fatalf("build: %v", err)
			}
			t.Cleanup(func() {
				if b.gateway != nil {
					_ = b.gateway.Close()
				}
			})
			reader, ok := b.nativeResponder.(interface{ EligibilityURLForTest() string })
			if !ok {
				t.Fatalf("nativeResponder %T does not expose EligibilityURLForTest", b.nativeResponder)
			}
			if got := reader.EligibilityURLForTest(); got != tc.url {
				t.Fatalf("native responder's eligibility URL = %q, want %q", got, tc.url)
			}
			// REQUIRE_SHARED_LINE is unset here: the forward carries a partner
			// that shares no line (TestBuildWiresSharedLineOptInToNativeResponder).
			if lined, ok := b.nativeResponder.(interface{ RequireSharedLineForTest() bool }); !ok || lined.RequireSharedLineForTest() {
				t.Fatalf("native responder requires a shared line by default (%T, %v)", b.nativeResponder, ok)
			}
			if !strings.Contains(out.String(), tc.wantLog) {
				t.Fatalf("boot output missing %q: %s", tc.wantLog, out.String())
			}
		})
	}
}

// PAYER_DAVINCI_BACKEND_CORRELATION: the leg's id goes to the payer's own
// system as X-Correlation-Id unless the payer turns it off; any other value,
// or off without the system it addresses, refuses the boot, and naming
// X-Correlation-Id as a fixed header is refused whatever this is set to.
func TestLoadConfig_PayerDavinciBackendCorrelation(t *testing.T) {
	load := func(extra map[string]string) (config, error) {
		env := map[string]string{"ROLE": "payer", "SHN_SECRETS": "/x", "SHN_DISCOVERY_URL": "https://d", "PAYER_DAVINCI_BASE_URL": "https://payer.example"}
		for k, v := range extra {
			env[k] = v
		}
		return loadConfig(func(k string) string { return env[k] })
	}
	for value, off := range map[string]bool{"": false, "on": false, "off": true} {
		cfg, err := load(map[string]string{"PAYER_DAVINCI_BACKEND_CORRELATION": value})
		if err != nil || cfg.PayerDavinciBackendCorrelationOff != off {
			t.Errorf("%q: off=%v err=%v, want off=%v", value, cfg.PayerDavinciBackendCorrelationOff, err, off)
		}
	}
	for name, extra := range map[string]map[string]string{
		"not on or off":             {"PAYER_DAVINCI_BACKEND_CORRELATION": "false"},
		"off without the base URL":  {"PAYER_DAVINCI_BACKEND_CORRELATION": "off", "PAYER_DAVINCI_BASE_URL": ""},
		"a configured id, with off": {"PAYER_DAVINCI_BACKEND_CORRELATION": "off", "PAYER_DAVINCI_BACKEND_HEADERS": "X-Correlation-Id: fixed"},
	} {
		if _, err := load(extra); err == nil {
			t.Errorf("%s: booted", name)
		}
	}
}

// PAYER_DAVINCI_BACKEND_TIMEOUT is a duration under the requester's leg budget
// by enough to carry this gateway's answer back; unset, the default leaves
// five seconds of it.
func TestLoadConfig_PayerDavinciBackendTimeout(t *testing.T) {
	load := func(extra map[string]string) (config, error) {
		env := map[string]string{"ROLE": "payer", "SHN_SECRETS": "/x", "SHN_DISCOVERY_URL": "https://d", "PAYER_DAVINCI_BASE_URL": "https://payer.example"}
		for k, v := range extra {
			env[k] = v
		}
		return loadConfig(func(k string) string { return env[k] })
	}
	if requesterLegBudget != 30*time.Second || defaultPayerBackendTimeout != 25*time.Second || maxPayerBackendTimeout != 28*time.Second {
		t.Fatalf("budget %s, default %s, max %s: the docs name 30s, 25s and 28s", requesterLegBudget, defaultPayerBackendTimeout, maxPayerBackendTimeout)
	}
	for value, want := range map[string]time.Duration{"": 25 * time.Second, "10s": 10 * time.Second, "1s": time.Second, "28s": 28 * time.Second, "1m0s": 0} {
		cfg, err := load(map[string]string{"PAYER_DAVINCI_BACKEND_TIMEOUT": value})
		if want == 0 {
			if err == nil {
				t.Errorf("%q: booted with %s", value, cfg.PayerDavinciBackendTimeout)
			}
			continue
		}
		if err != nil || cfg.PayerDavinciBackendTimeout != want {
			t.Errorf("%q: %s err=%v, want %s", value, cfg.PayerDavinciBackendTimeout, err, want)
		}
	}
	for name, extra := range map[string]map[string]string{
		"not a duration":         {"PAYER_DAVINCI_BACKEND_TIMEOUT": "25"},
		"zero":                   {"PAYER_DAVINCI_BACKEND_TIMEOUT": "0s"},
		"under a second":         {"PAYER_DAVINCI_BACKEND_TIMEOUT": "500ms"},
		"no headroom":            {"PAYER_DAVINCI_BACKEND_TIMEOUT": "29s"},
		"the whole budget":       {"PAYER_DAVINCI_BACKEND_TIMEOUT": "30s"},
		"negative":               {"PAYER_DAVINCI_BACKEND_TIMEOUT": "-5s"},
		"set without a base URL": {"PAYER_DAVINCI_BACKEND_TIMEOUT": "10s", "PAYER_DAVINCI_BASE_URL": ""},
	} {
		if _, err := load(extra); err == nil {
			t.Errorf("%s: booted", name)
		}
	}
}

// TestPayer_ServesNoPatientAccessRoutes proves, on the handler build() serves a
// payer gateway, that the removed Patient Access API answers nowhere: GET
// /metadata and GET /ExplanationOfBenefit[/{id}] reach no handler (the mux's
// 404, no CapabilityStatement or Bundle), while GET /health still answers. A
// leftover PATIENT_ACCESS_API setting changes nothing but one boot warning.
func TestPayer_ServesNoPatientAccessRoutes(t *testing.T) {
	payer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer payer.Close()
	pub, _, _ := ed25519.GenerateKey(rand.Reader)
	keyBody := fmt.Sprintf(`{"pubkey":%q}`, base64.StdEncoding.EncodeToString(pub))
	keys := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(keyBody))
	}))
	defer keys.Close()
	disc := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{`+acceptingWire+`"endpoints":{},"authzPublicKeyURL":%q,"hubTransportKeyURL":%q}`, keys.URL, keys.URL)
	}))
	defer disc.Close()
	for _, leftover := range []string{"", "on", "off"} {
		t.Run("PATIENT_ACCESS_API="+leftover, func(t *testing.T) {
			dir := t.TempDir()
			id, err := shnsdk.GenerateIdentity("h-test-payer-no-patient-access")
			if err != nil {
				t.Fatal(err)
			}
			if err := shnsdk.WriteBundle(dir, id, "payer", "https://holder.example"); err != nil {
				t.Fatal(err)
			}
			env := map[string]string{
				"ROLE": "payer", "SHN_SECRETS": dir, "SHN_DISCOVERY_URL": disc.URL, "SHN_FAKE_VALIDATOR": "1",
				"FHIR_DATA_URL": "https://sor.example/fhir", "PAYER_DAVINCI_BASE_URL": payer.URL,
				"PAYER_DAVINCI_CRD_SERVICE_ID": "svc", "PATIENT_ACCESS_API": leftover,
			}
			var boot bytes.Buffer
			previous := log.Writer()
			log.SetOutput(&boot)
			defer log.SetOutput(previous)
			b, err := build(context.Background(), func(k string) string { return env[k] }, io.Discard, nil)
			log.SetOutput(previous)
			if err != nil {
				t.Fatalf("build: %v", err)
			}
			want := 0
			if leftover != "" {
				want = 1
			}
			if got := strings.Count(boot.String(), patientAccessLeftoverLine); got != want {
				t.Errorf("boot log carries the leftover-setting warning %d times, want %d:\n%s", got, want, boot.String())
			}
			t.Cleanup(func() {
				if b.gateway != nil {
					_ = b.gateway.Close()
				}
			})
			get := func(path string) *httptest.ResponseRecorder {
				rec := httptest.NewRecorder()
				b.handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
				return rec
			}
			health := get("/health")
			var payload struct {
				Status string `json:"status"`
			}
			if health.Code != http.StatusOK || json.Unmarshal(health.Body.Bytes(), &payload) != nil || payload.Status != "ok" {
				t.Fatalf("GET /health = %d %s, want 200 with status ok", health.Code, health.Body.String())
			}
			for _, path := range []string{"/metadata", "/ExplanationOfBenefit?patient=x", "/ExplanationOfBenefit/x"} {
				rec := get(path)
				if rec.Code != http.StatusNotFound {
					t.Errorf("GET %s = %d %s, want the mux's 404", path, rec.Code, rec.Body.String())
				}
				for _, served := range []string{"CapabilityStatement", "Bundle", "resourceType"} {
					if strings.Contains(rec.Body.String(), served) {
						t.Errorf("GET %s answered %s: a Patient Access handler served it", path, rec.Body.String())
					}
				}
			}
		})
	}
}

// The boot warnings for the settings the gateway no longer reads
// (ignoredSettings): one per setting still set, on a gateway of any role.
const (
	patientAccessLeftoverLine    = "gateway: WARNING: PATIENT_ACCESS_API is set but no longer read: shn-gateway v0.63.0 removed the Patient Access API\n"
	auditURLLeftoverLine         = "gateway: WARNING: AUDIT_URL is set but no longer read: shn-gateway v0.63.0 removed the Patient Access API's audit record\n"
	phgURLLeftoverLine           = "gateway: WARNING: PHG_URL is set but no longer read: shn-gateway v0.63.0 removed the provider gateway's read of the PHG's denial view\n"
	pasNativeLeftoverLine        = "gateway: WARNING: PAYER_DAVINCI_PAS_NATIVE is set but no longer read: shn-gateway v0.39.0 removed its switch: PAS submit and update always forward to the payer's own system\n"
	strictExtensionsLeftoverLine = "gateway: WARNING: PAYER_DAVINCI_STRICT_EXTENSIONS is set but no longer read: shn-gateway v1.0.0 removed the strict-extensions overlay it reserved, which switched nothing\n"
	acceptUnknownLeftoverLine    = "gateway: WARNING: SHN_ACCEPT_UNKNOWN_MEMBERS is set but no longer read: shn-gateway v1.0.0 removed the alias of carrying members the system of record does not hold, which is the default (REQUIRE_KNOWN_MEMBERS=true opts in to refusing them)\n"
)

// TestProvider_IgnoredSettingsWarnOnceEach: the warnings are not the payer's
// alone. A provider gateway boots with any of the settings left over and logs
// each one's line once, in a fixed order, and no line for a setting not set.
func TestProvider_IgnoredSettingsWarnOnceEach(t *testing.T) {
	all := []string{patientAccessLeftoverLine, auditURLLeftoverLine, phgURLLeftoverLine, pasNativeLeftoverLine, strictExtensionsLeftoverLine, acceptUnknownLeftoverLine}
	for _, tc := range []struct {
		name string
		set  map[string]string
		want []string // the lines expected, in order; every other line must be absent
	}{
		{"none set", nil, nil},
		{"PATIENT_ACCESS_API", map[string]string{"PATIENT_ACCESS_API": "on"}, []string{patientAccessLeftoverLine}},
		{"AUDIT_URL", map[string]string{"AUDIT_URL": "http://audit:8082"}, []string{auditURLLeftoverLine}},
		{"PHG_URL", map[string]string{"PHG_URL": "http://phg:8084"}, []string{phgURLLeftoverLine}},
		{"PAYER_DAVINCI_PAS_NATIVE", map[string]string{"PAYER_DAVINCI_PAS_NATIVE": "false"}, []string{pasNativeLeftoverLine}},
		{"PAYER_DAVINCI_STRICT_EXTENSIONS", map[string]string{"PAYER_DAVINCI_STRICT_EXTENSIONS": "true"}, []string{strictExtensionsLeftoverLine}},
		{"SHN_ACCEPT_UNKNOWN_MEMBERS", map[string]string{"SHN_ACCEPT_UNKNOWN_MEMBERS": "0"}, []string{acceptUnknownLeftoverLine}},
		{"all six", map[string]string{"PATIENT_ACCESS_API": "off", "AUDIT_URL": "http://audit:8082", "PHG_URL": "http://phg:8084",
			"PAYER_DAVINCI_PAS_NATIVE": "true", "PAYER_DAVINCI_STRICT_EXTENSIONS": "false", "SHN_ACCEPT_UNKNOWN_MEMBERS": "1"}, all},
	} {
		t.Run(tc.name, func(t *testing.T) {
			extra := map[string]string{"PROVIDER_DTR_POPULATE_URL": "https://populate.test/fhir/Questionnaire/$populate"}
			for k, v := range tc.set {
				extra[k] = v
			}
			var boot bytes.Buffer
			previous := log.Writer()
			log.SetOutput(&boot)
			defer log.SetOutput(previous)
			_, _, err := buildProviderForPopulate(t, extra)
			log.SetOutput(previous)
			if err != nil {
				t.Fatalf("build: %v", err)
			}
			got := boot.String()
			for _, line := range all {
				want := 0
				for _, w := range tc.want {
					if w == line {
						want = 1
					}
				}
				if n := strings.Count(got, line); n != want {
					t.Errorf("boot log carries %q %d times, want %d:\n%s", strings.TrimSpace(line), n, want, got)
				}
			}
			for i := 1; i < len(tc.want); i++ {
				if strings.Index(got, tc.want[i-1]) > strings.Index(got, tc.want[i]) {
					t.Errorf("boot warnings out of order: %q after %q:\n%s", strings.TrimSpace(tc.want[i-1]), strings.TrimSpace(tc.want[i]), got)
				}
			}
		})
	}
}

// The engine's on-miss registry refresh reads the registrar feed into the
// gateway's registry, as the poller does; without a registrar there is none.
func TestRegistryRefresh_ReadsTheFeed(t *testing.T) {
	if registryRefresh(http.DefaultClient, "", shnsdk.NewRegistry(), nil) != nil {
		t.Fatal("a refresh was wired without a registrar")
	}
	var enc [32]byte
	enc[0] = 5
	holder := shnsdk.Holder{ID: "provider-new", Role: "provider", EncPub: base64.StdEncoding.EncodeToString(enc[:]), BaseURL: "https://provider-new.example"}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode([]shnsdk.Holder{holder})
	}))
	defer srv.Close()
	reg := shnsdk.NewRegistry()
	now := time.Date(2026, 10, 25, 12, 0, 0, 0, time.UTC)
	feed := newFeedFreshness(func() time.Time { return now })
	if err := registryRefresh(http.DefaultClient, srv.URL, reg, feed)(context.Background()); err != nil {
		t.Fatalf("refresh: %v", err)
	}
	if _, ok := reg.Lookup("provider-new"); !ok {
		t.Fatal("the refresh did not read the newly registered holder")
	}
	// MON-R26: the on-miss read counts as a fresh read; a failed one does not.
	if last, peers, ok := feed.read(); !ok || !last.Equal(now) || peers != 1 {
		t.Fatalf("feed freshness = %v %d %v, want the refresh's read", last, peers, ok)
	}
	srv.Close()
	read := now
	now = now.Add(time.Minute)
	if err := registryRefresh(http.DefaultClient, srv.URL, reg, feed)(context.Background()); err == nil {
		t.Fatal("a refresh against an unreachable registrar reported success")
	}
	if last, _, _ := feed.read(); !last.Equal(read) {
		t.Fatalf("a failed refresh moved the feed's last read to %v", last)
	}
}

// TestBuildWiresSharedLineOptInToNativeResponder proves REQUIRE_SHARED_LINE
// reaches the payer's native responder as well as engine.Config, so the
// forward to the payer's own system refuses a partner that shares no line
// only when the participant opts in. Deleting the WithRequireSharedLine append
// in build() leaves the "true" row red; unset is checked in
// TestBuildWiresEligibilityURLToNativeResponder.
func TestBuildWiresSharedLineOptInToNativeResponder(t *testing.T) {
	payer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer payer.Close()
	pub, _, _ := ed25519.GenerateKey(rand.Reader)
	keyBody := fmt.Sprintf(`{"pubkey":%q}`, base64.StdEncoding.EncodeToString(pub))
	keys := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(keyBody))
	}))
	defer keys.Close()
	disc := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{`+acceptingWire+`"endpoints":{},"authzPublicKeyURL":%q,"hubTransportKeyURL":%q}`, keys.URL, keys.URL)
	}))
	defer disc.Close()
	dir := t.TempDir()
	id, err := shnsdk.GenerateIdentity("h-test-payer-shared-line")
	if err != nil {
		t.Fatal(err)
	}
	if err := shnsdk.WriteBundle(dir, id, "payer", "https://holder.example"); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{
		"ROLE": "payer", "SHN_SECRETS": dir, "SHN_DISCOVERY_URL": disc.URL, "SHN_FAKE_VALIDATOR": "1",
		"FHIR_DATA_URL": "https://sor.example/fhir", "PAYER_DAVINCI_BASE_URL": payer.URL,
		"PAYER_DAVINCI_CRD_SERVICE_ID": "svc", "REQUIRE_SHARED_LINE": "true",
	}
	b, err := build(context.Background(), func(k string) string { return env[k] }, io.Discard, nil)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	t.Cleanup(func() {
		if b.gateway != nil {
			_ = b.gateway.Close()
		}
	})
	reader, ok := b.nativeResponder.(interface{ RequireSharedLineForTest() bool })
	if !ok {
		t.Fatalf("nativeResponder %T does not expose RequireSharedLineForTest", b.nativeResponder)
	}
	if !reader.RequireSharedLineForTest() || !b.requireSharedLine {
		t.Fatalf("REQUIRE_SHARED_LINE=true reached the responder %v, the gateway %v; want both", reader.RequireSharedLineForTest(), b.requireSharedLine)
	}
}

// TestLoadConfig_NPI: NPI has no default. Unset, the gateway states no
// clinician of its own; set, it must be a ten-digit NPI with a valid check
// digit, or boot refuses naming the value. Every NPI SHN's own provider
// gateways configure is in the accepted rows.
func TestLoadConfig_NPI(t *testing.T) {
	const refused = `gateway: NPI must be a ten-digit NPI with a valid check digit, got %q`
	for _, c := range []struct {
		raw string
		ok  bool
	}{
		{"", true},
		{"1000000012", true}, // the demo provider (preview, compose, the Kit, the demo binaries)
		{"1000000020", true}, // the provider-data provider (preview, two-RI, the Kit, the evaluation bundle)
		{"1234567893", true},
		{"1234567890", false}, // the retired default: its check digit is wrong
		{"1000000013", false},
		{"123456789", false},
		{"12345678930", false},
		{"12345678a3", false},
		{" 1234567893", false},
	} {
		e := baseProviderEnv()
		delete(e, "PROVIDER_DAVINCI_INGRESS")
		e["NPI"] = c.raw
		cfg, err := loadConfig(func(k string) string { return e[k] })
		if !c.ok {
			if err == nil || err.Error() != fmt.Sprintf(refused, c.raw) {
				t.Errorf("NPI=%q: err %v, want %q", c.raw, err, fmt.Sprintf(refused, c.raw))
			}
			continue
		}
		if err != nil || cfg.NPI != c.raw {
			t.Errorf("NPI=%q: cfg.NPI %q err %v, want it as given", c.raw, cfg.NPI, err)
		}
	}
}

// TestLoadConfig_IngressBaseAlwaysBuildsAReturnPath: a provider gateway
// serving the PAS ingress builds every pended answer's documentation return
// path (E-10) under PROVIDER_DAVINCI_INGRESS_BASE_URL, and refuses that
// answer when it cannot. A released gateway therefore refuses to start
// without a base, or with one no return path can be built under, so a serving
// gateway never reaches that refusal; only a test build's ingress bypass
// (engine.EnableIngressForTest with the base cleared) can.
func TestLoadConfig_IngressBaseAlwaysBuildsAReturnPath(t *testing.T) {
	clients := writeClientsFile(t, testValidClientsJSON(t))
	t.Run("no base", func(t *testing.T) {
		e := baseProviderEnv()
		e["INGRESS_CLIENTS_FILE"] = clients
		_, err := loadConfig(func(k string) string { return e[k] })
		if err == nil || !strings.Contains(err.Error(), "requires PROVIDER_DAVINCI_INGRESS_BASE_URL") {
			t.Fatalf("ingress with clients but no base: want the base refused, got %v", err)
		}
	})
	for _, base := range []string{"http://", "https://", "https://gw.test/fhir?tenant=1", "https://gw.test/fhir#x", "https://gw.test/fhir#", "https://gw.test/fhir?", "https://u:p@gw.test"} {
		t.Run("refused "+base, func(t *testing.T) {
			if _, err := cdexroute.ReturnBase(base, "payer"); err == nil {
				t.Fatalf("fixture: %q builds a return path", base)
			}
			e := baseProviderEnv()
			e["INGRESS_CLIENTS_FILE"] = clients
			e["PROVIDER_DAVINCI_INGRESS_BASE_URL"] = base
			_, err := loadConfig(func(k string) string { return e[k] })
			if err == nil || !strings.Contains(err.Error(), "PROVIDER_DAVINCI_INGRESS_BASE_URL") {
				t.Fatalf("base %q: want a boot refusal naming the setting, got %v", base, err)
			}
		})
	}
	// A gateway with the provider ingress off serves no return path and is
	// not held to the rule: it boots with each refused shape set, as before.
	for _, base := range []string{"https://", "https://gw.test/fhir?tenant=1", "https://gw.test/fhir#x", "https://gw.test/fhir?"} {
		t.Run("ingress off "+base, func(t *testing.T) {
			e := baseProviderEnv()
			delete(e, "PROVIDER_DAVINCI_INGRESS")
			e["PROVIDER_DAVINCI_INGRESS_BASE_URL"] = base
			if _, err := loadConfig(func(k string) string { return e[k] }); err != nil {
				t.Fatalf("ingress off with base %q: want boot, got %v", base, err)
			}
		})
	}
	for _, base := range []string{"https://gw.test", "http://provider-ingress:8080", "https://gw.test/davinci/"} {
		t.Run("accepted "+base, func(t *testing.T) {
			e := baseProviderEnv()
			e["INGRESS_CLIENTS_FILE"] = clients
			e["PROVIDER_DAVINCI_INGRESS_BASE_URL"] = base
			cfg, err := loadConfig(func(k string) string { return e[k] })
			if err != nil {
				t.Fatalf("base %q refused: %v", base, err)
			}
			if _, err := cdexroute.ReturnBase(cfg.IngressBaseURL, "payer"); err != nil {
				t.Fatalf("an accepted base %q builds no return path: %v", base, err)
			}
		})
	}
}

// A provider's ingress client may register Subscription scopes, which the
// Subscription routes at a payer's base take: each in one of SMART's
// spellings boots, and none is required; one SMART does not spell refuses the
// start, naming it, since it would be granted and permit nothing.
func TestLoadConfig_ProviderIngressClientSubscriptionScopes(t *testing.T) {
	scoped := func(scopes string) string {
		return strings.Replace(testValidClientsJSON(t), `"scopes":["system/Davinci.write"]`, `"scopes":`+scopes, 1)
	}
	env := func(t *testing.T, scopes string) map[string]string {
		e := baseProviderEnv()
		e["PROVIDER_DAVINCI_INGRESS_BASE_URL"] = "https://gw.test"
		e["INGRESS_CLIENTS_FILE"] = writeClientsFile(t, scoped(scopes))
		if !strings.Contains(scoped(scopes), `"scopes":`+scopes) {
			t.Fatal("fixture: scopes not replaced")
		}
		return e
	}
	for _, scopes := range []string{`["system/Davinci.write"]`, `["system/Davinci.write","system/Subscription.cruds"]`, `["system/Subscription.read","system/Subscription.write"]`} {
		e := env(t, scopes)
		if _, err := loadConfig(func(k string) string { return e[k] }); err != nil {
			t.Fatalf("%s: %v", scopes, err)
		}
	}
	for _, bad := range []string{"system/Subscription.xyz", "system/Subscription.rc"} {
		e := env(t, `["system/Davinci.write","`+bad+`"]`)
		if _, err := loadConfig(func(k string) string { return e[k] }); err == nil || !strings.Contains(err.Error(), `"`+bad+`" is not a SMART system/Subscription scope`) {
			t.Fatalf("%s: want a boot refusal naming it, got %v", bad, err)
		}
	}
}
