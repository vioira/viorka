package v1

import (
	"bytes"
	"encoding/json"
	"reflect"
	"testing"
)

func TestTelemetryStrictTransportDecode(t *testing.T) {
	for _, raw := range []string{
		`{"node_id":"n","node_id":"other"}`,
		`{"node_id":"n","node_\u0069d":"other"}`,
		`{"fast":[{"sequence":1,"sequence":2}]}`,
		`{"fast":[]} {"fast":[]}`,
		`{"fast":[],"command":"anything"}`,
		`{"fast":[{"sequence":1.1}]}`,
		`{"fast":[{"sequence":18446744073709551616}]}`,
	} {
		var b TelemetryBatch
		if DecodeTelemetry([]byte(raw), &b, true) == nil {
			t.Fatal("accepted ambiguous/invalid JSON", raw)
		}
	}
	// Size enforcement includes insignificant whitespace, with exact boundaries.
	raw := append([]byte(`{"fast":[],"full":[],"public_ip":[]}`), bytes.Repeat([]byte(" "), TelemetryMaxFrameBytes)...)
	var b TelemetryBatch
	if DecodeTelemetry(raw, &b, false) == nil {
		t.Fatal("WSS accepted HTTP-sized payload")
	}
	if err := DecodeTelemetry(raw, &b, true); err != nil {
		t.Fatal(err)
	}
	atLimit := append([]byte(`{}`), bytes.Repeat([]byte(" "), TelemetryMaxBodyBytes-2)...)
	if err := DecodeTelemetry(atLimit, &b, true); err != nil {
		t.Fatal("exact body bound", err)
	}
	if DecodeTelemetry(append(atLimit, ' '), &b, true) == nil {
		t.Fatal("body limit ignored")
	}
	nested := append(bytes.Repeat([]byte("["), 17), bytes.Repeat([]byte("]"), 17)...)
	var value any
	if DecodeTelemetry(nested, &value, true) == nil {
		t.Fatal("depth limit ignored")
	}
	raw = []byte(`{"fast":[{"sequence":9007199254740993}]}`)
	if err := DecodeTelemetry(raw, &b, true); err != nil || b.Fast[0].Sequence != 9007199254740993 {
		t.Fatal("integer precision lost", err)
	}
	encoded, err := json.Marshal(b)
	if err != nil || !bytes.Contains(encoded, []byte("9007199254740993")) {
		t.Fatal(err, string(encoded))
	}
}

func TestTelemetryBatchValidationTree(t *testing.T) {
	sample, err := json.Marshal(schemaFixture(t))
	if err != nil {
		t.Fatal(err)
	}
	for _, raw := range [][]byte{
		sample, []byte(`{"items":[],"other":[null,{},true,1e3,9007199254740993,"\u4e2d"]}`),
		[]byte(`{"name":null,"name":"x"}`), []byte(`[{"name":1,"na\u006de":2}]`),
		[]byte{'"', 0xff, '"'}, []byte("[] {}"), []byte("[1,]"), []byte("null"),
		append(bytes.Repeat([]byte("["), 16), bytes.Repeat([]byte("]"), 16)...),
		append(bytes.Repeat([]byte("["), 17), bytes.Repeat([]byte("]"), 17)...),
	} {
		var want any
		ref := DecodeTelemetry(raw, &want, false)
		got, e := readTelemetryJSON(raw, false, true)
		if (ref == nil) != (e == nil) || ref != nil && ref.Error() != e.Error() || !reflect.DeepEqual(got, want) {
			t.Fatalf("validation tree differs for %q: %v, %v", raw, e, ref)
		}
	}
}
