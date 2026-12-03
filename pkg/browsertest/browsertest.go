// Package browsertest drives headless Chrome for the repository's
// browser tests: locating a browser, launching it with budgets a busy
// CI builder can meet, putting the page's own console in the test log,
// and shutting it down before retrying transient profile cleanup failures.
//
// NewBrowser's browser reaches no host but localhost, 127.0.0.1 and ::1,
// so a suite cannot reach the live fleet: a page it serves may link to
// production, post to it, or be shown at a production URL by
// interception, and the requests that follow fail in the browser
// (net::ERR_NAME_NOT_RESOLVED) instead of arriving there. Every other
// name and address is refused alike — a *.localhost name, 127.0.0.2, a
// tailnet peer's address — so a suite serves from 127.0.0.1 or ::1. A
// test that needs a request to a real origin answered answers it with
// Answer. A suite that builds its own allocator gets none of this.
//
// Every page a suite loads runs under the fleet's policy, enforced —
// csp.Policy: the directives and the nonce script-src the proxy states
// for every page — and anything the policy refuses fails the test; see
// policy.go for how, and for what it costs a suite to answer requests
// itself. So does a page holding a form that asks before it submits
// (data-confirm) without pkg/confirm's gate, which would post it
// unasked; see gate.go.
//
// A suite's whole use of it is usually a launch, an open, and acts:
//
//	ctx := browsertest.NewBrowser(t)
//	err := chromedp.Run(ctx,
//		browsertest.Open(server.URL),
//		browsertest.Click(`#rows tr[data-id="7"] .edit`),
//		browsertest.Type("#title", "Renamed"),
//		browsertest.Poll(`document.querySelectorAll("#rows tr").length === 3`),
//	)
//
// The acts (act.go) are how a suite touches a page, in place of
// chromedp's node actions, which hold a node across round trips the page
// can swap it in; Open and Settled wait out a page's first refresh. See
// specs/pkg-browsertest.md for the flakes each answers.
//
// # Bound every waiting action
//
// The acts, Poll and Settled bound and name themselves. chromedp's own
// waiting actions — Navigate, and a raw gesture's events — retry until
// their context dies, and nothing else bounds them. An unbounded one
// therefore runs out the whole session budget and reports "context
// deadline exceeded" without saying which wait stalled, turning a fast,
// named failure into a slow, anonymous one that takes every later
// subtest down with it. Step is the fix: it caps one action at
// StepTimeout and names it in the error. An act inside a Step still
// reports its own reason.
//
// The bound goes inside the action rather than around the Run, because
// a Run on a derived context ties the browser target to that context —
// cancelling it at the end of the first step would close the page every
// later step needs.
//
// chromedp's in-page poll is bounded, but by its own separate 30s
// default rather than by anything here, its timeout names nothing — not
// the expression, not the page — and it can hang across a back/forward
// cache restore (see poll). Poll is the wait to use — the same bound,
// the expression in the error, the page's text after it. Where a poll
// must carry a result out, PollFunction with PollTimeout keeps at least
// the bound in step, on a page the test hasn't gone back to:
//
//	chromedp.PollFunction(expr, &result, browsertest.PollTimeout)
//
// # Budgets are ceilings, not costs
//
// Budget deliberately exceeds the sum of a test's steps. The step
// timeouts exist to name which step stalled; the session budget is only
// the backstop. Sizing the session to the sum inverts that, so the
// outer context expires first and every failure reports "context
// deadline exceeded" naming no wait at all — the exact shape Step
// exists to prevent.
//
// The launch allowances are loose for a related reason: the first
// Chromium launch on a fresh CI builder cold-reads ~300MB from a slow
// image device, long enough to outlast chromedp's own defaults
// (specs/ci.md § Chromium in the builder). NewBrowser pre-reads
// Chromium's install directory into the page cache first, under no
// deadline, and the timeouts backstop what the pre-read doesn't cover.
//
// # Clicking a measured coordinate
//
// Where a click must land on a coordinate rather than a node — a chart
// bar, a brushed range — ClickAt aims it at a fraction of an element's
// box. A gesture the acts don't cover, a drag, is raw input: compute
// each point in one evaluation as a whole pixel inside its target,
// scrollIntoView first, and assert document.elementFromPoint hits the
// target before dispatching. The builder draws a few pixels taller than
// a dev laptop, a click off the bottom of the viewport lands on nothing,
// and Chromium rounds a fractional coordinate into whichever pixel it
// likes.
package browsertest

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"
)

// Budget is the wall-clock allowance for a whole chromedp session, and
// StepTimeout the allowance for one Step or one PollTimeout'd poll
// within it. Both are deliberately loose; see the package doc on why
// tightening them buys nothing and costs a flaky main.
const (
	Budget      = 5 * time.Minute
	StepTimeout = 60 * time.Second
)

// PollTimeout pins an in-page poll to the same allowance Step gives a
// node query. Without it a poll carries chromedp's own 30s default,
// which drifts from StepTimeout the moment either moves.
var PollTimeout = chromedp.WithPollingTimeout(StepTimeout)

// BootTimeout is the allowance for a poll that spans a page's whole
// boot — fetching and compiling a wasm binary, then opening its
// storage — rather than one wait within a booted page. On a fresh CI
// builder that boot runs against an image disk that cold-reads at
// ~8MB/s, contended by every other package's builds, and a hermit
// open alone has outrun 30s there (CI runs 1345 and 1346) where it
// takes well under a second warm. StepTimeout sizes the one wait a
// booted page makes; a poll for "ready" is not that, and takes this
// instead. PollBootTimeout is its poll form, as PollTimeout is
// StepTimeout's.
const BootTimeout = 3 * time.Minute

var PollBootTimeout = chromedp.WithPollingTimeout(BootTimeout)

// launchTimeout is how long a headless Chrome gets to print its
// "DevTools listening on ws://..." line, and dialTimeout how long its
// DevTools socket then gets to accept chromedp's connection. Both back
// stop the page-cache pre-read: the system libraries Chromium also
// loads, and a busier builder than the one measured.
const (
	launchTimeout = 2 * time.Minute
	dialTimeout   = time.Minute
)

// loopbackOnly is the browser's host-resolver-rules: every host but
// these three fails to resolve, an address as much as a name. A suite serves its pages from loopback,
// and those pages name the live fleet — links to other apps, forms
// posting to them, and the favicon Chrome fetches from any origin a
// test steered it to by interception — so a browser that resolved them
// sent each from the test machine to production. Requests a test
// answers through CDP (Fetch.fulfillRequest) or merely observes
// (Network.requestWillBeSent) never reach the resolver, so both still
// work; the request fails here instead of arriving there.
const loopbackOnly = "MAP * ~NOTFOUND, EXCLUDE localhost, EXCLUDE 127.0.0.1, EXCLUDE ::1"

// DesktopPointer is the browser's blink-settings: a primary pointer that
// is fine and hovers, and nothing coarser available — a desktop with a
// mouse, whatever the machine has. Chrome otherwise reads hover and
// pointer from the host's input devices, so a page matched (hover: hover)
// on a laptop and (hover: none) on a builder with no mouse, and a suite
// asserting a desktop's gestures passed on one and failed on the other.
// Device emulation (chromedp.Emulate) still makes a phone a touch screen:
// touch emulation sets its own pointer over these. The settings apply as
// each page loads, and no more: touch emulation keeps its own copy of the
// host's pointer, so turning it off on a loaded page — every
// chromedp.EmulateViewport call does — brings the host's back until the
// next navigation. A test asserting a desktop's hover after a resize or a
// phone navigates after it. The numbers are Blink's: a fine pointer is 4,
// a hovering one 2. Exported for cmd/browse, whose desktop is this one.
const DesktopPointer = "primaryHoverType=2,availableHoverTypes=2,primaryPointerType=4,availablePointerTypes=4"

// disabledFeatures is chromedp's own list (DefaultExecAllocatorOptions
// sets the flag, and a later one replaces it rather than adding to it;
// TestDisabledFeaturesFollowChromedp holds the copy to chromedp's
// version) plus LocalNetworkAccessChecks. The guard fulfils every page from its
// own bytes (policy.go), and a fulfilled response carries no remote
// address, so Chrome cannot tell the page came from loopback and its
// Local Network Access checks refuse each request from it to another
// loopback origin — a suite's second server, its content host, a peer.
// Nothing but loopback resolves in this browser, so turning the checks
// off gives a guarded page what a page loaded from the network already
// had, and nothing more.
const disabledFeatures = "site-per-process,Translate,BlinkGenPropertyTrees,LocalNetworkAccessChecks"

// Option adjusts a browser NewBrowser is about to launch.
type Option func(*options)

type options struct {
	budget     time.Duration
	scrollbars bool
	webgl      bool
	// execPath overrides the browser RequireChrome would resolve. Only
	// the tests here set it, to exercise a launch that fails.
	execPath string
	// failed receives what the guard finds — what the script policy
	// refused, a page it never saw — in place of failing the test. Only
	// the tests here set it, to watch the guard at work.
	failed func(error)
}

// withExecPath points the launch at a given binary instead of the one
// on PATH. Unexported: a suite that needs a particular browser has an
// environment problem, not an API one.
func withExecPath(path string) Option {
	return func(o *options) { o.execPath = path }
}

// withFailures collects what the guard finds instead of failing the
// test. Unexported: a suite whose page the policy refuses has a page to
// fix.
func withFailures(collect func(error)) Option {
	return func(o *options) { o.failed = collect }
}

// WithBudget overrides Budget for one browser. Reach for it when a
// suite's work genuinely doesn't fit — a page that compiles wasm before
// it can be driven, a test that walks a dozen screens — not to buy
// headroom for a step that should have been bounded.
func WithBudget(d time.Duration) Option {
	return func(o *options) { o.budget = d }
}

// WithScrollbars keeps Chrome's scrollbars enabled. Use it for layout tests
// whose measurements must include the space classic scrollbars occupy;
// chromedp hides them by default.
func WithScrollbars() Option {
	return func(o *options) { o.scrollbars = true }
}

// WithSoftwareWebGL gives the page WebGL 2 drawn on the CPU. The launch
// disables the GPU — a CI builder has none — and Chrome no longer falls
// back to software WebGL unasked, so without this a page's
// getContext("webgl2") returns null.
//
// Which software renderer depends on the build: Google's Chrome carries
// its own (SwiftShader), but Linux distributions' Chromium need not —
// Alpine's, the CI builder's, has none — so on Linux the page draws
// through ANGLE's GL ES backend on Mesa's llvmpipe instead, which needs
// Mesa's gallium drivers and EGL installed (the builder image has them).
func WithSoftwareWebGL() Option {
	return func(o *options) { o.webgl = true }
}

// softwareWebGLFlags are the launch flags WithSoftwareWebGL adds.
func softwareWebGLFlags(goos string) []chromedp.ExecAllocatorOption {
	if goos == "linux" {
		return []chromedp.ExecAllocatorOption{
			chromedp.Flag("disable-gpu", false),
			chromedp.Flag("use-gl", "angle"),
			chromedp.Flag("use-angle", "gl-egl"),
			chromedp.Flag("ignore-gpu-blocklist", true),
		}
	}
	return []chromedp.ExecAllocatorOption{
		chromedp.Flag("use-angle", "swiftshader"),
		chromedp.Flag("enable-unsafe-swiftshader", true),
	}
}

// Step caps one action at StepTimeout and names it in any error, so a
// stalled wait reports "wait for the row: context deadline exceeded"
// instead of the same deadline with no subject. See the package doc.
func Step(what string, action chromedp.Action) chromedp.ActionFunc {
	return func(ctx context.Context) error {
		ctx, cancel := context.WithTimeout(ctx, StepTimeout)
		defer cancel()
		if err := action.Do(ctx); err != nil {
			return fmt.Errorf("%s: %w", what, died(ctx, err))
		}
		return nil
	}
}

// Poll waits, under the package's bounds, until expr holds in the page:
// every wait a test makes on the page's state. expr is a JavaScript
// expression over the page's globals; a promise it yields is awaited.
// A throw (or a rejection) counts as not yet — a wait restarted in a
// new document can land while its parser is still short of what expr
// reads, and a page replacing what expr reads can pass through moments
// it can't be read in — and a wait that runs out says what its final
// check threw. A stall names the expression that never held and shows
// the page as the wait gave up — its location and its visible text —
// because a poll's timeout says nothing about the state it timed out
// in, and a wait that stalls only on the builder is otherwise a guess
// at the desk: which of a test's dozen polls, on a page showing what.
func Poll(expr string) chromedp.Action {
	return poll(expr, StepTimeout)
}

// pageSnapshot is the page as a stall left it: its location, then its
// visible text with blank lines folded, cut at a size that keeps a
// test log readable.
const pageSnapshot = `(() => {
	const text = (document.body?.innerText ?? "").replace(/\n\s*\n+/g, "\n").trim();
	return location.href + "\n" + (text.length > 2000 ? text.slice(0, 2000) + "…" : text);
})()`

// poll is Poll with its bound exposed, so a test of the stall itself
// needn't wait out StepTimeout. The bound is the in-page one, which
// reports chromedp.ErrPollingTimeout, set a little inside the caller's
// own deadline as an act's is (within), so the wait says what never
// held rather than leaving a bare deadline to; a context bound a little
// beyond it is the backstop for a page that stops answering at all.
//
// A wait outlasts the page it started on. A poll runs in the page, so
// a document replaced while it runs — a redirect that lands after
// Navigate has returned, a page that moves itself on, a back navigation
// to a page the browser kept in its back/forward cache — takes the
// poll's evaluation with it, which Chrome fails. The wait is for the
// page the test is going to, so it starts again in the new document,
// inside the same bound — at once, so in a document its parser may not
// have finished, which is why a throw is a check that didn't hold (CI
// run 2660) — and the loop it left stops at its page's pagehide, so a
// cached page brought back later doesn't resume it.
//
// It is not chromedp.Poll. That one evaluates in the document chromedp
// believes current, after waiting for a DOM root chromedp learns only
// from DOM.documentUpdated; a page restored from the back/forward cache
// delivers that event before Page.frameNavigated, which replaces the
// frame chromedp just gave the root to with one that has none, and the
// poll then waits for a root that never comes, until its context dies
// (CI run 2658). Runtime.evaluate with no context named runs in the
// live document, which is where every act already runs.
func poll(expr string, timeout time.Duration) chromedp.Action {
	return chromedp.ActionFunc(func(ctx context.Context) error {
		deadline := within(ctx, timeout)
		ctx, cancel := context.WithTimeout(ctx, timeout+10*time.Second)
		defer cancel()
		err := fmt.Errorf("wait for %s: %w", expr, chromedp.ErrPollingTimeout)
		for {
			left := time.Until(deadline)
			if left < time.Millisecond {
				break
			}
			var outcome pollOutcome
			e := evaluate(ctx, pollScript(expr, left), &outcome)
			if documentReplaced(e) || (e == nil && outcome.Left) {
				continue
			}
			switch {
			case e != nil:
				err = fmt.Errorf("wait for %s: %w", expr, e)
			case outcome.Held:
				return nil
			case outcome.Thrown != nil:
				err = fmt.Errorf("wait for %s: %w (it last threw: %s)", expr, chromedp.ErrPollingTimeout, *outcome.Thrown)
			}
			break
		}
		// Read briefly: a page that cannot answer is itself the finding.
		return fmt.Errorf("%w%s", err, snapshot(ctx))
	})
}

// pollOutcome is what pollScript's promise settles to.
type pollOutcome struct {
	Held   bool    `json:"held"`
	Left   bool    `json:"left"`
	Thrown *string `json:"thrown,omitzero"`
}

// pollScript is the in-page wait for expr, up to timeout: a promise
// that settles once expr holds (a promise expr yields is awaited, as
// chromedp's poll awaits one), once the time is up — with what its
// final check threw, a throw being a check that didn't hold — or once
// the page hides, when the loop stops for good (see act.js's wait).
// expr is an argument's body at the script's top level, so it sees the
// page's globals and nothing of the wait's.
func pollScript(expr string, timeout time.Duration) string {
	return `((check, ms) => new Promise((done) => {
	const deadline = performance.now() + ms;
	let timer = 0;
	let over = false;
	const end = (outcome) => {
		if (over) return;
		over = true;
		clearTimeout(timer);
		removeEventListener("pagehide", left);
		done(outcome);
	};
	const left = () => end({ left: true });
	addEventListener("pagehide", left);
	let thrown;
	const look = async () => {
		let held = false;
		try {
			held = await check();
			thrown = undefined;
		} catch (e) {
			thrown = String(e?.message ?? e);
		}
		if (over) return;
		if (held) end({ held: true });
		else if (performance.now() >= deadline) end({ thrown });
		else timer = setTimeout(look, 16);
	};
	look();
}))(async () => (` + expr + `), ` + fmt.Sprint(timeout.Milliseconds()) + `)`
}

// documentReplaced says whether err is the page's document going away
// under a running evaluation, in each of the ways CDP says so.
func documentReplaced(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	for _, gone := range []string{
		"Inspected target navigated or closed",
		"Execution context was destroyed",
		"Cannot find context with specified id",
	} {
		if strings.Contains(msg, gone) {
			return true
		}
	}
	return false
}

// RequireChrome is FindChrome for a test: it fails the test if no
// browser is found — a missing browser is a broken environment, not a
// reason to quietly skip the coverage.
func RequireChrome(t *testing.T) string {
	t.Helper()
	path, err := FindChrome()
	if err != nil {
		t.Fatal(err)
	}
	return path
}

// chromeNames are the names FindChrome looks for on PATH, in order.
var chromeNames = []string{"google-chrome", "google-chrome-stable", "chromium", "chromium-browser"}

// FindChrome resolves a Chrome/Chromium binary on PATH and returns its
// real (symlink-resolved) path — the browser the suites launch, and
// the one cmd/browse drives.
//
// Symlink resolution is needed on macOS: invoking the binary inside
// Google Chrome.app via a symlink (a common dev shape) makes the
// dynamic loader walk `..` from the symlink's parent and die looking
// for Frameworks. Resolving the symlink hands Chrome its real path
// and Just Works. No-op on Linux.
func FindChrome() (string, error) {
	for _, candidate := range chromeNames {
		path, err := exec.LookPath(candidate)
		if err != nil {
			continue
		}
		if resolved, err := filepath.EvalSymlinks(path); err == nil {
			return resolved, nil
		}
		return path, nil
	}
	return "", fmt.Errorf("no Chrome/Chromium binary on PATH; expected one of: %s", strings.Join(chromeNames, ", "))
}

// warmChromeOnce guards the one pre-read of Chromium's install
// directory per test binary (see launchTimeout).
var warmChromeOnce sync.Once

// NewBrowser starts a headless Chrome via chromedp's ExecAllocator and
// returns a chromedp context attached to it, bounded by Budget. The
// returned context drives a single tab; open more with NewTab, which
// share the bound.
//
// All cleanup is registered with t.Cleanup. Ordering matters, and is
// why the user data dir is allocated before any cleanup is registered:
// t.Cleanup runs LIFO, so the graceful chromedp.Cancel fires while the
// allocator (and thus Chrome) is still alive, then the allocator cancel
// waits for the browser process. Profile cleanup then retries transient
// ENOTEMPTY from Chromium's final writes before t.TempDir removes its parent.
// Other filesystem failures and writes that outlast the retry budget fail
// the test; ordinary cleanup pays no delay.
func NewBrowser(t *testing.T, opts ...Option) context.Context {
	t.Helper()
	ctx, err := newBrowser(t, t.Cleanup, opts...)
	if err != nil {
		t.Fatal(err)
	}
	return ctx
}

// newBrowser is NewBrowser with its two hazards made testable: it
// returns the launch error instead of failing the test, and registers
// its teardown through cleanup rather than t.Cleanup directly, so a
// test can run that teardown itself and hold it to a deadline.
func newBrowser(t *testing.T, cleanup func(func()), opts ...Option) (context.Context, error) {
	t.Helper()
	cfg := options{budget: Budget}
	for _, opt := range opts {
		opt(&cfg)
	}
	chrome := cfg.execPath
	if chrome == "" {
		chrome = RequireChrome(t)
	}
	warmChromeOnce.Do(func() {
		dir, ok := chromeInstallDir(chrome)
		if !ok {
			t.Logf("no resources.pak beside %s; skipping the page-cache pre-read", chrome)
			return
		}
		start := time.Now()
		read := warmPageCache(dir)
		t.Logf("pre-read %.1fMB under %s into the page cache in %s", float64(read)/(1<<20), dir, time.Since(start).Round(time.Millisecond))
	})
	userDataDir := t.TempDir()
	cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), profileCleanupTimeout)
		defer cancel()
		if err := removeProfile(ctx, userDataDir, os.RemoveAll); err != nil {
			t.Errorf("Chrome profile cleanup: %v", err)
		}
	})
	flags := append(chromedp.DefaultExecAllocatorOptions[:],
		chromedp.ExecPath(chrome),
		chromedp.UserDataDir(userDataDir),
		chromedp.Flag("headless", "new"),
		chromedp.Flag("hide-scrollbars", !cfg.scrollbars),
		chromedp.Flag("disable-gpu", true),
		chromedp.Flag("no-sandbox", true),
		chromedp.Flag("host-resolver-rules", loopbackOnly),
		chromedp.Flag("blink-settings", DesktopPointer),
		chromedp.Flag("disable-features", disabledFeatures),
		chromedp.WSURLReadTimeout(launchTimeout),
	)
	if cfg.webgl {
		flags = append(flags, softwareWebGLFlags(goruntime.GOOS)...)
	}
	allocCtx, cancelAlloc := chromedp.NewExecAllocator(context.Background(), flags...)
	cleanup(cancelAlloc)
	ctx, cancelBrowser := chromedp.NewContext(allocCtx,
		chromedp.WithBrowserOption(chromedp.WithDialTimeout(dialTimeout)))
	ctx, cancelBudget := context.WithTimeout(ctx, cfg.budget)
	CaptureConsole(t, ctx)

	// Launch here rather than on the caller's first action, so a launch
	// failure is reported by the call whose job is launching instead of
	// arriving as a mystery on some later Navigate — and, the
	// load-bearing half, so the cleanup chain always has a browser to
	// close. chromedp seeds a browser context with a one-token
	// semaphore that its allocator takes on start and closes when the
	// process exits; on a context that never ran anything, the token is
	// there for the first waiter and the channel is never closed, so
	// the second waits forever. A suite that built a browser and then
	// failed its setup wedged in cleanup until the test binary's own
	// ten-minute timeout fired, blaming whatever test was running.
	if err := chromedp.Run(ctx); err != nil {
		// Take down the allocator (registered above) but not the browser
		// context: cancelling it is the second waiter on that token, and
		// there is no browser for it to wait on.
		cancelBudget()
		return nil, fmt.Errorf("launching %s: %w", chrome, err)
	}
	ctx, stopWatch := watchRenderer(t, ctx, cfg.failed)

	// The guard's stop runs after the browser has shut down, the
	// cleanups below being LIFO: by then no request is left to answer,
	// and every answer still in flight has returned before the test
	// ends.
	flushGuard, stopGuard, guardErr := guardTab(t, ctx, cfg.failed)
	if guardErr == nil {
		cleanup(stopGuard)
		guardErr = emulateTab(t, ctx)
	}
	cleanup(cancelBrowser)
	cleanup(cancelBudget)
	cleanup(func() {
		// Plain ctx-cancel signals Chrome to exit but doesn't wait for the
		// process to release its user-data dir. chromedp.Cancel does a
		// graceful Browser.close and blocks until the process actually
		// exits. WithoutCancel strips the budget's cancel so the wait isn't
		// bounded by an already-fired deadline, and the 10s cap bounds it.
		graceful, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		_ = chromedp.Cancel(graceful)
	})
	// Before the browser closes, which ends its renderers.
	cleanup(stopWatch)
	// Registered last, so it runs first: the page's last refusals are
	// read while there is still a page to read them from.
	if guardErr == nil {
		cleanup(flushGuard)
	}
	if guardErr != nil {
		return nil, guardErr
	}
	return ctx, nil
}

// NewTab opens another tab on the browser ctx drives and returns a
// context for it, with its own console capture, its own guard putting
// it under the script policy, and its own cleanup.
//
// It exists because chromedp's event listeners and the Fetch domain are
// per-target: a sibling made with chromedp.NewContext alone inherits
// the browser and the budget but neither the capture nor the guard, so
// its script errors go nowhere and its pages run with every script
// allowed.
func NewTab(t *testing.T, ctx context.Context) context.Context {
	t.Helper()
	// Opened apart from ctx's own renderer, whose death ends ctx's tab
	// and not this one.
	parent, release := apart(ctx)
	t.Cleanup(release)
	tab, cancelTab := chromedp.NewContext(parent)
	t.Cleanup(cancelTab)
	CaptureConsole(t, tab)
	if err := chromedp.Run(tab); err != nil {
		t.Fatalf("opening a tab: %v", err)
	}
	// Stopped before the tab closes (t.Cleanup is LIFO), which leaves
	// requests the closing tab still makes unanswered: nothing reads
	// them.
	// The tab reports where its browser does, which is the test's
	// failure unless a test here is watching.
	var failed func(error)
	if parent := guardOf(ctx); parent != nil {
		failed = parent.failed
	}
	tab, stopWatch := watchRenderer(t, tab, failed)
	t.Cleanup(stopWatch)
	flush, stop, err := guardTab(t, tab, failed)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(stop)
	t.Cleanup(flush)
	if err := emulateTab(t, tab); err != nil {
		t.Fatal(err)
	}
	return tab
}

// ThrottleEnv names the environment variable that slows every page a
// suite drives: its value is a CPU slowdown factor, which each tab
// applies to its renderer through CDP's Emulation.setCPUThrottlingRate.
// A suite that passes on a quick laptop and fails on a loaded CI builder
// is usually racing something the page does on its own clock — a first
// refresh, a debounce, a layout — and the builder is the slow machine
// that loses the race. Throttling makes the laptop that machine:
//
//	BROWSERTEST_CPU_THROTTLE=6 go test -run TestX -count=20 ./...
//
// is how a suite is shaken before it lands rather than on main. Unset,
// or 1, leaves the page at the machine's speed.
const ThrottleEnv = "BROWSERTEST_CPU_THROTTLE"

// throttle reads ThrottleEnv: the slowdown factor, or 1 for none.
func throttle() (float64, error) {
	v := os.Getenv(ThrottleEnv)
	if v == "" {
		return 1, nil
	}
	rate, err := strconv.ParseFloat(v, 64)
	if err != nil || rate < 1 {
		return 0, fmt.Errorf("%s=%q: want a slowdown factor of 1 or more", ThrottleEnv, v)
	}
	return rate, nil
}

// emulateTab sets what every tab a suite drives emulates: a focused
// window, and the CPU throttle ThrottleEnv asks for.
//
// A headless window has no focus to give: the page's document.hasFocus()
// is false and focus moves without the window's focus events, so a page
// that waits for focus — CodeMirror places its caret on one — behaves on
// a builder as it does in no person's browser, and as it sometimes does
// on a laptop (CI run 1193). Focus emulation gives every tab the focused
// window a person's tab has.
func emulateTab(t *testing.T, ctx context.Context) error {
	rate, err := throttle()
	if err != nil {
		return err
	}
	actions := []chromedp.Action{emulation.SetFocusEmulationEnabled(true)}
	if rate > 1 {
		t.Logf("browsertest: pages run at 1/%g of the CPU (%s)", rate, ThrottleEnv)
		actions = append(actions, emulation.SetCPUThrottlingRate(rate))
	}
	if err := chromedp.Run(ctx, actions...); err != nil {
		return fmt.Errorf("emulating a focused window: %w", err)
	}
	return nil
}

// CaptureConsole routes console.log/warn/error and uncaught exceptions
// on ctx's target to t.Log. NewBrowser and NewTab call it; call it
// yourself only on a context you built by hand. It is per-target, not
// per-browser — that is what NewTab is for.
//
// A flake that originates in the page — a script error, a fetch
// failure, an unhandledrejection — is otherwise invisible to the test
// driver, and shows up only as the layout assertion it broke. The
// listener's goroutine exits when ctx is cancelled, during NewBrowser's
// cleanup chain. The mutex serialises the t.Log calls, because chromedp
// dispatches events from several goroutines.
func CaptureConsole(t *testing.T, ctx context.Context) {
	t.Helper()
	var mu sync.Mutex
	chromedp.ListenTarget(ctx, func(event any) {
		switch event := event.(type) {
		case *runtime.EventConsoleAPICalled:
			mu.Lock()
			defer mu.Unlock()
			parts := make([]string, 0, len(event.Args))
			for _, argument := range event.Args {
				if len(argument.Value) > 0 {
					parts = append(parts, string(argument.Value))
				} else if argument.Description != "" {
					parts = append(parts, argument.Description)
				}
			}
			t.Logf("browser console.%s: %s", event.Type, strings.Join(parts, " "))
		case *runtime.EventExceptionThrown:
			mu.Lock()
			defer mu.Unlock()
			details := event.ExceptionDetails
			if details == nil {
				return
			}
			message := details.Text
			if details.Exception != nil && details.Exception.Description != "" {
				message = details.Exception.Description
			}
			t.Logf("browser exception: %s", message)
		}
	})
}

// chromeInstallDir returns the directory the resolved Chrome binary
// lives in, if it looks like a Chrome install directory: resources.pak
// sits beside every Linux Chrome and Chromium binary. The check keeps
// the pre-read off a shared bin directory that a wrapper script might
// resolve into (and off macOS's near-empty Contents/MacOS), where it
// would read a lot and warm nothing.
func chromeInstallDir(chrome string) (string, bool) {
	dir := filepath.Dir(chrome)
	if _, err := os.Stat(filepath.Join(dir, "resources.pak")); err != nil {
		return "", false
	}
	return dir, true
}

// warmPageCache reads every regular file under dir so the kernel's page
// cache holds it, and returns the bytes read. Symlinks are skipped —
// Alpine's install directory aliases its 282MB binary as chrome, and
// the file behind a symlink is read as itself if it lives here — as
// are unreadable entries and a missing dir: a warm-up is best-effort
// by design, never a reason to fail a test.
func warmPageCache(dir string) (read int64) {
	_ = filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || !entry.Type().IsRegular() {
			return nil
		}
		file, err := os.Open(path)
		if err != nil {
			return nil
		}
		defer file.Close()
		n, _ := io.Copy(io.Discard, file)
		read += n
		return nil
	})
	return read
}

// StageWasmExec copies $GOROOT's wasm_exec.js into dst, for a suite
// serving a Go-wasm page to the browser. Looks under lib/wasm/ (Go
// 1.24+) and falls back to misc/wasm/ for older toolchains. Fails the
// test on any error.
func StageWasmExec(t *testing.T, dst string) {
	t.Helper()
	out, err := exec.Command("go", "env", "GOROOT").Output()
	if err != nil {
		t.Fatalf("go env GOROOT: %v", err)
	}
	goroot := strings.TrimRight(string(out), "\r\n")
	for _, rel := range []string{"lib/wasm/wasm_exec.js", "misc/wasm/wasm_exec.js"} {
		src := filepath.Join(goroot, rel)
		source, err := os.Open(src)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			t.Fatalf("opening %s: %v", src, err)
		}
		defer source.Close()
		destination, err := os.Create(filepath.Join(dst, "wasm_exec.js"))
		if err != nil {
			t.Fatalf("creating wasm_exec.js: %v", err)
		}
		defer destination.Close()
		if _, err := io.Copy(destination, source); err != nil {
			t.Fatalf("copying wasm_exec.js: %v", err)
		}
		return
	}
	t.Fatalf("wasm_exec.js not found under $GOROOT/lib/wasm or $GOROOT/misc/wasm (GOROOT=%s)", goroot)
}
