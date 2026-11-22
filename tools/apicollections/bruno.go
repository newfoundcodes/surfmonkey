package main

import (
	"fmt"
	"sort"
	"strings"
)

// Bruno collection in the .bru format:
// https://docs.usebruno.com/bru-lang/overview
//
// A collection is a directory: bruno.json at its root, a folder.bru and the
// requests of each folder, and the environments. Files here are returned as a
// map of path to contents, so the same files can be written to a directory or
// into an archive.

func bruno(doc *document, o options) map[string]string {
	files := map[string]string{}
	files["bruno.json"] = fmt.Sprintf("{\n  \"version\": \"1\",\n  \"name\": %q,\n  \"type\": \"collection\",\n  \"ignore\": [\n    \"node_modules\",\n    \".git\"\n  ]\n}\n", doc.Title)

	var b strings.Builder
	b.WriteString("headers {\n  X-API-Key: {{apiKey}}\n}\n\n")
	b.WriteString("docs {\n" + indent(collectionDescription(doc, o)+"\n\nSelect the Local environment before sending a request: the variables live there.", "  ") + "\n}\n")
	files["collection.bru"] = b.String()

	var env strings.Builder
	env.WriteString("vars {\n")
	for _, v := range doc.Variables {
		if v.Secret {
			continue
		}
		val := v.Value
		if v.Name == "baseUrl" {
			val = o.BaseURL
		}
		if val == "" {
			env.WriteString("  " + v.Name + ":\n")
		} else {
			env.WriteString("  " + v.Name + ": " + val + "\n")
		}
	}
	env.WriteString("}\n\nvars:secret [\n")
	var secrets []string
	for _, v := range doc.Variables {
		if v.Secret {
			secrets = append(secrets, "  "+v.Name)
		}
	}
	env.WriteString(strings.Join(secrets, ",\n") + "\n]\n")
	files["environments/Local.bru"] = env.String()

	byTag := map[string][]operation{}
	for _, op := range doc.Ops {
		byTag[op.Tag] = append(byTag[op.Tag], op)
	}
	n := 0
	for _, t := range doc.Tags {
		ops := byTag[t.Name]
		if len(ops) == 0 {
			continue
		}
		n++
		dir := slug(t.Name)
		files[dir+"/folder.bru"] = fmt.Sprintf("meta {\n  name: %s\n  seq: %d\n}\n", oneLine(t.Name), n)
		for i, op := range ops {
			files[dir+"/"+op.ID+".bru"] = brunoRequest(op, i+1)
		}
	}
	return files
}

func brunoRequest(op operation, seq int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "meta {\n  name: %s\n  type: http\n  seq: %d\n}\n\n", oneLine(op.Summary), seq)

	u := "{{baseUrl}}" + op.pathText()
	if qs := queryString(op); qs != "" {
		u += "?" + qs
	}
	body := "none"
	if op.Body != "" {
		body = "json"
	}
	fmt.Fprintf(&b, "%s {\n  url: %s\n  body: %s\n  auth: none\n}\n\n", strings.ToLower(op.Method), u, body)

	if q := op.queryParams(); len(q) > 0 {
		b.WriteString("params:query {\n")
		for _, p := range q {
			prefix := ""
			if !p.enabled() {
				prefix = "~"
			}
			b.WriteString(pairLine(prefix+p.Name, p.queryValue()) + "\n")
		}
		b.WriteString("}\n\n")
	}

	var headers []string
	if op.Body != "" {
		headers = append(headers, pairLine("Content-Type", "application/json"))
	}
	for _, h := range op.headerParams() {
		prefix := ""
		if !h.enabled() {
			prefix = "~"
		}
		headers = append(headers, pairLine(prefix+h.Name, headerValue(h)))
	}
	if op.Security == secAdmin {
		headers = append(headers, pairLine("X-API-Key", "{{adminKey}}"))
	}
	if len(headers) > 0 {
		b.WriteString("headers {\n" + strings.Join(headers, "\n") + "\n}\n\n")
	}

	if op.Body != "" {
		b.WriteString("body:json {\n" + indent(op.Body, "  ") + "\n}\n\n")
	}

	if len(op.Captures) > 0 {
		pairs := make([]string, 0, len(op.Captures))
		for _, c := range op.Captures {
			pairs = append(pairs, fmt.Sprintf("[%q, %q]", c.Variable, c.Path))
		}
		b.WriteString("script:post-response {\n")
		b.WriteString("  // Keep the identifiers this response creates for the requests that follow.\n")
		b.WriteString("  if (res.status >= 200 && res.status < 300) {\n")
		b.WriteString("    const at = (path) => path.split(\".\").reduce((value, key) => (value == null ? value : value[key]), res.body);\n")
		b.WriteString("    [" + strings.Join(pairs, ", ") + "].forEach(([name, path]) => {\n")
		b.WriteString("      const value = at(path);\n")
		b.WriteString("      if (value != null) bru.setEnvVar(name, String(value));\n")
		b.WriteString("    });\n")
		b.WriteString("  }\n}\n\n")
	}

	b.WriteString("docs {\n" + indent(op.text(), "  ") + "\n}\n")
	return b.String()
}

// oneLine collapses whitespace, newlines included, so a value stays on the one
// line a .bru entry has.
func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// pairLine is one entry of a block: indented, and without a trailing space
// when the value is empty.
func pairLine(name, value string) string {
	if value = oneLine(value); value == "" {
		return "  " + name + ":"
	}
	return "  " + name + ": " + value
}

// indent prefixes every non-empty line of s.
func indent(s, prefix string) string {
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		if strings.TrimSpace(l) != "" {
			lines[i] = prefix + l
		} else {
			lines[i] = ""
		}
	}
	return strings.Join(lines, "\n")
}

// slug turns a tag such as "Cookies & Storage" into a directory name.
func slug(s string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(s) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
			dash = false
		default:
			if !dash && b.Len() > 0 {
				b.WriteByte('-')
			}
			dash = true
		}
	}
	return strings.TrimRight(b.String(), "-")
}

// sortedKeys lists the keys of a map in order.
func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
