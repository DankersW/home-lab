package store

import (
	"errors"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	dateLayout   = "2006-01-02"
	maxNameLen   = 80
	maxQuantity  = 999
	maxPersonLen = 40
)

var ErrNotFound = errors.New("not found")

// ValidationError is a user-input problem whose message is safe to show as-is.
type ValidationError struct {
	Message string
}

func (e ValidationError) Error() string { return e.Message }

type Trip struct {
	ID          int64
	Name        string
	Destination string
	Icon        string
	Start       time.Time
	End         time.Time
	Packed      int
	Total       int
	Sections    []Section
}

type TripInput struct {
	Name        string
	Destination string
	Icon        string
	Start       time.Time
	End         time.Time
}

type Section struct {
	ID    int64
	Name  string
	Items []Item
}

func (s Section) Packed() int {
	packed := 0
	for _, item := range s.Items {
		if item.IsPacked {
			packed++
		}
	}
	return packed
}

func (s Section) IsComplete() bool {
	return len(s.Items) > 0 && s.Packed() == len(s.Items)
}

// Item is used for both trip items and preset items; presets ignore IsPacked.
// Quantity 0 and an empty Person mean "not specified". Position 0 on input
// means "append".
type Item struct {
	ID       int64
	Name     string
	Quantity int
	Person   string
	IsPacked bool
	Position int
}

// Preset nests one level deep: a top-level preset (ParentID 0) may have
// SubPresets; a sub-preset is always added to trips together with its parent,
// into the parent's section.
type Preset struct {
	ID         int64
	ParentID   int64
	ParentName string
	Name       string
	Icon       string
	ItemCount  int
	Items      []Item
	SubPresets []Preset
}

// SplitByDate separates trips that are still relevant (ending today or later,
// soonest first) from past trips (most recently ended first).
func SplitByDate(trips []Trip, today time.Time) (upcoming, past []Trip) {
	todayDate := today.Format(dateLayout)
	for _, trip := range trips {
		if trip.End.Format(dateLayout) < todayDate {
			past = append(past, trip)
		} else {
			upcoming = append(upcoming, trip)
		}
	}
	sort.SliceStable(upcoming, func(i, j int) bool { return upcoming[i].Start.Before(upcoming[j].Start) })
	sort.SliceStable(past, func(i, j int) bool { return past[i].End.After(past[j].End) })
	return upcoming, past
}

func (in TripInput) normalized() (TripInput, error) {
	in.Name = strings.TrimSpace(in.Name)
	in.Destination = strings.TrimSpace(in.Destination)
	in.Icon = strings.TrimSpace(in.Icon)
	switch {
	case in.Name == "":
		return in, ValidationError{"Give the trip a name."}
	case utf8.RuneCountInString(in.Name) > maxNameLen:
		return in, ValidationError{"Trip name is too long."}
	case utf8.RuneCountInString(in.Destination) > maxNameLen:
		return in, ValidationError{"Destination is too long."}
	case in.Icon == "":
		return in, ValidationError{"Pick an icon."}
	case in.Start.IsZero() || in.End.IsZero():
		return in, ValidationError{"Pick a start and end date."}
	case in.End.Before(in.Start):
		return in, ValidationError{"The trip can't end before it starts."}
	}
	return in, nil
}

func (it Item) normalized() (Item, error) {
	it.Name = strings.TrimSpace(it.Name)
	it.Person = strings.TrimSpace(it.Person)
	switch {
	case it.Name == "":
		return it, ValidationError{"Give the item a name."}
	case utf8.RuneCountInString(it.Name) > maxNameLen:
		return it, ValidationError{"Item name is too long."}
	case utf8.RuneCountInString(it.Person) > maxPersonLen:
		return it, ValidationError{"Person name is too long."}
	case it.Quantity < 0 || it.Quantity > maxQuantity:
		return it, ValidationError{"Quantity must be between 0 and 999."}
	}
	return it, nil
}

func normalizedName(name, kind string) (string, error) {
	name = strings.TrimSpace(name)
	switch {
	case name == "":
		return "", ValidationError{"Give the " + kind + " a name."}
	case utf8.RuneCountInString(name) > maxNameLen:
		return "", ValidationError{"The " + kind + " name is too long."}
	}
	return name, nil
}

// itemKey identifies an item within a section for preset merging: the same
// thing for the same person counts as a duplicate, regardless of case.
func itemKey(name, person string) string {
	return strings.ToLower(strings.TrimSpace(name)) + "\x00" + strings.ToLower(strings.TrimSpace(person))
}
