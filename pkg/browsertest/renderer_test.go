package browsertest

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"
)

// A tab whose renderer dies never answers again. Unwatched, a wait on
// it ran out its deadline and blamed a page that would not answer (CI
// run 2898); watched, the death is reported as it happens, and a wait
// in progress ends then, naming it — and the death is that tab's alone:
// a tab opened from it keeps running, and is watched in its turn.
func TestARendererDeathEndsItsTabsWaitsAndSaysSo(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, `<!doctype html><title>doomed</title><p>here`)
	}))
	defer server.Close()

	var c collector
	first := NewBrowser(t, withFailures(c.add))
	second := NewTab(t, first)
	for _, tab := range []context.Context{first, second} {
		if err := chromedp.Run(tab, Open(server.URL)); err != nil {
			t.Fatal(err)
		}
	}
	deaths := func() []RendererGone {
		var got []RendererGone
		for _, f := range c.all() {
			if g, ok := errors.AsType[RendererGone](f); ok {
				got = append(got, g)
			}
		}
		return got
	}

	for i, tab := range []context.Context{first, second} {
		// Page.crash is never answered: the renderer that would answer
		// it is what it kills. The tab's context ending is what returns
		// it.
		crashed := make(chan error, 1)
		go func() { crashed <- chromedp.Run(tab, page.Crash()) }()

		start := time.Now()
		err := chromedp.Run(tab, Poll(`false`))
		if waited := time.Since(start); waited >= StepTimeout {
			t.Errorf("tab %d: the wait ran out its deadline (%s) rather than ending with the renderer", i, waited)
		}
		gone, ok := errors.AsType[RendererGone](err)
		if !ok {
			t.Fatalf("tab %d: the wait's error doesn't name the renderer's death: %v", i, err)
		}
		if gone.Status == "" {
			t.Errorf("tab %d: the death names no termination status: %#v", i, gone)
		}
		if !strings.Contains(err.Error(), "page: unread (its renderer died)") {
			t.Errorf("tab %d: the wait's page reads as something other than gone: %v", i, err)
		}
		var text string
		if err := chromedp.Run(tab, Text(`p`, &text)); !errors.Is(err, gone) {
			t.Errorf("tab %d: an act on the dead tab failed with %v, want its death", i, err)
		}
		select {
		case <-crashed:
		case <-time.After(StepTimeout):
			t.Errorf("tab %d: a call already sent to the dead tab is still waiting", i)
		}
		// Each death is reported once, by its own tab's watch.
		if got := deaths(); len(got) != i+1 || got[i] != gone {
			t.Errorf("tab %d: reported %v, want %d deaths, the last %v", i, c.all(), i+1, gone)
		}

		if i == 0 {
			if err := chromedp.Run(second, Text(`p`, &text)); err != nil || text != "here" {
				t.Fatalf("the first tab's death took the second with it: %q, %v", text, err)
			}
		}
	}
}
