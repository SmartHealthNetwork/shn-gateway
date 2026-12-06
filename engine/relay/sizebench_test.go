//go:build shn_sizebench

package relay

// The cost of carrying one large attachment body, measured behind the
// shn_sizebench tag (never in the default run: it holds hundreds of MiB). Each
// side of the leg is measured as its own process would hold it: the
// provider's gateway (strict scan, seal, envelope), the Hub (decode the
// envelope, encode it again to forward), and the payer's gateway (decode,
// open, strict scan). Run:
//
//	go test -tags shn_sizebench,shn_testdouble -run TestAttachmentSizeCost -v ./engine/relay/
//
// TestAnswerSizeCost measures the other direction, a DTR package answer:
// the payer's gateway (read its system's answer, frame, seal,
// envelope), the Hub (read, decode, re-encode) and the provider's gateway
// (read, decode, open, unframe, strict scan). Run:
//
//	go test -tags shn_sizebench,shn_testdouble -run TestAnswerSizeCost -v ./engine/relay/

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"io"
	mrand "math/rand/v2"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/nacl/box"

	"github.com/SmartHealthNetwork/shn-gateway/engine/relay/internal/splice"
	shnsdk "github.com/SmartHealthNetwork/shn-sdk"
)

// attachmentBody is a $submit-attachment Parameters of about n bytes: one
// attachment whose data is base64 of seeded random bytes.
func attachmentBody(n int) []byte {
	const head = `{"resourceType":"Parameters","parameter":[{"name":"Attachment","part":[{"name":"Content","valueAttachment":{"contentType":"application/pdf","data":"`
	const tail = `"}}]}]}`
	raw := make([]byte, (n-len(head)-len(tail))/4*3)
	r := mrand.New(mrand.NewPCG(1, 2))
	for i := range raw {
		raw[i] = byte(r.Uint32())
	}
	return []byte(head + base64.StdEncoding.EncodeToString(raw) + tail)
}

// peak runs f and reports the most heap it held above what was live before,
// the bytes it allocated, and how long it took.
func peak(f func()) (held, allocated uint64, took time.Duration) {
	runtime.GC()
	var before runtime.MemStats
	runtime.ReadMemStats(&before)
	var top atomic.Uint64
	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		var m runtime.MemStats
		for {
			select {
			case <-stop:
				return
			case <-time.After(2 * time.Millisecond):
				runtime.ReadMemStats(&m)
				if m.HeapAlloc > top.Load() {
					top.Store(m.HeapAlloc)
				}
			}
		}
	}()
	start := time.Now()
	f()
	took = time.Since(start)
	close(stop)
	wg.Wait()
	var after runtime.MemStats
	runtime.ReadMemStats(&after)
	if after.HeapAlloc > top.Load() {
		top.Store(after.HeapAlloc)
	}
	if t := top.Load(); t > before.HeapAlloc {
		held = t - before.HeapAlloc
	}
	return held, after.TotalAlloc - before.TotalAlloc, took
}

func TestAttachmentSizeCost(t *testing.T) {
	pub, priv, err := box.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	meta := shnsdk.Metadata{Sender: "provider", Recipient: "payer", TransactionType: "cdex-attachment-submit",
		AuthorityFrame: "provider-tpo", Timestamp: "2026-10-30T00:00:00Z", CorrelationID: "corr-size"}
	limits := splice.Limits{MaxBytes: 1 << 30}
	mib := func(b uint64) string { return fmt.Sprintf("%.0f MiB", float64(b)/(1<<20)) }
	for _, size := range []int{12 << 20, 16 << 20, 64 << 20, 100 << 20} {
		body := attachmentBody(size)
		var envelope []byte
		var sealedLen int
		held, alloc, took := peak(func() {
			if _, err := splice.Scan(body, limits); err != nil {
				t.Fatal(err)
			}
			env, err := shnsdk.Seal(meta, body, pub)
			if err != nil {
				t.Fatal(err)
			}
			sealedLen = len(env.Ciphertext)
			if envelope, err = shnsdk.EncodeEnvelope(env); err != nil {
				t.Fatal(err)
			}
		})
		t.Logf("%d MiB body: provider gateway held %s, allocated %s, %v (scan, seal, envelope of %s)", size>>20, mib(held), mib(alloc), took.Round(time.Millisecond), mib(uint64(len(envelope))))
		var forwarded []byte
		held, alloc, took = peak(func() {
			env, err := shnsdk.DecodeEnvelope(envelope)
			if err != nil {
				t.Fatal(err)
			}
			if forwarded, err = shnsdk.EncodeEnvelope(env); err != nil {
				t.Fatal(err)
			}
		})
		t.Logf("%d MiB body: Hub held %s, allocated %s, %v (decode, re-encode)", size>>20, mib(held), mib(alloc), took.Round(time.Millisecond))
		held, alloc, took = peak(func() {
			env, err := shnsdk.DecodeEnvelope(forwarded)
			if err != nil {
				t.Fatal(err)
			}
			plain, err := shnsdk.Open(env, pub, priv)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := splice.Scan(plain, limits); err != nil {
				t.Fatal(err)
			}
		})
		t.Logf("%d MiB body: payer gateway held %s, allocated %s, %v (decode, open, scan)", size>>20, mib(held), mib(alloc), took.Round(time.Millisecond))
		t.Logf("%d MiB body: ciphertext %s, envelope %s (%.3fx the body); the body within the relay scan's default bound (%s): %v",
			size>>20, mib(uint64(sealedLen)), mib(uint64(len(envelope))), float64(len(envelope))/float64(len(body)), mib(uint64(splice.DefaultLimits().MaxBytes)), int64(len(body)) <= splice.DefaultLimits().MaxBytes)
		envelope, forwarded, body = nil, nil, nil
	}
}

// packageAnswer is a DTR $questionnaire-package answer of about n bytes: a
// Parameters of package Bundles, each holding one Questionnaire and Libraries
// whose content is base64 of seeded random bytes, about 2 MB a Bundle, the
// shape the DTR 2.2 dependency closure gives an answer.
func packageAnswer(n int) []byte {
	const perBundle = 2 << 20
	r := mrand.New(mrand.NewPCG(3, 4))
	var b bytes.Buffer
	b.WriteString(`{"resourceType":"Parameters","parameter":[`)
	for i := 0; b.Len() < n-256; i++ {
		if i > 0 {
			b.WriteByte(',')
		}
		fmt.Fprintf(&b, `{"name":"PackageBundle","resource":{"resourceType":"Bundle","type":"collection","entry":[{"resource":{"resourceType":"Questionnaire","id":"q%d","status":"active"}}`, i)
		left := min(perBundle, n-256-b.Len())
		for lib := 0; left > 512; lib++ {
			raw := make([]byte, min(left/2, 512<<10)/4*3)
			for j := range raw {
				raw[j] = byte(r.Uint32())
			}
			data := base64.StdEncoding.EncodeToString(raw)
			fmt.Fprintf(&b, `,{"resource":{"resourceType":"Library","id":"l%d-%d","status":"active","content":[{"contentType":"application/elm+json","data":"%s"}]}}`, i, lib, data)
			left -= len(data) + 128
		}
		b.WriteString(`]}}`)
	}
	b.WriteString(`]}`)
	return b.Bytes()
}

// expansionAnswer is a DTR ValueSet $expand answer of about n bytes: one
// ValueSet whose expansion lists codes, each a system, a seeded code and a
// short display, about 85 bytes a row, as a SNOMED CT or ICD-10-CM expansion
// gives. Against packageAnswer's few large base64 strings it is the other
// shape a large answer takes: some 200,000 small JSON objects at 16 MiB, about
// 1.4 million JSON tokens, the most a parse walks per byte.
// The relay's strict scan stops at 1,000,000 tokens (splice.DefaultLimits),
// which such an expansion passes near 11.6 MiB: neither gateway scans an
// answer it carries (TestAdversarial_ATokenDenseAnswerIsCarried), and this
// bench measures the scan without that bound.
func expansionAnswer(n int) []byte {
	r := mrand.New(mrand.NewPCG(5, 6))
	var b bytes.Buffer
	b.WriteString(`{"resourceType":"ValueSet","id":"expanded","status":"active","url":"http://example.org/fhir/ValueSet/large","expansion":{"timestamp":"2026-12-03T00:00:00Z","contains":[`)
	for i := 0; b.Len() < n-128; i++ {
		if i > 0 {
			b.WriteByte(',')
		}
		fmt.Fprintf(&b, `{"system":"http://snomed.info/sct","code":"%09d","display":"Concept %06x"}`, 100000000+i, r.Uint32()&0xffffff)
	}
	b.WriteString(`]}}`)
	return b.Bytes()
}

// answerShapes are the two large answers' shapes and their legs: a
// questionnaire package and a value set expansion, the two legs whose answer
// body may be up to 16 MiB (shnsdk.MaxQuestionnaireAnswerBytes).
var answerShapes = []struct {
	name, leg string
	answer    func(int) []byte
}{
	{"package", "dtr-questionnaire-fetch", packageAnswer},
	{"expansion", "dtr-valueset-expand", expansionAnswer},
}

// TestAnswerSizeCost measures each hop's cost for each large answer's shape.
// Run:
//
//	go test -tags shn_sizebench,shn_testdouble -run TestAnswerSizeCost -v ./engine/relay/
func TestAnswerSizeCost(t *testing.T) {
	for _, shape := range answerShapes {
		t.Run(shape.name, func(t *testing.T) { answerSizeCost(t, shape.leg, shape.answer) })
	}
}

func answerSizeCost(t *testing.T, leg string, answerOf func(int) []byte) {
	pub, priv, err := box.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	meta := shnsdk.Metadata{Sender: "payer", Recipient: "provider", TransactionType: leg,
		AuthorityFrame: "payer-coverage", Timestamp: "2026-12-03T00:00:00Z", CorrelationID: "corr-answer-size"}
	limits := splice.Limits{MaxBytes: 1 << 30, MaxTokens: 1 << 30}
	mib := func(b uint64) string { return fmt.Sprintf("%.1f MiB", float64(b)/(1<<20)) }
	for _, size := range []int{6 << 20, 8 << 20, 16 << 20, 22 << 20} {
		answer := answerOf(size)
		if _, err := splice.Scan(answer, limits); err != nil {
			t.Fatalf("%d MiB answer is not one JSON document: %v", size>>20, err)
		}
		var envelope []byte
		held, alloc, took := peak(func() {
			read, err := io.ReadAll(bytes.NewReader(answer))
			if err != nil {
				t.Fatal(err)
			}
			framed, err := shnsdk.EncodeHTTPFrame(200, "application/fhir+json", read)
			if err != nil {
				t.Fatal(err)
			}
			env, err := shnsdk.Seal(meta, framed, pub)
			if err != nil {
				t.Fatal(err)
			}
			if envelope, err = shnsdk.EncodeEnvelope(env); err != nil {
				t.Fatal(err)
			}
		})
		t.Logf("%d MiB answer: payer gateway held %s, allocated %s, %v (read, frame, seal, envelope of %s, %.3fx the answer)", size>>20, mib(held), mib(alloc), took.Round(time.Millisecond), mib(uint64(len(envelope))), float64(len(envelope))/float64(len(answer)))
		var forwarded []byte
		held, alloc, took = peak(func() {
			read, err := io.ReadAll(bytes.NewReader(envelope))
			if err != nil {
				t.Fatal(err)
			}
			env, err := shnsdk.DecodeEnvelope(read)
			if err != nil {
				t.Fatal(err)
			}
			if forwarded, err = shnsdk.EncodeEnvelope(env); err != nil {
				t.Fatal(err)
			}
		})
		t.Logf("%d MiB answer: Hub held %s, allocated %s, %v (read, decode, re-encode)", size>>20, mib(held), mib(alloc), took.Round(time.Millisecond))
		held, alloc, took = peak(func() {
			read, err := io.ReadAll(bytes.NewReader(forwarded))
			if err != nil {
				t.Fatal(err)
			}
			env, err := shnsdk.DecodeEnvelope(read)
			if err != nil {
				t.Fatal(err)
			}
			plain, err := shnsdk.Open(env, pub, priv)
			if err != nil {
				t.Fatal(err)
			}
			_, body, err := shnsdk.DecodeHTTPFrame(plain)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := splice.Scan(body, limits); err != nil {
				t.Fatal(err)
			}
		})
		t.Logf("%d MiB answer: provider gateway held %s, allocated %s, %v (read, decode, open, unframe, scan)", size>>20, mib(held), mib(alloc), took.Round(time.Millisecond))
		envelope, forwarded, answer = nil, nil, nil
	}
}

// TestAnswerSizeCostTwoAtOnce is the N + 1 row's twin: at the
// 512 MiB hosted default, the body budget holds two large answers at once at a
// payer's gateway, on either large-answer leg, so two 16 MiB answers of each
// shape are read, framed, sealed and enveloped together. Their peak heap must stay under the task's memory, with
// room for everything else the gateway holds: under 320 MiB. Run:
//
//	go test -tags shn_sizebench,shn_testdouble -run TestAnswerSizeCostTwoAtOnce -v ./engine/relay/
func TestAnswerSizeCostTwoAtOnce(t *testing.T) {
	for _, shape := range answerShapes {
		t.Run(shape.name, func(t *testing.T) { answerSizeCostTwoAtOnce(t, shape.leg, shape.answer) })
	}
}

func answerSizeCostTwoAtOnce(t *testing.T, leg string, answerOf func(int) []byte) {
	const task, room = 512 << 20, 320 << 20
	pub, _, err := box.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	meta := shnsdk.Metadata{Sender: "payer", Recipient: "provider", TransactionType: leg,
		AuthorityFrame: "payer-coverage", Timestamp: "2026-12-03T00:00:00Z", CorrelationID: "corr-answer-size"}
	answers := [2][]byte{answerOf(shnsdk.MaxQuestionnaireAnswerBytes), answerOf(shnsdk.MaxQuestionnaireAnswerBytes)}
	held, alloc, took := peak(func() {
		var wg sync.WaitGroup
		for _, answer := range answers {
			wg.Add(1)
			go func() {
				defer wg.Done()
				read, err := io.ReadAll(bytes.NewReader(answer))
				if err != nil {
					t.Error(err)
					return
				}
				framed, err := shnsdk.EncodeHTTPFrame(200, "application/fhir+json", read)
				if err != nil {
					t.Error(err)
					return
				}
				env, err := shnsdk.Seal(meta, framed, pub)
				if err != nil {
					t.Error(err)
					return
				}
				if _, err := shnsdk.EncodeEnvelope(env); err != nil {
					t.Error(err)
				}
			}()
		}
		wg.Wait()
	})
	t.Logf("two 16 MiB answers at once: payer gateway held %.1f MiB, allocated %.1f MiB, %v", float64(held)/(1<<20), float64(alloc)/(1<<20), took.Round(time.Millisecond))
	if held >= room {
		t.Fatalf("two 16 MiB answers held %.1f MiB of a %d MiB task, want under %d MiB", float64(held)/(1<<20), task>>20, room>>20)
	}
}
