package template_filters

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"mahresources/application_context"
	"mahresources/auth"
	"mahresources/models"
	"mahresources/shortcodes"
)

// fakeGalleryContext answers the statement itself and keeps the real logger.
type fakeGalleryContext struct {
	*application_context.MahresourcesContext
	timeout time.Duration
	list    func(context.Context) error
	calls   int
}

func (f *fakeGalleryContext) ListGalleryImagesForTemplate(ctx context.Context, _ shortcodes.GalleryRequest) ([]shortcodes.GalleryImage, int64, error) {
	f.calls++
	if f.list != nil {
		if err := f.list(ctx); err != nil {
			return nil, 0, err
		}
	}
	return []shortcodes.GalleryImage{{ID: 3, Name: "Beach", ContentType: "image/png"}}, 1, nil
}

func (f *fakeGalleryContext) MRQLQueryTimeout() time.Duration { return f.timeout }

var galleryOnGroup = shortcodes.MetaShortcodeContext{EntityType: "group", EntityID: 7}

func TestGalleryListerSpendsOneUnitUnderTheTimeout(t *testing.T) {
	appCtx, db := setupExecutorTestContext(t)
	f := &fakeGalleryContext{MahresourcesContext: appCtx, timeout: time.Minute, list: func(ctx context.Context) error {
		if d, ok := ctx.Deadline(); !ok || time.Until(d) > time.Minute {
			t.Error("the lookup runs without the MRQL timeout")
		}
		return nil
	}}
	reqCtx := WithEntityListers(shortcodes.WithQueryBudget(context.Background(), 1), f)
	out := shortcodes.Process(reqCtx, `[gallery][gallery default="Empty"]`, galleryOnGroup, nil, nil)
	if strings.Count(out, "data-lightbox-item") != 1 || !strings.Contains(out, "inline query budget exceeded (1 per page)") || strings.Contains(out, "Empty") {
		t.Fatalf("want one gallery and the budget marker, got %s", out)
	}
	if f.calls != 1 {
		t.Fatalf("a refused lookup must not run: %d calls", f.calls)
	}
	if rows := logRows(t, db, "mrql"); len(rows) != 1 {
		t.Fatalf("the exhausted budget is logged once, got %d rows", len(rows))
	}
}

func TestGalleryListerReportsFailures(t *testing.T) {
	appCtx, db := setupExecutorTestContext(t)
	f := &fakeGalleryContext{MahresourcesContext: appCtx, timeout: time.Millisecond, list: func(ctx context.Context) error {
		<-ctx.Done()
		return errors.New("driver: interrupted")
	}}
	render := func() string {
		return shortcodes.Process(WithEntityListers(context.Background(), f), `[gallery default="Empty"]`, galleryOnGroup, nil, nil)
	}
	if out := render(); !strings.Contains(out, "lookup timed out") || strings.Contains(out, "Empty") {
		t.Errorf("timeout: %s", out)
	}
	f.timeout, f.list = time.Minute, func(context.Context) error { return errors.New("boom") }
	if out := render(); !strings.Contains(out, "could not load images") || strings.Contains(out, "boom") || strings.Contains(out, "Empty") {
		t.Errorf("failure: %s", out)
	}
	if rows := logRows(t, db, "shortcode"); len(rows) != 2 || !strings.Contains(rows[0].Message+rows[1].Message, "boom") {
		t.Errorf("each failed lookup is logged with its error: %+v", rows)
	}
}

func TestGalleryListerRefusedLookupsSpendNothing(t *testing.T) {
	appCtx, db := setupExecutorTestContext(t)
	root := models.Group{Name: "scope root"}
	if err := db.Create(&root).Error; err != nil {
		t.Fatal(err)
	}
	principal := &auth.Principal{Role: models.RoleGuest, ScopeGroupID: &root.ID}
	for want, app := range map[string]*application_context.MahresourcesContext{
		"<!-- mr:gallery unavailable in this context -->": appCtx.WithMRQLPrincipal(context.Background(), principal),
		`<p class="gallery-shortcode__empty">None</p>`:    appCtx.WithPrincipal(principal),
	} {
		reqCtx := shortcodes.WithGalleryLister(shortcodes.WithQueryBudget(context.Background(), 1), BuildGalleryLister(app))
		got := shortcodes.Process(reqCtx, `[gallery default="None"]`, shortcodes.MetaShortcodeContext{EntityType: "group", EntityID: root.ID + 1}, nil, nil)
		if stats := shortcodes.QueryBudgetFrom(reqCtx).Stats(); got != want || stats.Executions != 0 {
			t.Errorf("got %q with %+v, want %q and no unit spent", got, stats, want)
		}
	}
	if rows := logRows(t, db, "shortcode"); len(rows) != 0 {
		t.Errorf("a refusal is not a failure: %+v", rows)
	}
}

func TestEntityListersTolerateAMissingContext(t *testing.T) {
	var typedNil *application_context.MahresourcesContext
	if BuildGalleryLister(nil) != nil || BuildGalleryLister(typedNil) != nil {
		t.Fatal("a missing context must give a nil lister")
	}
	appCtx, _ := setupExecutorTestContext(t)
	on := WithEntityListers(context.Background(), appCtx)
	for _, ctx := range []context.Context{WithoutEntityListers(on), WithEntityListers(on, typedNil)} {
		out := shortcodes.Process(ctx, "[relations][gallery]", galleryOnGroup, nil, nil)
		if out != "<!-- mr:relations unavailable in this context --><!-- mr:gallery unavailable in this context -->" {
			t.Errorf("got %q", out)
		}
	}
}
