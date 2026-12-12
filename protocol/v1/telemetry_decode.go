package v1

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"unicode/utf8"
)

// DecodeTelemetry applies transport-specific byte bounds without relaxing the
// legacy WSS Decode limit. It rejects duplicate object members before decoding
// typed fields, so authorization/identity fields have one unambiguous value.
// Semantic validation of the selected payload remains mandatory afterwards.
func DecodeTelemetry(data []byte, v any, http bool) error {
	if _, err := readTelemetryJSON(data, http, false); err != nil {
		return err
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	decoder.UseNumber()
	return decoder.Decode(v)
}

// Build the validation tree while checking keys for batches. Other callers
// still decode directly into their strict destination after checking keys.
func readTelemetryJSON(data []byte, http, build bool) (any, error) {
	limit := TelemetryMaxFrameBytes
	if http {
		limit = TelemetryMaxBodyBytes
	}
	if len(data) == 0 || len(data) > limit || !utf8.Valid(data) {
		return nil, errors.New("invalid telemetry message size")
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	value, err := telemetryJSONValue(decoder, 0, build)
	if err != nil {
		return nil, err
	}
	if _, err = decoder.Token(); err != io.EOF {
		return nil, errors.New("trailing telemetry JSON")
	}
	return value, nil
}

func telemetryJSONValue(d *json.Decoder, depth int, build bool) (any, error) {
	token, err := d.Token()
	if err != nil {
		return nil, err
	}
	delim, container := token.(json.Delim)
	if !container {
		return token, nil
	}
	if depth >= 16 {
		return nil, errors.New("telemetry JSON too deep")
	}
	var value any
	var close json.Delim
	switch delim {
	case '{':
		close = '}'
		obj := make(map[string]any)
		for d.More() {
			key, err := d.Token()
			if err != nil {
				return nil, err
			}
			name, ok := key.(string)
			if !ok {
				return nil, errors.New("invalid telemetry object")
			}
			if _, ok = obj[name]; ok {
				return nil, errors.New("duplicate telemetry field")
			}
			child, err := telemetryJSONValue(d, depth+1, build)
			if err != nil {
				return nil, err
			}
			obj[name] = child
		}
		if build {
			value = obj
		}
	case '[':
		close = ']'
		var items []any
		if build {
			items = []any{}
		}
		for d.More() {
			child, err := telemetryJSONValue(d, depth+1, build)
			if err != nil {
				return nil, err
			}
			if build {
				items = append(items, child)
			}
		}
		if build {
			value = items
		}
	default:
		return nil, errors.New("invalid telemetry delimiter")
	}
	end, err := d.Token()
	if err != nil {
		return nil, err
	}
	if end != close {
		return nil, errors.New("invalid telemetry closing delimiter")
	}
	return value, nil
}
