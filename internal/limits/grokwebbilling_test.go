/**
 * Tests for the Grok gRPC-web billing parser.
 */
package limits

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"math"
	"testing"
	"time"
)

// Fixture captured from a real response (used≈55%, reset at path 1/5/1).
const liveHex = "00000000560a540d00005c4212001a00220c0882acd8d20610e0cdbd9f022a0c0882a1fdd20610e0cdbd9f023a0708021500005c42421e0802120c0882acd8d20610e0cdbd9f021a0c0882a1fdd20610e0cdbd9f02580162006801800000000f677270632d7374617475733a300d0a"

func TestGrpcWebDataFrames(t *testing.T) {
	data, err := hex.DecodeString(liveHex)
	if err != nil {
		t.Fatal(err)
	}
	frames := GrpcWebDataFrames(data)
	if len(frames) < 1 {
		t.Fatal("expected frames")
	}
	if len(frames[0]) != 86 {
		t.Fatalf("frame0 len=%d want 86", len(frames[0]))
	}
}

func TestParseGrokWebBillingResponse(t *testing.T) {
	data, err := hex.DecodeString(liveHex)
	if err != nil {
		t.Fatal(err)
	}
	nowMs := time.Date(2026, 7, 15, 12, 0, 0, 0, time.UTC).UnixMilli()
	snap := ParseGrokWebBillingResponse(data, nowMs)
	if snap == nil {
		t.Fatal("expected snapshot")
	}
	if snap.UsedPercent != 55 {
		t.Fatalf("usedPercent=%v want 55", snap.UsedPercent)
	}
	if snap.ResetsAtEpochSeconds == nil || *snap.ResetsAtEpochSeconds != 1_784_631_426 {
		t.Fatalf("resetsAt=%v want 1784631426", snap.ResetsAtEpochSeconds)
	}
}

func TestLimitWindowFromWebBilling(t *testing.T) {
	reset := int64(1_784_631_426)
	nowMs := time.Date(2026, 7, 15, 12, 0, 0, 0, time.UTC).UnixMilli()
	w := LimitWindowFromWebBilling(GrokWebBillingSnapshot{UsedPercent: 55, ResetsAtEpochSeconds: &reset}, nowMs)
	if w == nil || w.UsedPercentage != 55 {
		t.Fatalf("%+v", w)
	}
	if w.WindowMinutes == nil || *w.WindowMinutes != 7*24*60 {
		t.Fatalf("windowMinutes=%v want 7d", w.WindowMinutes)
	}
	if w.ResetsAt == nil || *w.ResetsAt != reset {
		t.Fatalf("resetsAt=%v", w.ResetsAt)
	}
}

func pbVarint(v uint64) []byte {
	var out []byte
	for v >= 0x80 {
		out = append(out, byte(v)|0x80)
		v >>= 7
	}
	return append(out, byte(v))
}

func pbTag(field, wire int) []byte {
	return pbVarint(uint64(field)<<3 | uint64(wire))
}

func pbVarintField(field int, v int64) []byte {
	return append(pbTag(field, 0), pbVarint(uint64(v))...)
}

func pbFixed32(field int, v float32) []byte {
	var b [4]byte
	binary.LittleEndian.PutUint32(b[:], math.Float32bits(v))
	return append(pbTag(field, 5), b[:]...)
}

func pbMessage(field int, payload []byte) []byte {
	out := append(pbTag(field, 2), pbVarint(uint64(len(payload)))...)
	return append(out, payload...)
}

// pbFrame wraps payload in a gRPC-web frame; flags 0x80 marks a trailer.
func pbFrame(flags byte, payload []byte) []byte {
	n := len(payload)
	out := []byte{flags, byte(n >> 24), byte(n >> 16), byte(n >> 8), byte(n)}
	return append(out, payload...)
}

// grokCat concatenates protobuf fragments into one payload.
func grokCat(parts ...[]byte) []byte {
	var out []byte
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

// grokTestNowSec is 2026-07-15T12:00:00Z in epoch seconds.
const grokTestNowSec int64 = 1_784_116_800

func TestParseGrokWebBillingSynthetic(t *testing.T) {
	nowMs := grokTestNowSec * 1000
	future := grokTestNowSec + 3600
	marker := pbMessage(1, pbVarintField(6, 1))
	reset := pbMessage(1, pbMessage(5, pbVarintField(1, future)))
	cases := []struct {
		name      string
		payload   []byte
		wantNil   bool
		wantPct   float64
		wantReset *int64
	}{
		{
			name:    "percent only at depth 1",
			payload: pbFixed32(1, 42),
			wantPct: 42,
		},
		{
			name:    "percent zero is valid",
			payload: pbMessage(1, pbFixed32(1, 0)),
			wantPct: 0,
		},
		{
			name:    "percent 100 is valid",
			payload: pbMessage(1, pbFixed32(1, 100)),
			wantPct: 100,
		},
		{
			name:    "percent above 100 is ignored",
			payload: pbMessage(1, pbFixed32(1, 100.5)),
			wantNil: true,
		},
		{
			name:    "negative percent is ignored",
			payload: pbMessage(1, pbFixed32(1, -1)),
			wantNil: true,
		},
		{
			name:    "NaN percent is ignored",
			payload: pbMessage(1, pbFixed32(1, float32(math.NaN()))),
			wantNil: true,
		},
		{
			name:    "Inf percent is ignored",
			payload: pbMessage(1, pbFixed32(1, float32(math.Inf(1)))),
			wantNil: true,
		},
		{
			name:    "non-percent leaf is ignored",
			payload: pbMessage(1, pbFixed32(2, 77)),
			wantNil: true,
		},
		{
			name:    "shallower percent wins over deeper one",
			payload: grokCat(pbMessage(1, pbMessage(2, pbFixed32(1, 10))), pbFixed32(1, 20)),
			wantPct: 20,
		},
		{
			name:    "equal depth earlier document order wins",
			payload: grokCat(pbMessage(1, pbFixed32(1, 30)), pbMessage(1, pbFixed32(1, 40))),
			wantPct: 30,
		},
		{
			name:    "out-of-range candidate skipped in favor of valid one",
			payload: grokCat(pbMessage(1, pbFixed32(1, 150)), pbMessage(1, pbFixed32(1, 33))),
			wantPct: 33,
		},
		{
			name:    "percent at depth-5 path is reachable",
			payload: pbMessage(1, pbMessage(2, pbMessage(3, pbMessage(4, pbFixed32(1, 61))))),
			wantPct: 61,
		},
		{
			name:    "percent beyond depth limit is unreachable",
			payload: pbMessage(1, pbMessage(2, pbMessage(3, pbMessage(4, pbMessage(5, pbFixed32(1, 50)))))),
			wantNil: true,
		},
		{
			name:      "reset at path 1/5/1 preferred over earlier epoch",
			payload:   grokCat(pbFixed32(1, 40), pbMessage(1, pbVarintField(2, future-60)), reset),
			wantPct:   40,
			wantReset: new(future),
		},
		{
			name:      "earliest future epoch used without path 1/5/1",
			payload:   grokCat(pbFixed32(1, 40), pbVarintField(2, future+120), pbMessage(1, pbVarintField(3, future))),
			wantPct:   40,
			wantReset: new(future),
		},
		{
			name:    "reset equal to now is dropped",
			payload: grokCat(pbFixed32(1, 40), pbVarintField(2, grokTestNowSec)),
			wantPct: 40,
		},
		{
			name:    "past reset is dropped",
			payload: grokCat(pbFixed32(1, 40), pbVarintField(2, grokTestNowSec-1)),
			wantPct: 40,
		},
		{
			name:      "reset at upper bound is kept",
			payload:   grokCat(pbFixed32(1, 40), pbVarintField(2, 2_100_000_000)),
			wantPct:   40,
			wantReset: new(int64(2_100_000_000)),
		},
		{
			name:    "reset above upper bound is dropped",
			payload: grokCat(pbFixed32(1, 40), pbVarintField(2, 2_100_000_001)),
			wantPct: 40,
		},
		{
			name:      "usage period marker with no percent yields zero",
			payload:   grokCat(marker, reset),
			wantPct:   0,
			wantReset: new(future),
		},
		{
			name:      "usage marker value 2 yields zero",
			payload:   grokCat(pbMessage(1, pbMessage(8, pbVarintField(1, 2))), reset),
			wantPct:   0,
			wantReset: new(future),
		},
		{
			name:    "usage marker value 3 is not a marker",
			payload: grokCat(pbMessage(1, pbMessage(8, pbVarintField(1, 3))), reset),
			wantNil: true,
		},
		{
			name:    "reset without marker or percent is nil",
			payload: reset,
			wantNil: true,
		},
		{
			name:    "marker without reset is nil",
			payload: marker,
			wantNil: true,
		},
		{
			name:      "percent with marker keeps the percent",
			payload:   grokCat(pbFixed32(1, 42), marker, reset),
			wantPct:   42,
			wantReset: new(future),
		},
		{
			name:    "out-of-range percent blocks no-usage zero",
			payload: grokCat(pbMessage(1, pbFixed32(1, 150)), marker, reset),
			wantNil: true,
		},
	}
	for _, c := range cases {
		for _, framed := range []bool{false, true} {
			data, mode := c.payload, "raw"
			if framed {
				data, mode = pbFrame(0, c.payload), "framed"
			}
			t.Run(c.name+" "+mode, func(t *testing.T) {
				snap := ParseGrokWebBillingResponse(data, nowMs)
				if c.wantNil {
					if snap != nil {
						t.Fatalf("snap=%+v want nil", *snap)
					}
					return
				}
				if snap == nil {
					t.Fatal("snap=nil want snapshot")
				}
				if snap.UsedPercent != c.wantPct {
					t.Fatalf("usedPercent=%v want %v", snap.UsedPercent, c.wantPct)
				}
				if (snap.ResetsAtEpochSeconds == nil) != (c.wantReset == nil) {
					t.Fatalf("resetsAt=%v want %v", snap.ResetsAtEpochSeconds, c.wantReset)
				}
				if c.wantReset != nil && *snap.ResetsAtEpochSeconds != *c.wantReset {
					t.Fatalf("resetsAt=%d want %d", *snap.ResetsAtEpochSeconds, *c.wantReset)
				}
			})
		}
	}
}

func TestParseGrokWebBillingResetLowerBound(t *testing.T) {
	// nowMs 0 makes every epoch in the valid range a future reset, so only the lower bound filters.
	framed := func(epoch int64) []byte {
		return pbFrame(0, grokCat(pbFixed32(1, 40), pbVarintField(2, epoch)))
	}
	if snap := ParseGrokWebBillingResponse(framed(1_699_999_999), 0); snap == nil || snap.ResetsAtEpochSeconds != nil {
		t.Fatalf("epoch below lower bound: snap=%+v want reset dropped", snap)
	}
	snap := ParseGrokWebBillingResponse(framed(1_700_000_000), 0)
	if snap == nil || snap.ResetsAtEpochSeconds == nil || *snap.ResetsAtEpochSeconds != 1_700_000_000 {
		t.Fatalf("epoch at lower bound: snap=%+v want reset kept", snap)
	}
}

func TestParseGrokWebBillingIgnoresTrailerFrames(t *testing.T) {
	// The trailer carries a shallower fixed32 that would win if it were scanned.
	data := grokCat(
		pbFrame(0, pbMessage(1, pbFixed32(1, 55))),
		pbFrame(0x80, pbFixed32(1, 99)),
	)
	snap := ParseGrokWebBillingResponse(data, grokTestNowSec*1000)
	if snap == nil || snap.UsedPercent != 55 {
		t.Fatalf("snap=%+v want usedPercent 55", snap)
	}
}

func TestGrpcWebDataFramesSynthetic(t *testing.T) {
	a := pbMessage(1, pbFixed32(1, 10))
	b := pbMessage(1, pbFixed32(1, 20))
	data := grokCat(pbFrame(0, a), pbFrame(0, b), pbFrame(0x80, []byte("grpc-status:0\r\n")))
	frames := GrpcWebDataFrames(data)
	if len(frames) != 2 || !bytes.Equal(frames[0], a) || !bytes.Equal(frames[1], b) {
		t.Fatalf("frames=%x want the two data frames without the trailer", frames)
	}
	valid := pbFrame(0, a)
	malformed := []struct {
		name string
		data []byte
	}{
		{"empty input", nil},
		{"short header", []byte{0, 0, 0}},
		{"truncated payload", valid[:len(valid)-1]},
		{"valid frame then truncated frame", grokCat(valid, []byte{0, 0, 0, 0, 10, 1, 2, 3})},
	}
	for _, c := range malformed {
		t.Run(c.name, func(t *testing.T) {
			if got := GrpcWebDataFrames(c.data); got != nil {
				t.Fatalf("frames=%x want nil", got)
			}
		})
	}
}

func TestLimitWindowFromWebBillingBoundaries(t *testing.T) {
	nowMs := grokTestNowSec * 1000
	const day = 86400
	cases := []struct {
		name        string
		reset       *int64
		nowMs       int64
		wantMinutes int
	}{
		{"no reset defaults to 30d", nil, nowMs, 43200},
		{"reset equal to now defaults to 30d", new(grokTestNowSec), nowMs, 43200},
		{"reset one second ahead is 7d", new(grokTestNowSec + 1), nowMs, 10080},
		{"reset nine days ahead is 7d", new(grokTestNowSec + 9*day), nowMs, 10080},
		{"reset exactly ten days ahead is 7d", new(grokTestNowSec + 10*day), nowMs, 10080},
		{"just over ten days ahead is 30d", new(grokTestNowSec + 10*day), nowMs - 1, 43200},
		{"reset in the past is 30d", new(grokTestNowSec - 1), nowMs, 43200},
		{"live reset about 5.96 days ahead is 7d", new(int64(1_784_631_426)), nowMs, 10080},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			snap := GrokWebBillingSnapshot{UsedPercent: 12.5, ResetsAtEpochSeconds: c.reset}
			w := LimitWindowFromWebBilling(snap, c.nowMs)
			if w == nil || w.WindowMinutes == nil || *w.WindowMinutes != c.wantMinutes {
				t.Fatalf("window=%+v want %d minutes", w, c.wantMinutes)
			}
			if w.UsedPercentage != 12.5 {
				t.Fatalf("usedPercentage=%v want 12.5", w.UsedPercentage)
			}
			if (w.ResetsAt == nil) != (c.reset == nil) || (c.reset != nil && *w.ResetsAt != *c.reset) {
				t.Fatalf("resetsAt=%v want %v", w.ResetsAt, c.reset)
			}
		})
	}
}
