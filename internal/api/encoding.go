package api

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"io"
	"strings"

	"github.com/fxamacker/cbor/v2"
	"github.com/vmihailenco/msgpack/v5"
)

// toGeneric converts a response value into generic JSON-shaped data by
// round-tripping through encoding/json, so the binary encoders honour the
// same field names and omitempty rules as the JSON output. Base64 strings
// produced for byte fields stay strings; large captures use the envelope's
// data field which clients decode either way.
func toGeneric(v any) (any, error) {
	buf, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(buf))
	dec.UseNumber()
	var out any
	if err := dec.Decode(&out); err != nil {
		return nil, err
	}
	return normaliseNumbers(out), nil
}

// normaliseNumbers turns json.Number into int64 or float64 so the binary
// encoders emit native numbers.
func normaliseNumbers(v any) any {
	switch x := v.(type) {
	case map[string]any:
		for k, val := range x {
			x[k] = normaliseNumbers(val)
		}
		return x
	case []any:
		for i, val := range x {
			x[i] = normaliseNumbers(val)
		}
		return x
	case json.Number:
		if i, err := x.Int64(); err == nil {
			return i
		}
		f, _ := x.Float64()
		return f
	}
	return v
}

// encodeCBOR writes v as CBOR. Capture envelopes carry their payload as a
// base64 string in JSON; in CBOR the same field becomes a byte string so
// binary-heavy responses do not pay the base64 overhead.
func encodeCBOR(w io.Writer, v any) error {
	g, err := toGeneric(v)
	if err != nil {
		return err
	}
	g = binaryFields(g)
	opts := cbor.CanonicalEncOptions()
	opts.Time = cbor.TimeRFC3339Nano
	em, err := opts.EncMode()
	if err != nil {
		return err
	}
	return em.NewEncoder(w).Encode(g)
}

// encodeMsgpack writes v as MessagePack with the same binary promotion.
func encodeMsgpack(w io.Writer, v any) error {
	g, err := toGeneric(v)
	if err != nil {
		return err
	}
	g = binaryFields(g)
	enc := msgpack.NewEncoder(w)
	enc.SetSortMapKeys(true)
	return enc.Encode(g)
}

// binaryFields decodes the base64 "data" field of capture envelopes
// (objects that also carry contentType and size) into raw bytes.
func binaryFields(v any) any {
	switch x := v.(type) {
	case map[string]any:
		if data, ok := x["data"].(string); ok {
			if _, hasCT := x["contentType"]; hasCT {
				if _, hasSize := x["size"]; hasSize {
					if raw, err := base64.StdEncoding.DecodeString(data); err == nil {
						x["data"] = raw
						x["dataEncoding"] = "binary"
					}
				}
			}
		}
		for k, val := range x {
			if k == "data" {
				continue
			}
			x[k] = binaryFields(val)
		}
		return x
	case []any:
		for i, val := range x {
			x[i] = binaryFields(val)
		}
		return x
	}
	return v
}

// projectFields keeps only the requested top-level fields (comma separated,
// dotted paths select nested object members) of a JSON-shaped response.
func projectFields(v any, fields string) (any, error) {
	g, err := toGeneric(v)
	if err != nil {
		return nil, err
	}
	paths := [][]string{}
	for _, f := range strings.Split(fields, ",") {
		f = strings.TrimSpace(f)
		if f != "" {
			paths = append(paths, strings.Split(f, "."))
		}
	}
	if len(paths) == 0 {
		return g, nil
	}
	return project(g, paths), nil
}

func project(v any, paths [][]string) any {
	switch x := v.(type) {
	case map[string]any:
		// Group the selections by their first segment.
		order := []string{}
		groups := map[string][][]string{}
		whole := map[string]bool{}
		for _, p := range paths {
			if _, seen := groups[p[0]]; !seen {
				order = append(order, p[0])
			}
			if len(p) == 1 {
				whole[p[0]] = true
			} else {
				groups[p[0]] = append(groups[p[0]], p[1:])
			}
			if _, ok := groups[p[0]]; !ok {
				groups[p[0]] = nil
			}
		}
		out := map[string]any{}
		for _, key := range order {
			val, ok := x[key]
			if !ok {
				continue
			}
			if whole[key] || len(groups[key]) == 0 {
				out[key] = val
				continue
			}
			out[key] = project(val, groups[key])
		}
		return out
	case []any:
		for i, item := range x {
			x[i] = project(item, paths)
		}
		return x
	}
	return v
}
