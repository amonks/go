package browsertest

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"

	"github.com/chromedp/cdproto/target"
	"github.com/chromedp/chromedp"
)

// A tab's renderer process can die under a test: on a loaded builder
// the kernel's OOM killer takes one — Chrome on Linux marks its
// renderers as the first to go — and a renderer can crash. Chrome says
// so on the tab's session (Target.targetCrashed, with how it ended),
// but chromedp doesn't listen, and a command sent to a dead tab is
// never answered. So every wait on the tab ran out its deadline, and
// the failure read as a page that would not answer ("page: unread (no
// answer)", CI run 2898) — as a page whose script never yields reads,
// which is a bug in the page. The watch tells the two apart: it reports
// the death through the tab's failure path as it happens, and ends the
// tab's context with the death as its cause, so a wait in progress ends
// then and says why, rather than at its deadline.
//
// A death is its tab's alone. A tab opened from it with NewTab has a
// renderer of its own and keeps running (apart), and what a wait reports
// is looked up by the tab it drives, as the guard is (guards), not read
// off whatever its context inherited.

// RendererGone is a tab whose renderer process died: Chrome's
// termination status for it ("crashed", "killed", "oom", "abnormal",
// …) and its error code — for a crash, the exit code or signal.
type RendererGone struct {
	Status    string
	ErrorCode int64
}

// Error makes a RendererGone the failure the watch reports, and the
// error a wait it ended returns.
func (r RendererGone) Error() string {
	s := fmt.Sprintf("browsertest: the tab's renderer process died (Chrome's termination status %q, code %d)", r.Status, r.ErrorCode)
	if r.Status == "killed" {
		s += ": a signal from outside the browser, on a builder most often the kernel's OOM killer"
	}
	return s
}

// watches maps each watched tab's target to the context it is driven
// under, which its renderer's death ends.
var watches sync.Map // target.ID → context.Context

// watchRenderer watches ctx's tab for its renderer's death. It returns
// the context the tab is driven under — ended, with the RendererGone as
// its cause, when the renderer dies, and otherwise with ctx — and the
// stop its cleanup runs before the tab closes. Once stop returns, the
// watch has reported all it ever will: a browser shutting down takes
// its renderers with it, and the teardown keeps the context it has
// always had.
func watchRenderer(t *testing.T, ctx context.Context, failed func(error)) (context.Context, func()) {
	if failed == nil {
		failed = func(err error) { t.Error(err) }
	}
	// The tab's session hears of other targets' deaths too: discovery
	// is browser-wide.
	tab := chromedp.FromContext(ctx).Target.TargetID
	ctx, cancel := context.WithCancelCause(ctx)
	watches.Store(tab, ctx)
	var mu sync.Mutex
	stopped := false
	chromedp.ListenTarget(ctx, func(event any) {
		crashed, ok := event.(*target.EventTargetCrashed)
		if !ok || crashed.TargetID != tab {
			return
		}
		// Held through the report, so stop is a barrier: a report
		// after it would land on a test that has ended.
		mu.Lock()
		defer mu.Unlock()
		if stopped {
			return
		}
		stopped = true
		gone := RendererGone{Status: crashed.Status, ErrorCode: crashed.ErrorCode}
		failed(gone)
		cancel(gone)
	})
	return ctx, func() {
		mu.Lock()
		stopped = true
		mu.Unlock()
		watches.Delete(tab)
	}
}

// watchOf is the context ctx's tab is driven under, or nil for a tab
// nothing watches.
func watchOf(ctx context.Context) context.Context {
	c := chromedp.FromContext(ctx)
	if c == nil || c.Target == nil {
		return nil
	}
	w, _ := watches.Load(c.Target.TargetID)
	watched, _ := w.(context.Context)
	return watched
}

// deathOf is the death of ctx's tab's renderer, if it has died.
func deathOf(ctx context.Context) (RendererGone, bool) {
	w := watchOf(ctx)
	if w == nil {
		return RendererGone{}, false
	}
	return errors.AsType[RendererGone](context.Cause(w))
}

// died is err, or the renderer's death where the tab ctx drives has
// died: a wait it ended sees only its context cancelled, which says
// nothing of why, and anything else the tab fails at after it is the
// death's doing too.
func died(ctx context.Context, err error) error {
	if gone, ok := deathOf(ctx); ok && err != nil {
		return gone
	}
	return err
}

// apart is ctx for a tab NewTab opens from it: its values, deadline and
// ending — the test's budget, a caller cancelling it to close the tab —
// all but a renderer's death, which ends the tab that renderer drew.
func apart(ctx context.Context) (context.Context, func()) {
	parent, cancel := context.WithCancelCause(context.WithoutCancel(ctx))
	release := func() { cancel(nil) }
	if deadline, ok := ctx.Deadline(); ok {
		var cancelDeadline context.CancelFunc
		parent, cancelDeadline = context.WithDeadline(parent, deadline)
		release = func() { cancelDeadline(); cancel(nil) }
	}
	stop := context.AfterFunc(ctx, func() {
		cause := context.Cause(ctx)
		if _, ok := errors.AsType[RendererGone](cause); !ok {
			cancel(cause)
		}
	})
	return parent, func() { stop(); release() }
}
