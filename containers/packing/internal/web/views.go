package web

import (
	"fmt"
	"html/template"
	"slices"
	"time"

	"github.com/DankersW/home-lab/containers/packing/internal/store"
)

const defaultIcon = "suitcase-rolling"

// pickableIcons are the sprite symbols offered for trips and presets.
var pickableIcons = []string{
	"suitcase-rolling", "airplane-tilt", "car", "bicycle", "boat", "mountains",
	"tent", "campfire", "umbrella-simple", "island", "snowflake", "sun",
	"buildings", "park", "backpack", "briefcase", "heart", "baby",
	"t-shirt", "tooth", "plugs", "first-aid-kit", "device-mobile", "package",
}

func iconOrDefault(name string) string {
	if slices.Contains(pickableIcons, name) {
		return name
	}
	return defaultIcon
}

// chrome is embedded in every page view for the layout.
type chrome struct {
	Title string
	Tab   string // active bottom tab: "trips" | "presets"
}

type homeView struct {
	chrome
	Upcoming []store.Trip
	Past     []store.Trip
}

type tripView struct {
	chrome
	Trip    store.Trip
	Presets []store.Preset
	People  []string
}

type tripFormView struct {
	chrome
	Action      string
	BackURL     string
	SubmitLabel string
	Trip        store.TripInput
	SourceTrip  *store.Trip
	Presets     []store.Preset
	PresetIDs   []int64
	Error       string
}

type presetsView struct {
	chrome
	Presets []store.Preset
	NewName string
	Error   string
}

type presetView struct {
	chrome
	Preset         store.Preset
	People         []string
	Error          string
	SubPresetName  string
	SubPresetError string
}

type sectionCard struct {
	TripID  int64
	Section store.Section
}

type presetPicker struct {
	Presets []store.Preset
	Checked []int64
}

type presetPick struct {
	Preset  store.Preset
	Checked bool
}

type iconPicker struct {
	Icons    []string
	Selected string
}

type undoView struct {
	TripID    int64
	SectionID int64
	Item      store.Item
}

var templateFuncs = template.FuncMap{
	"icon":      icon,
	"dateRange": dateRange,
	"isoDate":   isoDate,
	"when":      func(trip store.Trip) string { return when(trip, time.Now()) },
	"percent":   percent,
	"hasID":     slices.Contains[[]int64],
	"card": func(tripID int64, section store.Section) sectionCard {
		return sectionCard{TripID: tripID, Section: section}
	},
	"picker": func(presets []store.Preset, checked []int64) presetPicker {
		return presetPicker{Presets: presets, Checked: checked}
	},
	"pick": func(preset store.Preset, checked bool) presetPick {
		return presetPick{Preset: preset, Checked: checked}
	},
	"iconChoices": func(selected string) iconPicker {
		return iconPicker{Icons: pickableIcons, Selected: iconOrDefault(selected)}
	},
}

func icon(name string) template.HTML {
	return template.HTML(fmt.Sprintf(
		`<svg class="ico" aria-hidden="true"><use href="/static/icons.svg#%s"></use></svg>`,
		template.HTMLEscapeString(name)))
}

func isoDate(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Format("2006-01-02")
}

// dateRange renders "12 – 26 Jul 2026", "28 Jul – 3 Aug 2026" or
// "28 Dec 2026 – 3 Jan 2027", dropping whatever the two ends share.
func dateRange(start, end time.Time) string {
	switch {
	case start.Equal(end):
		return start.Format("2 Jan 2006")
	case start.Year() != end.Year():
		return start.Format("2 Jan 2006") + " – " + end.Format("2 Jan 2006")
	case start.Month() != end.Month():
		return start.Format("2 Jan") + " – " + end.Format("2 Jan 2006")
	default:
		return start.Format("2") + " – " + end.Format("2 Jan 2006")
	}
}

// when describes a trip relative to now: "in 5 days", "Tomorrow", "Now", or
// "" once it has ended.
func when(trip store.Trip, now time.Time) string {
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	daysUntil := int(trip.Start.Sub(today).Hours() / 24)
	switch {
	case trip.End.Before(today):
		return ""
	case daysUntil <= 0:
		return "Now"
	case daysUntil == 1:
		return "Tomorrow"
	default:
		return fmt.Sprintf("in %d days", daysUntil)
	}
}

func percent(packed, total int) int {
	if total == 0 {
		return 0
	}
	return packed * 100 / total
}
