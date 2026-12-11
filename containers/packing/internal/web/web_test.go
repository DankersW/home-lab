package web_test

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/DankersW/home-lab/containers/packing/internal/store"
	"github.com/DankersW/home-lab/containers/packing/internal/web"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type client struct {
	t       *testing.T
	handler http.Handler
	store   *store.Store
}

func newClient(t *testing.T, requireAuth bool) *client {
	t.Helper()
	s, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "packing.db"))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, s.Close()) })
	server, err := web.New(s, slog.New(slog.NewTextHandler(io.Discard, nil)), requireAuth)
	require.NoError(t, err)
	return &client{t: t, handler: server.Handler(), store: s}
}

func (c *client) do(method, path string, form url.Values) *httptest.ResponseRecorder {
	c.t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	req.Header.Set("Cf-Access-Authenticated-User-Email", "someone@example.com")
	rec := httptest.NewRecorder()
	c.handler.ServeHTTP(rec, req)
	return rec
}

func (c *client) createTrip(form url.Values) int64 {
	c.t.Helper()
	rec := c.do(http.MethodPost, "/trips", form)
	require.Equal(c.t, http.StatusSeeOther, rec.Code, rec.Body.String())
	match := regexp.MustCompile(`^/trips/(\d+)$`).FindStringSubmatch(rec.Header().Get("Location"))
	require.NotNil(c.t, match, rec.Header().Get("Location"))
	trips, err := c.store.ListTrips(context.Background())
	require.NoError(c.t, err)
	return trips[len(trips)-1].ID
}

func (c *client) trip(id int64) store.Trip {
	c.t.Helper()
	trip, err := c.store.GetTrip(context.Background(), id)
	require.NoError(c.t, err)
	return trip
}

func (c *client) createPreset(parentID int64, name string, itemNames ...string) int64 {
	c.t.Helper()
	ctx := context.Background()
	id, err := c.store.CreatePreset(ctx, parentID, name, "tent")
	require.NoError(c.t, err)
	for _, itemName := range itemNames {
		require.NoError(c.t, c.store.AddPresetItem(ctx, id, store.Item{Name: itemName}))
	}
	return id
}

func vacationForm(presetIDs ...int64) url.Values {
	form := url.Values{
		"name": {"Vacation X"}, "destination": {"Lisbon"}, "icon": {"island"},
		"start": {"2026-07-12"}, "end": {"2026-07-26"},
	}
	for _, id := range presetIDs {
		form.Add("preset", itoa(id))
	}
	return form
}

func TestTripFlow(t *testing.T) {
	c := newClient(t, true)
	basics := c.createPreset(0, "Basics", "Passport / ID", "Wallet")
	clothes := c.createPreset(0, "Clothes", "Socks")
	climbing := c.createPreset(0, "Climbing", "Climbing shoes")
	tripID := c.createTrip(vacationForm(basics, clothes))
	trip := c.trip(tripID)
	require.Len(t, trip.Sections, 2)
	assert.Equal(t, "Basics", trip.Sections[0].Name)
	assert.Equal(t, "island", trip.Icon)

	page := c.do(http.MethodGet, "/trips/"+itoa(tripID), nil)
	require.Equal(t, http.StatusOK, page.Code)
	assert.Contains(t, page.Body.String(), "Vacation X")
	assert.Contains(t, page.Body.String(), "Passport / ID")

	body := c.do(http.MethodPost, "/trips/"+itoa(tripID)+"/presets", url.Values{"preset": {itoa(climbing)}})
	require.Equal(t, http.StatusOK, body.Code)
	assert.Contains(t, body.Body.String(), `id="trip-body"`)
	assert.Contains(t, body.Body.String(), "Climbing shoes")

	item := c.trip(tripID).Sections[0].Items[0]
	packed := c.do(http.MethodPost, "/trips/"+itoa(tripID)+"/items/"+itoa(item.ID)+"/packed", url.Values{"packed": {"true"}})
	require.Equal(t, http.StatusOK, packed.Code)
	assert.Equal(t, 1, c.trip(tripID).Packed)

	unpacked := c.do(http.MethodPost, "/trips/"+itoa(tripID)+"/items/"+itoa(item.ID)+"/packed", url.Values{})
	require.Equal(t, http.StatusOK, unpacked.Code)
	assert.Equal(t, 0, c.trip(tripID).Packed)

	deleted := c.do(http.MethodPost, "/trips/"+itoa(tripID)+"/items/"+itoa(item.ID)+"/delete", url.Values{})
	require.Equal(t, http.StatusOK, deleted.Code)
	assert.Contains(t, deleted.Body.String(), `hx-swap-oob="true"`)
	assert.Contains(t, deleted.Body.String(), "Undo")
	totalAfterDelete := c.trip(tripID).Total

	sectionID := c.trip(tripID).Sections[0].ID
	undo := c.do(http.MethodPost, "/trips/"+itoa(tripID)+"/sections/"+itoa(sectionID)+"/items", url.Values{
		"name": {item.Name}, "quantity": {"0"}, "person": {""}, "packed": {"false"}, "position": {itoa(int64(item.Position))},
	})
	require.Equal(t, http.StatusOK, undo.Code)
	restored := c.trip(tripID)
	assert.Equal(t, totalAfterDelete+1, restored.Total)
	assert.Equal(t, item.Name, restored.Sections[0].Items[0].Name)

	clone := c.do(http.MethodGet, "/trips/new?from="+itoa(tripID), nil)
	require.Equal(t, http.StatusOK, clone.Code)
	assert.Contains(t, clone.Body.String(), "New trip from Vacation X")

	removed := c.do(http.MethodPost, "/trips/"+itoa(tripID)+"/delete", url.Values{})
	require.Equal(t, http.StatusSeeOther, removed.Code)
	assert.Equal(t, http.StatusNotFound, c.do(http.MethodGet, "/trips/"+itoa(tripID), nil).Code)
}

func TestHomeSplitsUpcomingAndPast(t *testing.T) {
	c := newClient(t, true)
	past := vacationForm()
	past.Set("name", "Old trip")
	past.Set("start", "2020-01-01")
	past.Set("end", "2020-01-05")
	c.createTrip(past)
	future := vacationForm()
	future.Set("start", "2099-01-01")
	future.Set("end", "2099-01-05")
	c.createTrip(future)

	home := c.do(http.MethodGet, "/", nil).Body.String()

	upcomingAt := strings.Index(home, "Upcoming")
	pastAt := strings.Index(home, ">Past<")
	require.Positive(t, upcomingAt)
	require.Positive(t, pastAt)
	assert.Less(t, strings.Index(home, "Vacation X"), pastAt)
	assert.Greater(t, strings.Index(home, "Old trip"), pastAt)
}

func TestValidationErrors(t *testing.T) {
	c := newClient(t, true)
	c.createPreset(0, "Climbing")
	tripID := c.createTrip(vacationForm(c.createPreset(0, "Basics", "Wallet")))
	sectionID := c.trip(tripID).Sections[0].ID

	tests := []struct {
		name       string
		path       string
		form       url.Values
		wantStatus int
		wantBody   string
	}{
		{"trip ends before it starts", "/trips",
			url.Values{"name": {"Bad"}, "start": {"2026-07-12"}, "end": {"2026-07-01"}},
			http.StatusUnprocessableEntity, "can&#39;t end before it starts"},
		{"item without name", "/trips/" + itoa(tripID) + "/sections/" + itoa(sectionID) + "/items",
			url.Values{"name": {"  "}}, http.StatusUnprocessableEntity, "Give the item a name."},
		{"quantity not a number", "/trips/" + itoa(tripID) + "/sections/" + itoa(sectionID) + "/items",
			url.Values{"name": {"Socks"}, "quantity": {"lots"}}, http.StatusUnprocessableEntity, "Quantity must be a number."},
		{"no presets picked", "/trips/" + itoa(tripID) + "/presets",
			url.Values{}, http.StatusUnprocessableEntity, "Pick at least one preset."},
		{"duplicate preset", "/presets",
			url.Values{"name": {"CLIMBING"}}, http.StatusUnprocessableEntity, "already exists"},
		{"unknown trip", "/trips/999/sections", url.Values{"name": {"x"}}, http.StatusNotFound, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := c.do(http.MethodPost, tt.path, tt.form)
			assert.Equal(t, tt.wantStatus, rec.Code)
			assert.Contains(t, rec.Body.String(), tt.wantBody)
		})
	}
}

func TestPresetEditing(t *testing.T) {
	c := newClient(t, true)
	created := c.do(http.MethodPost, "/presets", url.Values{"name": {"Camping"}})
	require.Equal(t, http.StatusSeeOther, created.Code)
	presetPath := created.Header().Get("Location")

	added := c.do(http.MethodPost, presetPath+"/items", url.Values{"name": {"Tent"}, "quantity": {"2"}, "person": {"Kid"}})
	require.Equal(t, http.StatusOK, added.Code)
	assert.Contains(t, added.Body.String(), `id="preset-items"`)
	assert.Contains(t, added.Body.String(), "×2")
	assert.Contains(t, added.Body.String(), "Kid")

	saved := c.do(http.MethodPost, presetPath, url.Values{"name": {"Camping trip"}, "icon": {"tent"}})
	require.Equal(t, http.StatusSeeOther, saved.Code)
	page := c.do(http.MethodGet, presetPath, nil)
	assert.Contains(t, page.Body.String(), "Camping trip")
}

func TestSubPresets(t *testing.T) {
	c := newClient(t, true)
	climbingPath := "/presets/" + itoa(c.createPreset(0, "Climbing", "Harness"))

	created := c.do(http.MethodPost, climbingPath+"/subpresets", url.Values{"name": {"Outdoor"}})
	require.Equal(t, http.StatusSeeOther, created.Code, created.Body.String())
	outdoorPath := created.Header().Get("Location")
	outdoorID := strings.TrimPrefix(outdoorPath, "/presets/")
	require.Equal(t, http.StatusOK, c.do(http.MethodPost, outdoorPath+"/items", url.Values{"name": {"Guidebook"}}).Code)

	duplicate := c.do(http.MethodPost, climbingPath+"/subpresets", url.Values{"name": {"outdoor"}})
	assert.Equal(t, http.StatusUnprocessableEntity, duplicate.Code)
	assert.Contains(t, duplicate.Body.String(), "already exists")

	parentPage := c.do(http.MethodGet, climbingPath, nil).Body.String()
	assert.Contains(t, parentPage, `href="`+outdoorPath+`"`)
	assert.Contains(t, c.do(http.MethodGet, outdoorPath, nil).Body.String(), `href="`+climbingPath+`"`)

	saved := c.do(http.MethodPost, outdoorPath, url.Values{"name": {"Outdoor"}, "icon": {"mountains"}})
	require.Equal(t, http.StatusSeeOther, saved.Code)
	assert.Equal(t, climbingPath, saved.Header().Get("Location"), "a saved sub-preset returns to its parent")

	form := c.do(http.MethodGet, "/trips/new", nil).Body.String()
	assert.Contains(t, form, `class="sub-picks"`)
	assert.Contains(t, form, `name="preset" value="`+outdoorID+`"`)

	tripForm := vacationForm()
	tripForm.Set("preset", outdoorID)
	trip := c.trip(c.createTrip(tripForm))
	require.Len(t, trip.Sections, 1, "a sub-preset merges into its parent's section")
	section := trip.Sections[0]
	assert.Equal(t, "Climbing", section.Name)
	assert.Equal(t, "Guidebook", section.Items[len(section.Items)-1].Name)
}

func TestAccessAndOrigin(t *testing.T) {
	c := newClient(t, true)

	noHeader := httptest.NewRequest(http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	c.handler.ServeHTTP(rec, noHeader)
	assert.Equal(t, http.StatusUnauthorized, rec.Code)

	health := httptest.NewRecorder()
	c.handler.ServeHTTP(health, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	assert.Equal(t, http.StatusOK, health.Code)

	static := httptest.NewRecorder()
	c.handler.ServeHTTP(static, httptest.NewRequest(http.MethodGet, "/static/icons.svg", nil))
	assert.Equal(t, http.StatusOK, static.Code)

	crossSite := httptest.NewRequest(http.MethodPost, "/presets", strings.NewReader("name=Evil"))
	crossSite.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	crossSite.Header.Set("Cf-Access-Authenticated-User-Email", "someone@example.com")
	crossSite.Header.Set("Sec-Fetch-Site", "cross-site")
	rec = httptest.NewRecorder()
	c.handler.ServeHTTP(rec, crossSite)
	assert.Equal(t, http.StatusForbidden, rec.Code)
}

func TestAssetURLsCarryContentHash(t *testing.T) {
	c := newClient(t, true)
	page := c.do(http.MethodGet, "/presets", nil).Body.String()
	for _, name := range []string{"app.css", "app.js", "icons.svg"} {
		url := regexp.MustCompile(`/static/` + regexp.QuoteMeta(name) + `\?v=[0-9a-f]{12}`).FindString(page)
		require.NotEmpty(t, url, "%s is not versioned", name)
		assert.Equal(t, http.StatusOK, c.do(http.MethodGet, url, nil).Code, url)
	}
}

func TestPickableIconsExistInSprite(t *testing.T) {
	c := newClient(t, true)
	form := c.do(http.MethodGet, "/trips/new", nil).Body.String()
	sprite := c.do(http.MethodGet, "/static/icons.svg", nil).Body.String()

	choices := regexp.MustCompile(`name="icon" value="([a-z-]+)"`).FindAllStringSubmatch(form, -1)
	require.NotEmpty(t, choices)
	for _, choice := range choices {
		assert.Contains(t, sprite, `<symbol id="`+choice[1]+`"`, "icon %q is pickable but missing from the sprite", choice[1])
	}
}

func itoa(n int64) string {
	return strconv.FormatInt(n, 10)
}
