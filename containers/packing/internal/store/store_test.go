package store_test

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/DankersW/home-lab/containers/packing/internal/store"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func openStore(t *testing.T) *store.Store {
	t.Helper()
	s, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "packing.db"))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, s.Close()) })
	return s
}

func date(t *testing.T, value string) time.Time {
	t.Helper()
	d, err := time.Parse("2006-01-02", value)
	require.NoError(t, err)
	return d
}

func tripInput(t *testing.T, name string) store.TripInput {
	t.Helper()
	return store.TripInput{Name: name, Icon: "tent", Start: date(t, "2026-07-12"), End: date(t, "2026-07-26")}
}

func createPreset(t *testing.T, s *store.Store, parentID int64, name string, items ...store.Item) int64 {
	t.Helper()
	ctx := context.Background()
	id, err := s.CreatePreset(ctx, parentID, name, "list-checks")
	require.NoError(t, err)
	for _, item := range items {
		require.NoError(t, s.AddPresetItem(ctx, id, item))
	}
	return id
}

type sectionSnapshot map[string][]string

func snapshot(t *testing.T, s *store.Store, tripID int64) sectionSnapshot {
	t.Helper()
	trip, err := s.GetTrip(context.Background(), tripID)
	require.NoError(t, err)
	snap := sectionSnapshot{}
	for _, section := range trip.Sections {
		names := []string{}
		for _, item := range section.Items {
			names = append(names, item.Name+"/"+item.Person)
		}
		snap[section.Name] = names
	}
	return snap
}

func TestSeededPresets(t *testing.T) {
	s := openStore(t)
	presets, err := s.ListPresets(context.Background())
	require.NoError(t, err)
	names := []string{}
	for _, preset := range presets {
		names = append(names, preset.Name)
		assert.Positive(t, preset.ItemCount, preset.Name)
	}
	assert.Equal(t, []string{"Baby", "Basics", "Beach", "Climbing", "Clothes", "Electronics", "Ski", "Toiletries"}, names)
}

func TestImportPresetsMerge(t *testing.T) {
	tests := []struct {
		name     string
		existing map[string][]store.Item // section name → items already in the trip
		preset   string
		items    []store.Item
		want     sectionSnapshot
	}{
		{
			name:   "new section named after the preset",
			preset: "Gear",
			items:  []store.Item{{Name: "Shoes"}, {Name: "Harness"}},
			want:   sectionSnapshot{"Gear": {"Shoes/", "Harness/"}},
		},
		{
			name:     "merges into section with the same name, ignoring case",
			existing: map[string][]store.Item{"gear": {{Name: "shoes"}}},
			preset:   "Gear",
			items:    []store.Item{{Name: "Shoes"}, {Name: "Harness"}},
			want:     sectionSnapshot{"gear": {"shoes/", "Harness/"}},
		},
		{
			name:     "same item in another section is kept",
			existing: map[string][]store.Item{"Running": {{Name: "Shoes"}}},
			preset:   "Gear",
			items:    []store.Item{{Name: "Shoes"}},
			want:     sectionSnapshot{"Running": {"Shoes/"}, "Gear": {"Shoes/"}},
		},
		{
			name:     "same item for a different person is kept",
			existing: map[string][]store.Item{"Gear": {{Name: "Shoes", Person: "Wouter"}}},
			preset:   "Gear",
			items:    []store.Item{{Name: "Shoes", Person: "Kid"}, {Name: "SHOES", Person: "wouter"}},
			want:     sectionSnapshot{"Gear": {"Shoes/Wouter", "Shoes/Kid"}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			s := openStore(t)
			tripID, err := s.CreateTrip(ctx, tripInput(t, "Vacation X"), 0, nil)
			require.NoError(t, err)
			for sectionName, items := range tt.existing {
				sectionID, err := s.AddSection(ctx, tripID, sectionName)
				require.NoError(t, err)
				for _, item := range items {
					require.NoError(t, s.AddItem(ctx, tripID, sectionID, item))
				}
			}
			presetID := createPreset(t, s, 0, tt.preset, tt.items...)

			require.NoError(t, s.ImportPresets(ctx, tripID, []int64{presetID}))
			require.NoError(t, s.ImportPresets(ctx, tripID, []int64{presetID}), "re-import is a no-op")

			assert.Equal(t, tt.want, snapshot(t, s, tripID))
		})
	}
}

// climbingID and skiID are seeded by migration 0002.
const (
	skiID      int64 = 6
	climbingID int64 = 7
)

func TestSubPresets(t *testing.T) {
	ctx := context.Background()
	s := openStore(t)
	outdoor := createPreset(t, s, climbingID, "Outdoor", store.Item{Name: "Rope"}, store.Item{Name: "Guidebook"})
	skiOutdoor := createPreset(t, s, skiID, "outdoor")

	presets, err := s.ListPresets(ctx)
	require.NoError(t, err)
	subPresets := map[string][]string{}
	for _, preset := range presets {
		for _, sub := range preset.SubPresets {
			subPresets[preset.Name] = append(subPresets[preset.Name], sub.Name)
		}
	}
	assert.Equal(t, map[string][]string{"Climbing": {"Outdoor"}, "Ski": {"outdoor"}}, subPresets,
		"sub-presets nest under their parent, and siblings of different parents may share a name")

	sub, err := s.GetPreset(ctx, outdoor)
	require.NoError(t, err)
	assert.Equal(t, climbingID, sub.ParentID)
	assert.Equal(t, "Climbing", sub.ParentName)

	require.NoError(t, s.DeletePreset(ctx, skiID))
	_, err = s.GetPreset(ctx, skiOutdoor)
	assert.ErrorIs(t, err, store.ErrNotFound, "deleting a parent deletes its sub-presets")
}

func TestImportSubPreset(t *testing.T) {
	tests := []struct {
		name  string
		picks func(outdoor int64) []int64
	}{
		{"parent then sub-preset", func(outdoor int64) []int64 { return []int64{climbingID, outdoor} }},
		{"sub-preset before parent", func(outdoor int64) []int64 { return []int64{outdoor, climbingID} }},
		{"sub-preset alone brings its parent", func(outdoor int64) []int64 { return []int64{outdoor} }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			s := openStore(t)
			climbing, err := s.GetPreset(ctx, climbingID)
			require.NoError(t, err)
			outdoor := createPreset(t, s, climbingID, "Outdoor", store.Item{Name: "Rope"}, store.Item{Name: "Guidebook"})
			tripID, err := s.CreateTrip(ctx, tripInput(t, "Fontainebleau"), 0, nil)
			require.NoError(t, err)

			require.NoError(t, s.ImportPresets(ctx, tripID, tt.picks(outdoor)))

			want := []string{}
			for _, item := range climbing.Items {
				want = append(want, item.Name+"/")
			}
			want = append(want, "Guidebook/") // Rope is already in Climbing
			assert.Equal(t, sectionSnapshot{"Climbing": want}, snapshot(t, s, tripID))
		})
	}
}

func TestCreateTripClonesUnpacked(t *testing.T) {
	ctx := context.Background()
	s := openStore(t)
	climbing := createPreset(t, s, 0, "Gear", store.Item{Name: "Rope", Quantity: 2, Person: "Wouter"})
	sourceID, err := s.CreateTrip(ctx, tripInput(t, "Norway"), 0, []int64{climbing})
	require.NoError(t, err)
	source, err := s.GetTrip(ctx, sourceID)
	require.NoError(t, err)
	require.NoError(t, s.SetPacked(ctx, sourceID, source.Sections[0].Items[0].ID, true))

	cloneID, err := s.CreateTrip(ctx, tripInput(t, "Norway again"), sourceID, nil)
	require.NoError(t, err)

	clone, err := s.GetTrip(ctx, cloneID)
	require.NoError(t, err)
	require.Len(t, clone.Sections, 1)
	item := clone.Sections[0].Items[0]
	assert.Equal(t, "Rope", item.Name)
	assert.Equal(t, 2, item.Quantity)
	assert.Equal(t, "Wouter", item.Person)
	assert.False(t, item.IsPacked)
	assert.Equal(t, 0, clone.Packed)
	assert.Equal(t, 1, clone.Total)
}

func TestItemsAreScopedToTheirTrip(t *testing.T) {
	ctx := context.Background()
	s := openStore(t)
	tripA, err := s.CreateTrip(ctx, tripInput(t, "A"), 0, nil)
	require.NoError(t, err)
	tripB, err := s.CreateTrip(ctx, tripInput(t, "B"), 0, nil)
	require.NoError(t, err)
	sectionA, err := s.AddSection(ctx, tripA, "Bag")
	require.NoError(t, err)
	require.NoError(t, s.AddItem(ctx, tripA, sectionA, store.Item{Name: "Map"}))
	itemID := mustTrip(t, s, tripA).Sections[0].Items[0].ID

	assert.ErrorIs(t, s.AddItem(ctx, tripB, sectionA, store.Item{Name: "X"}), store.ErrNotFound)
	assert.ErrorIs(t, s.SetPacked(ctx, tripB, itemID, true), store.ErrNotFound)
	_, _, err = s.DeleteItem(ctx, tripB, itemID)
	assert.ErrorIs(t, err, store.ErrNotFound)
	assert.ErrorIs(t, s.DeleteSection(ctx, tripB, sectionA), store.ErrNotFound)
}

func TestDeleteItemAndUndoKeepsPosition(t *testing.T) {
	ctx := context.Background()
	s := openStore(t)
	tripID, err := s.CreateTrip(ctx, tripInput(t, "Trip"), 0, nil)
	require.NoError(t, err)
	sectionID, err := s.AddSection(ctx, tripID, "Bag")
	require.NoError(t, err)
	for _, name := range []string{"One", "Two", "Three"} {
		require.NoError(t, s.AddItem(ctx, tripID, sectionID, store.Item{Name: name}))
	}
	two := mustTrip(t, s, tripID).Sections[0].Items[1]
	require.NoError(t, s.SetPacked(ctx, tripID, two.ID, true))

	deletedFrom, deleted, err := s.DeleteItem(ctx, tripID, two.ID)
	require.NoError(t, err)
	assert.Equal(t, sectionID, deletedFrom)
	assert.True(t, deleted.IsPacked)
	assert.Equal(t, sectionSnapshot{"Bag": {"One/", "Three/"}}, snapshot(t, s, tripID))

	require.NoError(t, s.AddItem(ctx, tripID, deletedFrom, deleted))
	assert.Equal(t, sectionSnapshot{"Bag": {"One/", "Two/", "Three/"}}, snapshot(t, s, tripID))
	assert.Equal(t, 1, mustTrip(t, s, tripID).Packed)
}

func TestDeleteTripCascades(t *testing.T) {
	ctx := context.Background()
	s := openStore(t)
	tripID, err := s.CreateTrip(ctx, tripInput(t, "Trip"), 0, []int64{1})
	require.NoError(t, err)

	require.NoError(t, s.DeleteTrip(ctx, tripID))

	_, err = s.GetTrip(ctx, tripID)
	assert.ErrorIs(t, err, store.ErrNotFound)
	assert.ErrorIs(t, s.DeleteTrip(ctx, tripID), store.ErrNotFound)
}

func TestValidation(t *testing.T) {
	ctx := context.Background()
	s := openStore(t)
	tests := []struct {
		name string
		run  func() error
	}{
		{"trip without name", func() error {
			in := tripInput(t, " ")
			_, err := s.CreateTrip(ctx, in, 0, nil)
			return err
		}},
		{"trip ending before start", func() error {
			in := tripInput(t, "Trip")
			in.End = in.Start.AddDate(0, 0, -1)
			_, err := s.CreateTrip(ctx, in, 0, nil)
			return err
		}},
		{"duplicate preset name", func() error {
			_, err := s.CreatePreset(ctx, 0, "basics", "tent")
			return err
		}},
		{"duplicate sub-preset name", func() error {
			outdoor := createPreset(t, s, climbingID, "Outdoor")
			_, err := s.CreatePreset(ctx, climbingID, "outdoor", "tent")
			require.NoError(t, s.DeletePreset(ctx, outdoor))
			return err
		}},
		{"sub-preset of a sub-preset", func() error {
			outdoor := createPreset(t, s, climbingID, "Outdoor")
			_, err := s.CreatePreset(ctx, outdoor, "Multi-pitch", "tent")
			require.NoError(t, s.DeletePreset(ctx, outdoor))
			return err
		}},
		{"negative quantity", func() error {
			return s.AddPresetItem(ctx, 1, store.Item{Name: "Socks", Quantity: -1})
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var validationErr store.ValidationError
			assert.ErrorAs(t, tt.run(), &validationErr)
		})
	}
}

func TestSplitByDate(t *testing.T) {
	trips := []store.Trip{
		{Name: "ended yesterday", Start: date(t, "2026-11-01"), End: date(t, "2026-12-06")},
		{Name: "ends today", Start: date(t, "2026-12-01"), End: date(t, "2026-12-07")},
		{Name: "next year", Start: date(t, "2027-03-01"), End: date(t, "2027-03-05")},
		{Name: "long ago", Start: date(t, "2025-01-01"), End: date(t, "2025-01-05")},
		{Name: "next week", Start: date(t, "2026-12-14"), End: date(t, "2026-12-20")},
	}
	today := time.Date(2026, 12, 7, 23, 59, 0, 0, time.UTC)

	upcoming, past := store.SplitByDate(trips, today)

	assert.Equal(t, []string{"ends today", "next week", "next year"}, names(upcoming))
	assert.Equal(t, []string{"ended yesterday", "long ago"}, names(past))
}

func TestPeople(t *testing.T) {
	ctx := context.Background()
	s := openStore(t)
	createPreset(t, s, 0, "Kids", store.Item{Name: "Hat", Person: "kid"}, store.Item{Name: "Cap", Person: "Anna"})
	people, err := s.People(ctx)
	require.NoError(t, err)
	assert.Equal(t, []string{"Anna", "kid"}, people)
}

func mustTrip(t *testing.T, s *store.Store, id int64) store.Trip {
	t.Helper()
	trip, err := s.GetTrip(context.Background(), id)
	require.NoError(t, err)
	return trip
}

func names(trips []store.Trip) []string {
	out := []string{}
	for _, trip := range trips {
		out = append(out, trip.Name)
	}
	return out
}
