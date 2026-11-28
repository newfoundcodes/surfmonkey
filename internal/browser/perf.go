package browser

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/chromedp/cdproto/accessibility"
	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/cdproto/performance"
	"github.com/chromedp/cdproto/tracing"
)

// PerformanceMetrics bundles browser and page metrics.
type PerformanceMetrics struct {
	Metrics map[string]float64 `json:"metrics" doc:"Runtime metrics reported by the browser (Documents, Nodes, JSHeapUsedSize, LayoutCount, ...)."`
	Timing  *NavigationTiming  `json:"timing,omitempty" doc:"Navigation timing of the current document."`
	Memory  json.RawMessage    `json:"memory,omitempty" doc:"performance.memory when exposed by the browser."`
}

// Performance collects performance metrics.
func (p *Page) Performance(ctx context.Context) (*PerformanceMetrics, error) {
	out := &PerformanceMetrics{Metrics: map[string]float64{}}
	err := p.Do(ctx, 0, func(ctx context.Context) error {
		res, err := call(ctx, p, performance.GetMetrics, cdp.Empty{})
		if err != nil {
			return WrapError(CodeProtocol, err, "get metrics")
		}
		for _, m := range res.Metrics {
			if m != nil {
				out.Metrics[m.Name] = m.Value
			}
		}
		if t, err := p.timing(ctx); err == nil {
			out.Timing = t
		}
		if raw, err := p.callJS(ctx, "(function(){ const m = performance.memory; return m ? { jsHeapSizeLimit: m.jsHeapSizeLimit, totalJSHeapSize: m.totalJSHeapSize, usedJSHeapSize: m.usedJSHeapSize } : null; })", nil); err == nil && string(raw) != "null" {
			out.Memory = raw
		}
		return nil
	})
	return out, err
}

// TraceOptions configure a performance trace.
type TraceOptions struct {
	Categories  []string `json:"categories,omitempty" doc:"Trace categories. A sensible default set is used when empty."`
	Screenshots bool     `json:"screenshots,omitempty" doc:"Include filmstrip screenshots."`
	DurationMs  int      `json:"durationMs,omitempty" doc:"Automatically stop after this many milliseconds (synchronous trace)."`
}

var defaultTraceCategories = []string{
	"-*", "devtools.timeline", "v8.execute", "disabled-by-default-devtools.timeline", "disabled-by-default-devtools.timeline.frame",
	"toplevel", "blink.console", "blink.user_timing", "latencyInfo", "disabled-by-default-devtools.timeline.stack", "disabled-by-default-v8.cpu_profiler",
}

// StartTracing begins collecting a trace.
func (p *Page) StartTracing(ctx context.Context, o TraceOptions) error {
	return p.Do(ctx, 0, func(ctx context.Context) error {
		p.stateMu.Lock()
		if p.tracingActive {
			p.stateMu.Unlock()
			return NewError(CodeConflict, "a trace is already running")
		}
		p.tracingActive = true
		p.stateMu.Unlock()
		cats := o.Categories
		if len(cats) == 0 {
			cats = append([]string{}, defaultTraceCategories...)
		}
		if o.Screenshots {
			cats = append(cats, "disabled-by-default-devtools.screenshot")
		}
		p.evMu.Lock()
		p.traceChunks = nil
		p.traceDone = make(chan struct{})
		p.evMu.Unlock()
		params := tracing.StartParams{TransferMode: tracing.StartTransferModeReportEvents, TraceConfig: &tracing.TraceConfig{RecordMode: tracing.TraceConfigRecordModeRecordUntilFull, IncludedCategories: cats}}
		if _, err := call(ctx, p, tracing.Start, params); err != nil {
			p.stateMu.Lock()
			p.tracingActive = false
			p.stateMu.Unlock()
			if strings.Contains(err.Error(), "has already been started") {
				// The browser records one trace at a time, for all of its tabs.
				return WrapError(CodeConflict, err, "a trace is already running in this browser (tracing is shared by every tab)")
			}
			return WrapError(CodeProtocol, err, "start tracing")
		}
		return nil
	})
}

// StopTracing ends the trace and returns the collected events as a Chrome
// trace JSON document.
func (p *Page) StopTracing(ctx context.Context) ([]byte, error) {
	var out []byte
	err := p.Do(ctx, 0, func(ctx context.Context) error {
		p.stateMu.Lock()
		active := p.tracingActive
		p.tracingActive = false
		p.stateMu.Unlock()
		if !active {
			return NewError(CodeConflict, "no trace is running")
		}
		p.evMu.Lock()
		done := p.traceDone
		p.evMu.Unlock()
		if _, err := call(ctx, p, tracing.End, cdp.Empty{}); err != nil {
			return WrapError(CodeProtocol, err, "stop tracing")
		}
		if done != nil {
			select {
			case <-done:
			case <-ctx.Done():
				return waitErr(ctx, "trace data")
			case <-time.After(30 * time.Second):
				return NewError(CodeTimeout, "trace data did not arrive in time")
			}
		}
		p.evMu.Lock()
		chunks := p.traceChunks
		p.traceChunks = nil
		p.evMu.Unlock()
		doc := struct {
			TraceEvents []json.RawMessage `json:"traceEvents"`
			Metadata    map[string]any    `json:"metadata"`
		}{TraceEvents: chunks, Metadata: map[string]any{"source": "Surfmonkey", "url": p.CurrentURL(), "capturedAt": time.Now().UTC().Format(time.RFC3339)}}
		if doc.TraceEvents == nil {
			doc.TraceEvents = []json.RawMessage{}
		}
		b, err := json.Marshal(doc)
		if err != nil {
			return WrapError(CodeInternal, err, "encode trace")
		}
		out = b
		return nil
	})
	return out, err
}

// Trace records a trace for a fixed duration.
func (p *Page) Trace(ctx context.Context, o TraceOptions) ([]byte, error) {
	if o.DurationMs <= 0 {
		o.DurationMs = 3000
	}
	if max := p.engine.lim().MaxTracingDuration.Std(); max > 0 && time.Duration(o.DurationMs)*time.Millisecond > max {
		return nil, NewError(CodeInvalidArgument, "durationMs exceeds the maximum of %d", max.Milliseconds())
	}
	if err := p.StartTracing(ctx, o); err != nil {
		return nil, err
	}
	if err := sleepCtx(ctx, time.Duration(o.DurationMs)*time.Millisecond); err != nil {
		_, _ = p.StopTracing(context.Background())
		return nil, err
	}
	return p.StopTracing(ctx)
}

// AXNode is a serialized accessibility node.
type AXNode struct {
	ID          string            `json:"id" doc:"Node id."`
	Role        string            `json:"role,omitempty" doc:"ARIA role."`
	Name        string            `json:"name,omitempty" doc:"Accessible name."`
	Description string            `json:"description,omitempty" doc:"Accessible description."`
	Value       string            `json:"value,omitempty" doc:"Accessible value."`
	Ignored     bool              `json:"ignored,omitempty" doc:"Node is ignored by assistive technology."`
	Properties  map[string]any    `json:"properties,omitempty" doc:"ARIA properties and states."`
	ChildIDs    []string          `json:"childIds,omitempty" doc:"Child node ids."`
	ParentID    string            `json:"parentId,omitempty" doc:"Parent node id."`
	BackendNode int64             `json:"backendNodeId,omitempty" doc:"DOM backend node id."`
	Children    []*AXNode         `json:"children,omitempty" doc:"Nested children when a tree is requested."`
	Extra       map[string]string `json:"-"`
}

// AccessibilityTree returns the accessibility tree.
func (p *Page) AccessibilityTree(ctx context.Context, depth int, interestingOnly, nested bool) ([]*AXNode, error) {
	var out []*AXNode
	err := p.Do(ctx, 0, func(ctx context.Context) error {
		params := accessibility.GetFullAXTreeParams{}
		if depth > 0 {
			params.Depth = ptr(int64(depth))
		}
		res, err := call(ctx, p, accessibility.GetFullAXTree, params)
		if err != nil {
			return WrapError(CodeProtocol, err, "get accessibility tree")
		}
		nodes := make([]*AXNode, 0, len(res.Nodes))
		byID := map[string]*AXNode{}
		for _, n := range res.Nodes {
			if n == nil {
				continue
			}
			if interestingOnly && n.Ignored {
				continue
			}
			ax := &AXNode{ID: string(n.NodeID), Ignored: n.Ignored, ParentID: string(n.ParentID), BackendNode: int64(n.BackendDOMNodeID)}
			if n.Role != nil {
				ax.Role = axValueString([]byte(n.Role.Value))
			}
			if n.Name != nil {
				ax.Name = axValueString([]byte(n.Name.Value))
			}
			if n.Description != nil {
				ax.Description = axValueString([]byte(n.Description.Value))
			}
			if n.Value != nil {
				ax.Value = axValueString([]byte(n.Value.Value))
			}
			if len(n.Properties) > 0 {
				ax.Properties = map[string]any{}
				for _, prop := range n.Properties {
					if prop != nil && prop.Value != nil {
						var v any
						_ = json.Unmarshal([]byte(prop.Value.Value), &v)
						ax.Properties[string(prop.Name)] = v
					}
				}
			}
			for _, c := range n.ChildIDs {
				ax.ChildIDs = append(ax.ChildIDs, string(c))
			}
			if interestingOnly && ax.Role == "" && ax.Name == "" {
				continue
			}
			nodes = append(nodes, ax)
			byID[ax.ID] = ax
		}
		if !nested {
			out = nodes
			return nil
		}
		var roots []*AXNode
		for _, n := range nodes {
			parent, ok := byID[n.ParentID]
			if !ok || n.ParentID == "" {
				roots = append(roots, n)
				continue
			}
			parent.Children = append(parent.Children, n)
		}
		out = roots
		return nil
	})
	return out, err
}

func axValueString(v []byte) string {
	if len(v) == 0 {
		return ""
	}
	var s string
	if err := json.Unmarshal(v, &s); err == nil {
		return s
	}
	return string(v)
}

// RecordingOptions configure screen recording.
type RecordingOptions struct {
	MaxWidth   int  `json:"maxWidth,omitempty" doc:"Maximum frame width."`
	MaxHeight  int  `json:"maxHeight,omitempty" doc:"Maximum frame height."`
	FrameRate  int  `json:"frameRate,omitempty" doc:"Frames per second."`
	Audio      bool `json:"audio,omitempty" doc:"Capture audio when supported."`
	DurationMs int  `json:"durationMs,omitempty" doc:"Automatically stop after this many milliseconds (synchronous recording)."`
}

// StartRecording begins a screen recording (experimental protocol feature).
func (p *Page) StartRecording(ctx context.Context, o RecordingOptions) error {
	return p.Do(ctx, 0, func(ctx context.Context) error {
		p.stateMu.Lock()
		if p.recording {
			p.stateMu.Unlock()
			return NewError(CodeConflict, "a recording is already running")
		}
		p.stateMu.Unlock()
		params := page.StartScreenRecordingParams{MaxWidth: int64(o.MaxWidth), MaxHeight: int64(o.MaxHeight), FrameRate: int64(o.FrameRate), CaptureArea: page.StartScreenRecordingCaptureAreaTarget}
		if o.Audio {
			params.Audio = ptr(true)
		}
		res, err := call(ctx, p, page.StartScreenRecording, params)
		if err != nil {
			return WrapError(CodeUnsupported, err, "screen recording is not supported by this browser")
		}
		p.stateMu.Lock()
		p.recording = true
		p.recordingStream = res.Stream
		p.stateMu.Unlock()
		return nil
	})
}

// videoType names the container of a recording from its first bytes. Recent Chrome
// builds write MP4 (AV1) and older ones WebM, so the type is read from the data
// instead of assumed; anything that is not recognisable keeps the WebM label the API
// has always used.
func videoType(data []byte) (contentType, extension string) {
	switch {
	case len(data) >= 8 && string(data[4:8]) == "ftyp":
		return "video/mp4", "mp4"
	default:
		return "video/webm", "webm"
	}
}

// StopRecording ends the recording and returns the video (MP4 or WebM, as the
// browser wrote it).
func (p *Page) StopRecording(ctx context.Context) (*Capture, error) {
	var out *Capture
	err := p.Do(ctx, 0, func(ctx context.Context) error {
		p.stateMu.Lock()
		active := p.recording
		stream := p.recordingStream
		p.recording = false
		p.stateMu.Unlock()
		if !active {
			return NewError(CodeConflict, "no recording is running")
		}
		start := time.Now()
		res, err := call(ctx, p, page.StopScreenRecording, cdp.Empty{})
		if err != nil {
			return WrapError(CodeProtocol, err, "stop recording")
		}
		handle := res.Stream
		if handle == "" {
			handle = stream
		}
		var data []byte
		if handle != "" {
			data, err = p.readStream(ctx, handle)
			if err != nil {
				return err
			}
		}
		p.engine.Stats.BytesCaptured.Add(int64(len(data)))
		contentType, extension := videoType(data)
		out = &Capture{Data: data, ContentType: contentType, Extension: extension, Size: len(data), DurationMs: time.Since(start).Milliseconds()}
		out.URL, out.Title = p.urlAndTitle()
		return nil
	})
	return out, err
}

// Record captures a screen recording for a fixed duration.
func (p *Page) Record(ctx context.Context, o RecordingOptions) (*Capture, error) {
	if o.DurationMs <= 0 {
		o.DurationMs = 3000
	}
	if max := p.engine.lim().MaxRecordingDuration.Std(); max > 0 && time.Duration(o.DurationMs)*time.Millisecond > max {
		return nil, NewError(CodeInvalidArgument, "durationMs exceeds the maximum of %d", max.Milliseconds())
	}
	if err := p.StartRecording(ctx, o); err != nil {
		return nil, err
	}
	if err := sleepCtx(ctx, time.Duration(o.DurationMs)*time.Millisecond); err != nil {
		_, _ = p.StopRecording(context.Background())
		return nil, err
	}
	return p.StopRecording(ctx)
}
