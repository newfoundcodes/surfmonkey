package openapi

import "testing"

func BenchmarkSchemaGeneration(b *testing.B) {
	for i := 0; i < b.N; i++ {
		g := NewGenerator()
		g.SchemaOf(sample{})
	}
}

func BenchmarkSpecJSON(b *testing.B) {
	bld := NewBuilder(Info{Title: "T", Version: "1"}, problem{})
	for i := 0; i < 50; i++ {
		_ = bld.Add("POST", "/p/{id}/"+string(rune('a'+i%26))+string(rune('a'+i/26)), Op{ID: "op" + string(rune('a'+i%26)) + string(rune('a'+i/26)), Request: body{}, Responses: []Resp{{Status: 200, Body: result{}}}})
	}
	spec := bld.Finish()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := spec.JSON(); err != nil {
			b.Fatal(err)
		}
	}
}
