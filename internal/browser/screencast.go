package browser

import (
	"context"
	"strings"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/page"
)

// ScreencastOptions configure a live frame stream.
type ScreencastOptions struct {
	Format        string `json:"format,omitempty" doc:"Frame image format." enum:"jpeg,png" example:"jpeg"`
	Quality       int    `json:"quality,omitempty" doc:"JPEG quality 0-100 (default 70)."`
	MaxWidth      int    `json:"maxWidth,omitempty" doc:"Scale frames down to this width."`
	MaxHeight     int    `json:"maxHeight,omitempty" doc:"Scale frames down to this height."`
	EveryNthFrame int    `json:"everyNthFrame,omitempty" doc:"Send every n-th frame only (default 1)."`
}

// ScreencastFrame is one captured frame.
type ScreencastFrame struct {
	Seq              int64   `json:"seq" doc:"Frame counter within the stream."`
	Timestamp        float64 `json:"timestamp" doc:"Capture time as a Unix timestamp in seconds."`
	Data             []byte  `json:"-"`
	DataBase64       string  `json:"data" doc:"Frame image, base64 encoded."`
	Format           string  `json:"format" doc:"jpeg or png."`
	Width            int     `json:"width" doc:"Frame width in CSS pixels (viewport)."`
	Height           int     `json:"height" doc:"Frame height in CSS pixels."`
	DeviceWidth      int     `json:"deviceWidth" doc:"Device width."`
	DeviceHeight     int     `json:"deviceHeight" doc:"Device height."`
	PageScaleFactor  float64 `json:"pageScaleFactor" doc:"Page scale factor."`
	ScrollOffsetX    float64 `json:"scrollOffsetX" doc:"Horizontal scroll offset."`
	ScrollOffsetY    float64 `json:"scrollOffsetY" doc:"Vertical scroll offset."`
	ContentWidth     float64 `json:"contentWidth,omitempty" doc:"Document width."`
	ContentHeight    float64 `json:"contentHeight,omitempty" doc:"Document height."`
	DroppedSinceLast int     `json:"dropped,omitempty" doc:"Frames dropped before this one because the consumer was slow."`
}

type screencastState struct {
	frames chan ScreencastFrame
	acks   chan int64
	seq    int64
	drops  int
	format string
}

// StartScreencast starts streaming frames. The returned channel delivers
// frames until stop is called or the page closes; slow consumers lose
// frames rather than stalling the browser.
func (p *Page) StartScreencast(ctx context.Context, o ScreencastOptions) (<-chan ScreencastFrame, func(), error) {
	format := strings.ToLower(o.Format)
	switch format {
	case "", "jpeg", "jpg":
		format = "jpeg"
	case "png":
	default:
		return nil, nil, NewError(CodeInvalidArgument, "format must be jpeg or png")
	}
	quality := o.Quality
	if quality <= 0 {
		quality = 70
	}
	if quality > 100 {
		quality = 100
	}
	nth := o.EveryNthFrame
	if nth <= 0 {
		nth = 1
	}
	st := &screencastState{frames: make(chan ScreencastFrame, 8), acks: make(chan int64, 256), format: format}
	p.evMu.Lock()
	if p.screencast != nil {
		p.evMu.Unlock()
		return nil, nil, NewError(CodeConflict, "a screencast is already running for this page")
	}
	p.screencast = st
	p.evMu.Unlock()

	err := p.Do(ctx, 0, func(ctx context.Context) error {
		params := page.StartScreencastParams{Format: page.StartScreencastFormat(format), Quality: ptr(int64(quality)), EveryNthFrame: int64(nth)}
		if o.MaxWidth > 0 {
			params.MaxWidth = int64(o.MaxWidth)
		}
		if o.MaxHeight > 0 {
			params.MaxHeight = int64(o.MaxHeight)
		}
		if _, err := call(ctx, p, page.StartScreencast, params); err != nil {
			return WrapError(CodeProtocol, err, "start screencast")
		}
		return nil
	})
	if err != nil {
		p.evMu.Lock()
		p.screencast = nil
		p.evMu.Unlock()
		return nil, nil, err
	}
	// Chromium sends the next frame only after the previous one was
	// acknowledged, so acknowledge every frame, delivered or dropped.
	stopAck := make(chan struct{})
	go func() {
		for {
			select {
			case <-stopAck:
				return
			case id := <-st.acks:
				actx, cancel := context.WithTimeout(p.ctx, 5*time.Second)
				_, _ = call(actx, p, page.ScreencastFrameAck, page.ScreencastFrameAckParams{SessionID: id})
				cancel()
			}
		}
	}()
	var stopped bool
	stop := func() {
		p.evMu.Lock()
		if stopped {
			p.evMu.Unlock()
			return
		}
		stopped = true
		if p.screencast == st {
			p.screencast = nil
		}
		p.evMu.Unlock()
		close(stopAck)
		sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = p.Do(sctx, 0, func(ctx context.Context) error {
			_, _ = call(ctx, p, page.StopScreencast, cdp.Empty{})
			return nil
		})
		close(st.frames)
	}
	return st.frames, stop, nil
}

// onScreencastFrame queues a frame for the consumer. Callers hold evMu.
func (p *Page) onScreencastFrame(e *page.EventScreencastFrame, now time.Time) {
	st := p.screencast
	if st == nil {
		return
	}
	select {
	case st.acks <- e.SessionID:
	default:
	}
	st.seq++
	frame := ScreencastFrame{Seq: st.seq, Timestamp: float64(now.UnixNano()) / 1e9, Data: e.Data, Format: st.format, DroppedSinceLast: st.drops}
	if m := e.Metadata; m != nil {
		frame.Width, frame.Height = int(m.DeviceWidth), int(m.DeviceHeight)
		frame.DeviceWidth, frame.DeviceHeight = int(m.DeviceWidth), int(m.DeviceHeight)
		frame.PageScaleFactor = m.PageScaleFactor
		frame.ScrollOffsetX, frame.ScrollOffsetY = m.ScrollOffsetX, m.ScrollOffsetY
		frame.ContentWidth, frame.ContentHeight = m.DeviceWidth, m.DeviceHeight
		if m.Timestamp != 0 {
			frame.Timestamp = float64(m.Timestamp)
		}
	}
	select {
	case st.frames <- frame:
		st.drops = 0
	default:
		st.drops++
	}
}
