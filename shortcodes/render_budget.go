package shortcodes

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sync"
	"time"
)

// ErrRenderBudgetExceeded ends a render that went past its RenderBudget, its
// schema-work budget, or was cancelled. A cancelled render wraps the context's
// own error too, so errors.Is(err, context.Canceled) also holds.
var ErrRenderBudgetExceeded = errors.New("shortcode render budget exceeded")

// ErrQueryUnavailable is what a query executor returns when [mrql] may not run
// (the preview's MRQL opt-in is off). Handlers render it as an inert comment,
// never as "no match".
var ErrQueryUnavailable = errors.New("mrql queries are unavailable in this render")

// RenderBudget bounds one render: the bytes it may produce and the bytes of
// source (templates, partials, plugin output) it may parse. Zero means no limit.
type RenderBudget struct {
	OutputBytes       int
	ParsedSourceBytes int
}

type renderBudgetKey struct{}

// WithRenderBudget returns ctx carrying b. ProcessChecked enforces it: each
// top-level render gets its own meter, so the limits are per render.
func WithRenderBudget(ctx context.Context, b RenderBudget) context.Context {
	return context.WithValue(ctx, renderBudgetKey{}, b)
}

// RenderBudgetFrom returns the budget on ctx, if any.
func RenderBudgetFrom(ctx context.Context) (RenderBudget, bool) {
	if ctx == nil {
		return RenderBudget{}, false
	}
	b, ok := ctx.Value(renderBudgetKey{}).(RenderBudget)
	return b, ok
}

// Caps that apply only to a budgeted render (pages keep the unbounded parse).
const (
	budgetedTokenCap = 50_000 // shortcode tokens one parse may retain
	budgetedAttrCap  = 1_000  // attributes one token may carry
)

type renderMeterKey struct{}

// renderMeter is the live state of one render. It is sticky: once a limit is
// crossed or the context is done, err is set and every later check fails, so a
// handler that returns a plain string still ends the whole render. A nil
// *renderMeter is valid and checks nothing (handlers called directly).
type renderMeter struct {
	ctx     context.Context
	budget  RenderBudget
	cssMode bool
	*renderUsage
}

// renderUsage is shared by the markup and stylesheet views of a render meter.
type renderUsage struct {
	// now is the render's single clock reading, shared by every nested call.
	now time.Time
	// zones is the render's allowance of uncached tz= lookups.
	zones  *zoneLookups
	mu     sync.Mutex
	out    int64
	parsed int64
	steps  uint32
	err    error

	regexAllowance *RegexAllowance // matches= patterns, compiled once per render
	keyWork        int64           // bytes of MRQL cache-key construction
	attrs          int             // attribute map entries retained by token collection
	scratch        int64           // helper scratch bytes
	dividers       int             // branch and divider records
}

// maxScratchBytes is the helper scratch (origin arrays, remainder copies) one
// limited operation may allocate in total; maxDividerRecords the branch and
// divider records ([else], [elseif], empty ones included) it may collect.
const (
	maxScratchBytes   = 64 << 20
	maxDividerRecords = budgetedTokenCap
)

// chargeScratch reserves n bytes of helper scratch before it is allocated. Only
// a limited meter is capped; any meter stops when its context does.
func (m *renderMeter) chargeScratch(n int64) bool {
	if m == nil {
		return true
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.checkCtxLocked()
	if m.err != nil {
		return false
	}
	m.scratch += n
	if m.limited() && (n < 0 || m.scratch > maxScratchBytes) {
		m.failLocked(fmt.Errorf("%w: helper scratch exceeds %d bytes", ErrRenderBudgetExceeded, maxScratchBytes))
		return false
	}
	return true
}

// reserveDividers reserves n branch or divider records before they are
// appended (an empty [elseif] allocates a record and a map like any other).
func (m *renderMeter) reserveDividers(n int) bool {
	if m == nil {
		return true
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.checkCtxLocked()
	if m.err != nil {
		return false
	}
	m.dividers += n
	if m.limited() && m.dividers > maxDividerRecords {
		m.failLocked(fmt.Errorf("%w: more than %d [else]/[elseif] dividers", ErrRenderBudgetExceeded, maxDividerRecords))
		return false
	}
	return true
}

// budgetedAttrTotal is the attribute entries one limited parse may retain in
// total; budgetedAttrCap bounds a single token.
const budgetedAttrTotal = 100_000

// reserveAttrs reserves n attribute map entries before they are inserted. An
// unlimited meter (a page) reserves nothing.
func (m *renderMeter) reserveAttrs(n int) bool {
	if !m.limited() {
		return true
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.checkCtxLocked()
	if m.err != nil {
		return false
	}
	if m.attrs += n; m.attrs > budgetedAttrTotal {
		return false
	}
	return true
}

func meterFrom(ctx context.Context) *renderMeter {
	if ctx == nil {
		return nil
	}
	m, _ := ctx.Value(renderMeterKey{}).(*renderMeter)
	return m
}

func newRenderMeter(ctx context.Context) *renderMeter {
	b, _ := RenderBudgetFrom(ctx)
	cssMode := ctx != nil && ctx.Value(cssModeKey{}) != nil
	return &renderMeter{ctx: ctx, budget: b, cssMode: cssMode, renderUsage: &renderUsage{now: renderTimeFrom(ctx), zones: &zoneLookups{}}}
}

type renderTimeKey struct{}

// WithRenderTime fixes the clock a render's time formats (relative, age) read.
// Without it, or with a zero t, a render reads time.Now() once, when it
// starts. Tests use it; there is no production caller.
func WithRenderTime(ctx context.Context, t time.Time) context.Context {
	return context.WithValue(ctx, renderTimeKey{}, t)
}

func renderTimeFrom(ctx context.Context) time.Time {
	if ctx != nil {
		if t, ok := ctx.Value(renderTimeKey{}).(time.Time); ok {
			return t
		}
	}
	return time.Now()
}

// zoneLookups is this render's tz= allowance, nil for a meter built without
// one (each loadZone call then gets a fresh allowance of its own).
func (m *renderMeter) zoneLookups() *zoneLookups {
	if m == nil || m.renderUsage == nil {
		return nil
	}
	return m.zones
}

// renderNow is the instant this render started. A meter built without one (a
// lint pass, a directly called handler) reads the clock.
func (m *renderMeter) renderNow() time.Time {
	if m == nil || m.renderUsage == nil || m.now.IsZero() {
		return time.Now()
	}
	return m.now
}

// limited reports whether a byte budget applies (not just cancellation).
func (m *renderMeter) limited() bool {
	return m != nil && (m.budget.OutputBytes > 0 || m.budget.ParsedSourceBytes > 0)
}

func (m *renderMeter) failLocked(err error) {
	if m.err == nil {
		m.err = err
	}
}

// fail records err (wrapped as a budget error) unless one is already recorded.
func (m *renderMeter) fail(format string, args ...any) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.failLocked(fmt.Errorf("%w: %s", ErrRenderBudgetExceeded, fmt.Sprintf(format, args...)))
	m.mu.Unlock()
}

// failErr records err (wrapped as a budget error) keeping its own chain, so a
// cancellation that stopped a schema expansion still satisfies
// errors.Is(err, context.Canceled).
func (m *renderMeter) failErr(err error) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.failLocked(fmt.Errorf("%w: %w", ErrRenderBudgetExceeded, err))
	m.mu.Unlock()
}

// Err is the sticky error, nil while the render may continue.
func (m *renderMeter) Err() error {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.err
}

func (m *renderMeter) checkCtxLocked() {
	if m.err == nil && m.ctx != nil {
		if cerr := m.ctx.Err(); cerr != nil {
			m.err = fmt.Errorf("%w: %w", ErrRenderBudgetExceeded, cerr)
		}
	}
}

// alive reports whether the render may continue, checking the context.
func (m *renderMeter) alive() bool {
	if m == nil {
		return true
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.checkCtxLocked()
	return m.err == nil
}

// tick is the cheap per-iteration check for inner loops: it consults the
// context every 256th call and is otherwise a counter bump.
func (m *renderMeter) tick() bool {
	if m == nil {
		return true
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.steps++
	if m.steps&0xff == 0 {
		m.checkCtxLocked()
	}
	return m.err == nil
}

// chargeOut reserves n bytes of output before they are appended. n may be the
// result of caller arithmetic, so negative values are refused outright.
func (m *renderMeter) chargeOut(n int64) bool {
	if m == nil {
		return true
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.checkCtxLocked()
	if m.err != nil {
		return false
	}
	if n < 0 || n > math.MaxInt64-m.out {
		m.failLocked(fmt.Errorf("%w: output size overflow", ErrRenderBudgetExceeded))
		return false
	}
	m.out += n
	if lim := int64(m.budget.OutputBytes); lim > 0 && m.out > lim {
		m.failLocked(fmt.Errorf("%w: output exceeds %d bytes", ErrRenderBudgetExceeded, lim))
		return false
	}
	return true
}

// chargeParsed reserves n bytes of template source before it is parsed.
func (m *renderMeter) chargeParsed(n int64) bool {
	if m == nil {
		return true
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.checkCtxLocked()
	if m.err != nil {
		return false
	}
	if n < 0 || n > math.MaxInt64-m.parsed {
		m.failLocked(fmt.Errorf("%w: parsed source overflow", ErrRenderBudgetExceeded))
		return false
	}
	m.parsed += n
	if lim := int64(m.budget.ParsedSourceBytes); lim > 0 && m.parsed > lim {
		m.failLocked(fmt.Errorf("%w: parsed source exceeds %d bytes", ErrRenderBudgetExceeded, lim))
		return false
	}
	return true
}

// ProcessChecked is Process that reports a budget or cancellation stop. It
// enforces the RenderBudget on reqCtx (none means unlimited) and checks the
// context during parsing and expansion. On error the returned HTML is empty.
// A meter already on reqCtx (a nested top-level call) is shared, so one render
// is one budget.
func ProcessChecked(reqCtx context.Context, input string, ctx MetaShortcodeContext, renderer PluginRenderer, executor QueryExecutor) (string, error) {
	if reqCtx == nil {
		reqCtx = context.Background()
	}
	m := meterFrom(reqCtx)
	if m == nil {
		m = newRenderMeter(reqCtx)
		reqCtx = context.WithValue(reqCtx, renderMeterKey{}, m)
	}
	out := processWithDepth(reqCtx, input, ctx, renderer, executor, 0)
	if err := m.Err(); err != nil {
		return "", err
	}
	return out, nil
}

// admitParsed reports whether n more bytes of source would fit the parsed-source
// budget, without charging them: the caller is about to hand a built string to
// processWithDepth, which does the charging. Used to refuse an expansion before
// it is built.
func (m *renderMeter) admitParsed(n int64) bool {
	if m == nil {
		return true
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.checkCtxLocked()
	if m.err != nil {
		return false
	}
	if n < 0 || n > math.MaxInt64-m.parsed {
		m.failLocked(fmt.Errorf("%w: expanded size overflow", ErrRenderBudgetExceeded))
		return false
	}
	if lim := int64(m.budget.ParsedSourceBytes); lim > 0 && m.parsed+n > lim {
		m.failLocked(fmt.Errorf("%w: expansion of %d bytes exceeds the parsed source budget of %d", ErrRenderBudgetExceeded, n, lim))
		return false
	}
	return true
}

// QueryUnavailableError is ErrQueryUnavailable carrying the static check
// verdict for the query the executor declined to run, so the inert comment a
// handler renders tells the reader what the query would have done.
type QueryUnavailableError struct{ Verdict string }

func (e *QueryUnavailableError) Error() string { return ErrQueryUnavailable.Error() }
func (e *QueryUnavailableError) Unwrap() error { return ErrQueryUnavailable }

// NewQueryUnavailable builds the error an executor returns when MRQL may not
// run in this render. verdict is a short static-check summary (may be empty).
func NewQueryUnavailable(verdict string) error { return &QueryUnavailableError{Verdict: verdict} }

// unavailableComment renders the inert comment for an unavailable query. It
// never reads as "no match": handlers return it in place of the whole shortcode.
func unavailableComment(err error) string {
	msg := ErrQueryUnavailable.Error()
	var ue *QueryUnavailableError
	if errors.As(err, &ue) && ue.Verdict != "" {
		msg += ": " + ue.Verdict
	}
	return shortcodeComment(msg)
}

// MaxGeneratedShortcodeTokens is the most shortcode tokens (openers and
// closers) a model-written field may hold.
const MaxGeneratedShortcodeTokens = 2000

// ErrSourceLimit is wrapped by CheckGeneratedSource errors.
var ErrSourceLimit = errors.New("template source is over the generation limit")

// CheckGeneratedSource refuses model-written template or CSS text over maxBytes
// or holding more than MaxGeneratedShortcodeTokens shortcode tokens. It runs
// before lint, preview or submit parse anything: the token count stops at the
// limit instead of materializing every match.
func CheckGeneratedSource(content string, maxBytes int) error {
	if maxBytes > 0 && len(content) > maxBytes {
		return fmt.Errorf("%w: %d bytes exceeds the %d byte limit", ErrSourceLimit, len(content), maxBytes)
	}
	limit := MaxGeneratedShortcodeTokens + 1
	n := len(shortcodePattern.FindAllStringIndex(content, limit))
	if n < limit {
		n += len(closingTagPattern.FindAllStringIndex(content, limit-n))
	}
	if n > MaxGeneratedShortcodeTokens {
		return fmt.Errorf("%w: more than %d shortcode tokens", ErrSourceLimit, MaxGeneratedShortcodeTokens)
	}
	return nil
}

// chargeKey reserves the bytes of one MRQL cache key. Only a budgeted render
// is limited; any render stops when its context does.
func (m *renderMeter) chargeKey(n int64) bool {
	if m == nil {
		return true
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.checkCtxLocked()
	if m.err != nil {
		return false
	}
	m.keyWork += n
	if m.limited() && (n < 0 || m.keyWork > maxCacheKeyBytes) {
		m.failLocked(fmt.Errorf("%w: building MRQL cache keys exceeds %d bytes", ErrRenderBudgetExceeded, maxCacheKeyBytes))
		return false
	}
	return true
}
