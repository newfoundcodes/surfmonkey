package urlpolicy

import (
	"context"
	"testing"

	"github.com/newfoundcodes/surfmonkey/internal/config"
)

func BenchmarkCheck(b *testing.B) {
	p := New(config.Default().Security.URLPolicy).WithResolver(fakeResolver{"example.com": {"93.184.216.34"}})
	ctx := context.Background()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = p.Check(ctx, "https://example.com/some/path?q=1")
	}
}
