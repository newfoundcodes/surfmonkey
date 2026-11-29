package api

import (
	"encoding/json"
	"fmt"
	"net/url"
	"reflect"
	"strconv"
	"strings"
)

// decodeQuery maps query parameters onto a struct using JSON field names.
// Nested fields use dots (viewport.width=800), map entries use the map name
// followed by the key (headers.X-Debug=1) and lists are comma separated.
func decodeQuery(values url.Values, dst any) error {
	rv := reflect.ValueOf(dst)
	if rv.Kind() != reflect.Pointer || rv.Elem().Kind() != reflect.Struct {
		return fmt.Errorf("decodeQuery needs a pointer to a struct")
	}
	for key, vals := range values {
		if len(vals) == 0 || key == "pretty" || key == "api_key" || key == "download" || key == "fields" || key == "response" || key == "stream" {
			continue
		}
		raw := vals[len(vals)-1]
		if err := setPath(rv.Elem(), strings.Split(key, "."), raw, key); err != nil {
			return err
		}
	}
	return nil
}

func setPath(v reflect.Value, path []string, raw, full string) error {
	if len(path) == 0 {
		return nil
	}
	if v.Kind() == reflect.Pointer {
		if v.IsNil() {
			v.Set(reflect.New(v.Type().Elem()))
		}
		v = v.Elem()
	}
	switch v.Kind() {
	case reflect.Map:
		if v.IsNil() {
			v.Set(reflect.MakeMap(v.Type()))
		}
		key := strings.Join(path, ".")
		elem := reflect.New(v.Type().Elem()).Elem()
		if err := setScalar(elem, raw, full); err != nil {
			return err
		}
		v.SetMapIndex(reflect.ValueOf(key).Convert(v.Type().Key()), elem)
		return nil
	case reflect.Struct:
		field, ok := findField(v, path[0])
		if !ok {
			return BadRequest("unknown query parameter %q", full)
		}
		if len(path) == 1 {
			fk := field.Kind()
			if fk == reflect.Pointer {
				fk = field.Type().Elem().Kind()
			}
			if fk == reflect.Struct && field.Type() != reflect.TypeOf(json.RawMessage{}) {
				return BadRequest("query parameter %q addresses an object; use dotted sub keys", full)
			}
			return setScalar(field, raw, full)
		}
		return setPath(field, path[1:], raw, full)
	}
	return BadRequest("query parameter %q cannot be set", full)
}

// findField locates a struct field by JSON name (case insensitive), looking
// through embedded structs.
func findField(v reflect.Value, name string) (reflect.Value, bool) {
	t := v.Type()
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if !f.IsExported() {
			continue
		}
		tag := strings.Split(f.Tag.Get("json"), ",")[0]
		if f.Anonymous && (tag == "" || tag == "-") {
			ft := f.Type
			fv := v.Field(i)
			if ft.Kind() == reflect.Pointer {
				if fv.IsNil() {
					fv.Set(reflect.New(ft.Elem()))
				}
				fv = fv.Elem()
			}
			if fv.Kind() == reflect.Struct {
				if sub, ok := findField(fv, name); ok {
					return sub, true
				}
			}
			continue
		}
		if tag == "-" {
			continue
		}
		jsonName := tag
		if jsonName == "" {
			jsonName = f.Name
		}
		if strings.EqualFold(jsonName, name) || strings.EqualFold(f.Name, name) {
			return v.Field(i), true
		}
	}
	return reflect.Value{}, false
}

func setScalar(v reflect.Value, raw, full string) error {
	if v.Kind() == reflect.Pointer {
		if v.IsNil() {
			v.Set(reflect.New(v.Type().Elem()))
		}
		v = v.Elem()
	}
	if v.Type() == reflect.TypeOf(json.RawMessage{}) {
		if json.Valid([]byte(raw)) {
			v.SetBytes([]byte(raw))
		} else {
			b, _ := json.Marshal(raw)
			v.SetBytes(b)
		}
		return nil
	}
	switch v.Kind() {
	case reflect.String:
		v.SetString(raw)
	case reflect.Bool:
		if raw == "" {
			v.SetBool(true)
			return nil
		}
		b, err := strconv.ParseBool(raw)
		if err != nil {
			return BadRequest("query parameter %q must be a boolean", full)
		}
		v.SetBool(b)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		n, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			return BadRequest("query parameter %q must be an integer", full)
		}
		v.SetInt(n)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		n, err := strconv.ParseUint(raw, 10, 64)
		if err != nil {
			return BadRequest("query parameter %q must be a positive integer", full)
		}
		v.SetUint(n)
	case reflect.Float32, reflect.Float64:
		f, err := strconv.ParseFloat(raw, 64)
		if err != nil {
			return BadRequest("query parameter %q must be a number", full)
		}
		v.SetFloat(f)
	case reflect.Slice:
		if v.Type().Elem().Kind() == reflect.Uint8 {
			v.SetBytes([]byte(raw))
			return nil
		}
		parts := strings.Split(raw, ",")
		slice := reflect.MakeSlice(v.Type(), 0, len(parts))
		for _, p := range parts {
			p = strings.TrimSpace(p)
			if p == "" {
				continue
			}
			elem := reflect.New(v.Type().Elem()).Elem()
			if elem.Kind() == reflect.Struct {
				if err := json.Unmarshal([]byte(p), elem.Addr().Interface()); err != nil {
					return BadRequest("query parameter %q expects JSON objects", full)
				}
			} else if err := setScalar(elem, p, full); err != nil {
				return err
			}
			slice = reflect.Append(slice, elem)
		}
		v.Set(slice)
	case reflect.Map, reflect.Struct:
		if err := json.Unmarshal([]byte(raw), v.Addr().Interface()); err != nil {
			return BadRequest("query parameter %q expects a JSON value", full)
		}
	case reflect.Interface:
		// Only the empty interface can hold what JSON decodes to; any other would make Set panic.
		if v.NumMethod() != 0 {
			return BadRequest("query parameter %q is not supported", full)
		}
		var decoded any
		if err := json.Unmarshal([]byte(raw), &decoded); err != nil {
			decoded = raw
		}
		if decoded == nil { // "null": the zero Value cannot be set, the zero of the interface can
			v.Set(reflect.Zero(v.Type()))
		} else {
			v.Set(reflect.ValueOf(decoded))
		}
	default:
		return BadRequest("query parameter %q is not supported", full)
	}
	return nil
}
