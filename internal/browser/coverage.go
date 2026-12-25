package browser

import (
	"context"
	"encoding/json"
	"sort"
	"strings"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/css"
	"github.com/chromedp/cdproto/debugger"
	"github.com/chromedp/cdproto/dom"
	"github.com/chromedp/cdproto/heapprofiler"
	"github.com/chromedp/cdproto/profiler"
	"github.com/chromedp/cdproto/runtime"
)

// CoverageOptions configure coverage collection.
type CoverageOptions struct {
	JS            *bool `json:"js,omitempty" doc:"Collect JavaScript coverage (default true)."`
	CSS           *bool `json:"css,omitempty" doc:"Collect CSS coverage (default true)."`
	ResetOnStart  bool  `json:"resetOnStart,omitempty" doc:"Discard counts collected before start."`
	IncludeSource bool  `json:"includeSource,omitempty" doc:"Include script and stylesheet sources in the report."`
	CallCount     bool  `json:"callCount,omitempty" doc:"Collect precise call counts instead of binary coverage (JavaScript)."`
	Detailed      *bool `json:"detailed,omitempty" doc:"Block level JavaScript coverage (default true)."`
}

// CoverageRange is a covered or uncovered span.
type CoverageRange struct {
	Start int `json:"start" doc:"Start offset (inclusive)."`
	End   int `json:"end" doc:"End offset (exclusive)."`
	Count int `json:"count" doc:"Execution count (JavaScript) or 1 for used CSS rules."`
}

// CoverageEntry is one script or stylesheet.
type CoverageEntry struct {
	URL          string          `json:"url" doc:"Script or stylesheet URL (empty for inline resources)."`
	ID           string          `json:"id" doc:"Script or stylesheet id."`
	Type         string          `json:"type" doc:"js or css." enum:"js,css"`
	Length       int             `json:"length" doc:"Source length in characters."`
	UsedBytes    int             `json:"usedBytes" doc:"Characters covered by executed functions / used rules."`
	UnusedBytes  int             `json:"unusedBytes" doc:"Characters never executed / never used."`
	UsedPercent  float64         `json:"usedPercent" doc:"Covered share in percent."`
	Ranges       []CoverageRange `json:"ranges" doc:"Covered ranges (count > 0), sorted."`
	UnusedRanges []CoverageRange `json:"unusedRanges,omitempty" doc:"Uncovered ranges."`
	Source       string          `json:"source,omitempty" doc:"Source text (includeSource)."`
}

// CoverageReport is the outcome of a coverage run.
type CoverageReport struct {
	Entries     []CoverageEntry `json:"entries" doc:"Per resource coverage."`
	TotalBytes  int             `json:"totalBytes" doc:"Sum of resource lengths."`
	UsedBytes   int             `json:"usedBytes" doc:"Sum of covered characters."`
	UsedPercent float64         `json:"usedPercent" doc:"Overall covered share."`
	DurationMs  int64           `json:"durationMs" doc:"Time between start and stop."`
}

type coverageState struct {
	active      bool
	js, css     bool
	startedAt   time.Time
	includeSrc  bool
	styleSheets map[cdp.StyleSheetID]string // id -> url
}

// StartCoverage begins collecting JavaScript and CSS coverage.
func (p *Page) StartCoverage(ctx context.Context, o CoverageOptions) error {
	return p.Do(ctx, 0, func(ctx context.Context) (err error) {
		p.stateMu.Lock()
		if p.coverage.active {
			p.stateMu.Unlock()
			return NewError(CodeConflict, "coverage is already being collected")
		}
		p.coverage = coverageState{active: true, js: o.JS == nil || *o.JS, css: o.CSS == nil || *o.CSS, startedAt: time.Now(), includeSrc: o.IncludeSource, styleSheets: map[cdp.StyleSheetID]string{}}
		js, cssOn := p.coverage.js, p.coverage.css
		p.stateMu.Unlock()
		// A start that fails or runs out of time leaves nothing to stop.
		defer func() {
			if err != nil {
				p.stateMu.Lock()
				p.coverage = coverageState{}
				p.stateMu.Unlock()
			}
		}()
		if !js && !cssOn {
			return NewError(CodeInvalidArgument, "enable js or css coverage")
		}
		if js {
			if _, err := call(ctx, p, profiler.Enable, cdp.Empty{}); err != nil {
				return WrapError(CodeProtocol, err, "enable profiler")
			}
			if o.IncludeSource {
				if _, err := call(ctx, p, debugger.Enable, debugger.EnableParams{}); err != nil {
					return WrapError(CodeProtocol, err, "enable debugger")
				}
			}
			params := profiler.StartPreciseCoverageParams{CallCount: ptr(o.CallCount), Detailed: ptr(o.Detailed == nil || *o.Detailed), AllowTriggeredUpdates: ptr(false)}
			if _, err := call(ctx, p, profiler.StartPreciseCoverage, params); err != nil {
				return WrapError(CodeProtocol, err, "start js coverage")
			}
			if o.ResetOnStart {
				_, _ = call(ctx, p, profiler.TakePreciseCoverage, cdp.Empty{})
			}
		}
		if cssOn {
			if _, err := call(ctx, p, dom.Enable, dom.EnableParams{}); err != nil {
				return WrapError(CodeProtocol, err, "enable dom")
			}
			if _, err := call(ctx, p, css.Enable, cdp.Empty{}); err != nil {
				return WrapError(CodeProtocol, err, "enable css")
			}
			if _, err := call(ctx, p, css.StartRuleUsageTracking, cdp.Empty{}); err != nil {
				return WrapError(CodeProtocol, err, "start css coverage")
			}
		}
		return nil
	})
}

// onStyleSheetAdded remembers stylesheet URLs while coverage runs.
func (p *Page) onStyleSheetAdded(id cdp.StyleSheetID, url string) {
	p.stateMu.Lock()
	defer p.stateMu.Unlock()
	if p.coverage.active && p.coverage.styleSheets != nil {
		p.coverage.styleSheets[id] = url
	}
}

// StopCoverage ends collection and builds the report.
func (p *Page) StopCoverage(ctx context.Context) (*CoverageReport, error) {
	var report *CoverageReport
	err := p.Do(ctx, 0, func(ctx context.Context) error {
		p.stateMu.Lock()
		st := p.coverage
		p.coverage = coverageState{}
		p.stateMu.Unlock()
		if !st.active {
			return NewError(CodeConflict, "coverage is not being collected")
		}
		report = &CoverageReport{Entries: []CoverageEntry{}, DurationMs: time.Since(st.startedAt).Milliseconds()}
		if st.js {
			res, err := call(ctx, p, profiler.TakePreciseCoverage, cdp.Empty{})
			if err != nil {
				return WrapError(CodeProtocol, err, "take js coverage")
			}
			_, _ = call(ctx, p, profiler.StopPreciseCoverage, cdp.Empty{})
			_, _ = call(ctx, p, profiler.Disable, cdp.Empty{})
			if st.includeSrc {
				defer func() { _, _ = call(ctx, p, debugger.Disable, cdp.Empty{}) }()
			}
			for _, sc := range res.Result {
				if sc == nil {
					continue
				}
				url := sc.URL
				// Skip Surfmonkey's own helper evaluations.
				if url == "" && isHelperScript(sc) {
					continue
				}
				var source string
				length := 0
				if st.includeSrc {
					if src, err := call(ctx, p, debugger.GetScriptSource, debugger.GetScriptSourceParams{ScriptID: sc.ScriptID}); err == nil {
						source = src.ScriptSource
						length = len(source)
					} else {
						p.engine.log.Debug("script source unavailable", "script", sc.ScriptID, "url", url, "error", err)
					}
				}
				entry := CoverageEntry{URL: url, ID: string(sc.ScriptID), Type: "js", Length: length}
				var ranges []CoverageRange
				for _, fn := range sc.Functions {
					if fn == nil {
						continue
					}
					for _, r := range fn.Ranges {
						if r == nil {
							continue
						}
						ranges = append(ranges, CoverageRange{Start: int(r.StartOffset), End: int(r.EndOffset), Count: int(r.Count)})
						if int(r.EndOffset) > length {
							length = int(r.EndOffset)
						}
					}
				}
				entry.Length = length
				entry.Ranges, entry.UnusedRanges, entry.UsedBytes = flattenCoverage(ranges, length)
				entry.UnusedBytes = entry.Length - entry.UsedBytes
				if entry.Length > 0 {
					entry.UsedPercent = round1(float64(entry.UsedBytes) * 100 / float64(entry.Length))
				}
				if st.includeSrc {
					entry.Source = source
				}
				report.Entries = append(report.Entries, entry)
			}
		}
		if st.css {
			res, err := call(ctx, p, css.StopRuleUsageTracking, cdp.Empty{})
			if err != nil {
				return WrapError(CodeProtocol, err, "stop css coverage")
			}
			bySheet := map[cdp.StyleSheetID][]CoverageRange{}
			for _, u := range res.RuleUsage {
				if u == nil || !u.Used {
					continue
				}
				bySheet[u.StyleSheetID] = append(bySheet[u.StyleSheetID], CoverageRange{Start: int(u.StartOffset), End: int(u.EndOffset), Count: 1})
			}
			ids := make([]cdp.StyleSheetID, 0, len(st.styleSheets))
			for id := range st.styleSheets {
				ids = append(ids, id)
			}
			for id := range bySheet {
				if _, ok := st.styleSheets[id]; !ok {
					ids = append(ids, id)
				}
			}
			sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
			for _, id := range ids {
				text, err := call(ctx, p, css.GetStyleSheetText, css.GetStyleSheetTextParams{StyleSheetID: id})
				if err != nil {
					continue
				}
				entry := CoverageEntry{URL: st.styleSheets[id], ID: string(id), Type: "css", Length: len(text.Text)}
				entry.Ranges, entry.UnusedRanges, entry.UsedBytes = flattenCoverage(bySheet[id], entry.Length)
				entry.UnusedBytes = entry.Length - entry.UsedBytes
				if entry.Length > 0 {
					entry.UsedPercent = round1(float64(entry.UsedBytes) * 100 / float64(entry.Length))
				}
				if st.includeSrc {
					entry.Source = text.Text
				}
				report.Entries = append(report.Entries, entry)
			}
			_, _ = call(ctx, p, css.Disable, cdp.Empty{})
		}
		for _, e := range report.Entries {
			report.TotalBytes += e.Length
			report.UsedBytes += e.UsedBytes
		}
		if report.TotalBytes > 0 {
			report.UsedPercent = round1(float64(report.UsedBytes) * 100 / float64(report.TotalBytes))
		}
		return nil
	})
	return report, err
}

func round1(f float64) float64 { return float64(int64(f*10+0.5)) / 10 }

// isHelperScript recognises Surfmonkey's embedded helper evaluations by the
// function names of the shared prelude.
func isHelperScript(sc *profiler.ScriptCoverage) bool {
	for _, fn := range sc.Functions {
		if fn == nil {
			continue
		}
		switch fn.FunctionName {
		case "waitState", "runStep", "cssQuery", "textQuery", "roleQuery", "splitChain", "parseStep", "isVisible", "cssPath":
			return true
		}
	}
	return false
}

// flattenCoverage merges V8's nested ranges (inner ranges override outer
// ones) into disjoint covered and uncovered spans.
func flattenCoverage(ranges []CoverageRange, length int) ([]CoverageRange, []CoverageRange, int) {
	if length <= 0 {
		return []CoverageRange{}, nil, 0
	}
	// Smaller (inner) ranges must be applied after larger ones.
	sort.Slice(ranges, func(i, j int) bool {
		if ranges[i].Start != ranges[j].Start {
			return ranges[i].Start < ranges[j].Start
		}
		return ranges[i].End > ranges[j].End
	})
	// Paint counts onto an interval list with a sweep.
	bounds := map[int]struct{}{0: {}, length: {}}
	for _, r := range ranges {
		if r.Start < 0 {
			r.Start = 0
		}
		if r.End > length {
			r.End = length
		}
		bounds[r.Start] = struct{}{}
		bounds[r.End] = struct{}{}
	}
	points := make([]int, 0, len(bounds))
	for b := range bounds {
		points = append(points, b)
	}
	sort.Ints(points)
	counts := make([]int, len(points)-1)
	for i := range counts {
		counts[i] = -1
	}
	for _, r := range ranges {
		for i := 0; i < len(points)-1; i++ {
			if points[i] >= r.Start && points[i+1] <= r.End {
				counts[i] = r.Count
			}
		}
	}
	var covered, uncovered []CoverageRange
	used := 0
	add := func(list *[]CoverageRange, start, end, count int) {
		if n := len(*list); n > 0 && (*list)[n-1].End == start && (*list)[n-1].Count == count {
			(*list)[n-1].End = end
			return
		}
		*list = append(*list, CoverageRange{Start: start, End: end, Count: count})
	}
	for i := 0; i < len(points)-1; i++ {
		start, end := points[i], points[i+1]
		if end <= start {
			continue
		}
		c := counts[i]
		if c > 0 {
			add(&covered, start, end, c)
			used += end - start
		} else {
			add(&uncovered, start, end, 0)
		}
	}
	if covered == nil {
		covered = []CoverageRange{}
	}
	return covered, uncovered, used
}

// HeapSnapshotOptions configure a heap snapshot.
type HeapSnapshotOptions struct {
	CollectGarbage       *bool `json:"collectGarbage,omitempty" doc:"Run garbage collection first (default true)."`
	IncludeNumericValues bool  `json:"includeNumericValues,omitempty" doc:"Include numeric values in the snapshot."`
	ExposeInternals      bool  `json:"exposeInternals,omitempty" doc:"Include internal V8 objects."`
}

// HeapSnapshot captures a V8 heap snapshot (.heapsnapshot JSON loadable in
// Chrome DevTools) via streamed chunks.
func (p *Page) HeapSnapshot(ctx context.Context, o HeapSnapshotOptions) ([]byte, error) {
	var out []byte
	err := p.Do(ctx, 0, func(ctx context.Context) error {
		if _, err := call(ctx, p, heapprofiler.Enable, cdp.Empty{}); err != nil {
			return WrapError(CodeProtocol, err, "enable heap profiler")
		}
		defer func() { _, _ = call(ctx, p, heapprofiler.Disable, cdp.Empty{}) }()
		if o.CollectGarbage == nil || *o.CollectGarbage {
			_, _ = call(ctx, p, heapprofiler.CollectGarbage, cdp.Empty{})
		}
		p.evMu.Lock()
		p.heapChunks = nil
		p.heapCollecting = true
		p.evMu.Unlock()
		defer func() {
			p.evMu.Lock()
			p.heapCollecting = false
			p.heapChunks = nil
			p.evMu.Unlock()
		}()
		params := heapprofiler.TakeHeapSnapshotParams{ReportProgress: ptr(false), CaptureNumericValue: ptr(o.IncludeNumericValues), ExposeInternals: ptr(o.ExposeInternals)}
		if _, err := call(ctx, p, heapprofiler.TakeHeapSnapshot, params); err != nil {
			return WrapError(CodeProtocol, err, "take heap snapshot")
		}
		// Chunks are streamed as events and may still be in flight when the
		// command returns: wait until they form a complete JSON document.
		var joined string
		lastLen, idle := -1, 0
		for {
			p.evMu.Lock()
			n := len(p.heapChunks)
			chunks := p.heapChunks
			p.evMu.Unlock()
			if n != lastLen {
				lastLen, idle = n, 0
				var b strings.Builder
				for _, c := range chunks {
					b.WriteString(c)
				}
				joined = b.String()
				if json.Valid([]byte(joined)) {
					break
				}
			} else {
				idle++
				if idle > 100 { // ~2s without new chunks
					if joined == "" {
						return NewError(CodeInternal, "no heap snapshot data received")
					}
					return NewError(CodeInternal, "heap snapshot is incomplete")
				}
			}
			select {
			case <-ctx.Done():
				return waitErr(ctx, "heap snapshot")
			case <-time.After(20 * time.Millisecond):
			}
		}
		out = []byte(joined)
		return nil
	})
	return out, err
}

// HeapUsage reports JS heap sizes.
type HeapUsage struct {
	UsedBytes  float64 `json:"usedBytes" doc:"Used heap size in bytes."`
	TotalBytes float64 `json:"totalBytes" doc:"Allocated heap size in bytes."`
	Embedder   float64 `json:"embedderHeapUsedBytes,omitempty" doc:"Embedder heap (DOM) used bytes."`
	Backing    float64 `json:"backingStorageBytes,omitempty" doc:"Backing storage (array buffers) bytes."`
}

// HeapUsage returns the current heap statistics.
func (p *Page) HeapUsage(ctx context.Context) (*HeapUsage, error) {
	var out *HeapUsage
	err := p.Do(ctx, 0, func(ctx context.Context) error {
		res, err := call(ctx, p, runtime.GetHeapUsage, cdp.Empty{})
		if err != nil {
			return WrapError(CodeProtocol, err, "heap usage")
		}
		out = &HeapUsage{UsedBytes: res.UsedSize, TotalBytes: res.TotalSize, Embedder: res.EmbedderHeapUsedSize, Backing: res.BackingStorageSize}
		return nil
	})
	return out, err
}
