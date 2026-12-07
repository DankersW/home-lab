package web

import (
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/DankersW/home-lab/containers/packing/internal/store"
)

func (s *Server) home(w http.ResponseWriter, r *http.Request) {
	trips, err := s.store.ListTrips(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	upcoming, past := store.SplitByDate(trips, time.Now())
	s.renderPage(w, http.StatusOK, "home", homeView{
		chrome:   chrome{Title: "Trips", Tab: "trips"},
		Upcoming: upcoming,
		Past:     past,
	})
}

func (s *Server) newTrip(w http.ResponseWriter, r *http.Request) {
	view := tripFormView{
		chrome:      chrome{Title: "New trip", Tab: "trips"},
		Action:      "/trips",
		SubmitLabel: "Create trip",
		Trip:        store.TripInput{Icon: defaultIcon},
	}
	if from := r.URL.Query().Get("from"); from != "" {
		source, err := s.sourceTrip(r, from)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		view.SourceTrip = &source
		view.Trip = store.TripInput{Name: source.Name, Destination: source.Destination, Icon: source.Icon}
	}
	s.renderTripForm(w, r, http.StatusOK, view)
}

func (s *Server) createTrip(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		s.fail(w, r, store.ValidationError{Message: "Invalid form."})
		return
	}
	view := tripFormView{
		chrome:      chrome{Title: "New trip", Tab: "trips"},
		Action:      "/trips",
		SubmitLabel: "Create trip",
		Trip:        formTrip(r),
	}
	var sourceID int64
	if from := r.FormValue("from"); from != "" {
		source, err := s.sourceTrip(r, from)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		view.SourceTrip = &source
		sourceID = source.ID
	}
	presetIDs, err := formIDs(r, "preset")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	view.PresetIDs = presetIDs

	tripID, err := s.store.CreateTrip(r.Context(), view.Trip, sourceID, presetIDs)
	if message, ok := validationMessage(err); ok {
		view.Error = message
		s.renderTripForm(w, r, http.StatusUnprocessableEntity, view)
		return
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	redirect(w, r, fmt.Sprintf("/trips/%d", tripID))
}

func (s *Server) editTrip(w http.ResponseWriter, r *http.Request) {
	tripID, err := pathID(r, "trip")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	trip, err := s.store.GetTrip(r.Context(), tripID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.renderTripForm(w, r, http.StatusOK, tripFormView{
		chrome:      chrome{Title: "Edit trip", Tab: "trips"},
		Action:      fmt.Sprintf("/trips/%d", tripID),
		SubmitLabel: "Save",
		Trip: store.TripInput{
			Name: trip.Name, Destination: trip.Destination, Icon: trip.Icon, Start: trip.Start, End: trip.End,
		},
	})
}

func (s *Server) updateTrip(w http.ResponseWriter, r *http.Request) {
	tripID, err := pathID(r, "trip")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if err := r.ParseForm(); err != nil {
		s.fail(w, r, store.ValidationError{Message: "Invalid form."})
		return
	}
	view := tripFormView{
		chrome:      chrome{Title: "Edit trip", Tab: "trips"},
		Action:      fmt.Sprintf("/trips/%d", tripID),
		SubmitLabel: "Save",
		Trip:        formTrip(r),
	}
	err = s.store.UpdateTrip(r.Context(), tripID, view.Trip)
	if message, ok := validationMessage(err); ok {
		view.Error = message
		s.renderTripForm(w, r, http.StatusUnprocessableEntity, view)
		return
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	redirect(w, r, fmt.Sprintf("/trips/%d", tripID))
}

func (s *Server) deleteTrip(w http.ResponseWriter, r *http.Request) {
	tripID, err := pathID(r, "trip")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.store.DeleteTrip(r.Context(), tripID); err != nil {
		s.fail(w, r, err)
		return
	}
	redirect(w, r, "/")
}

func (s *Server) showTrip(w http.ResponseWriter, r *http.Request) {
	tripID, err := pathID(r, "trip")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	ctx := r.Context()
	trip, err := s.store.GetTrip(ctx, tripID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	presets, err := s.store.ListPresets(ctx)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	people, err := s.store.People(ctx)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.renderPage(w, http.StatusOK, "trip", tripView{
		chrome:  chrome{Title: trip.Name, Tab: "trips"},
		Trip:    trip,
		Presets: presets,
		People:  people,
	})
}

func (s *Server) tripBody(w http.ResponseWriter, r *http.Request) {
	tripID, err := pathID(r, "trip")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.renderTripBody(w, r, tripID)
}

func (s *Server) importPresets(w http.ResponseWriter, r *http.Request) {
	s.mutateTrip(w, r, func(tripID int64) error {
		presetIDs, err := formIDs(r, "preset")
		if err != nil {
			return err
		}
		if len(presetIDs) == 0 {
			return store.ValidationError{Message: "Pick at least one preset."}
		}
		return s.store.ImportPresets(r.Context(), tripID, presetIDs)
	})
}

func (s *Server) addSection(w http.ResponseWriter, r *http.Request) {
	s.mutateTrip(w, r, func(tripID int64) error {
		_, err := s.store.AddSection(r.Context(), tripID, r.FormValue("name"))
		return err
	})
}

func (s *Server) deleteSection(w http.ResponseWriter, r *http.Request) {
	s.mutateTrip(w, r, func(tripID int64) error {
		sectionID, err := pathID(r, "section")
		if err != nil {
			return err
		}
		return s.store.DeleteSection(r.Context(), tripID, sectionID)
	})
}

func (s *Server) addItem(w http.ResponseWriter, r *http.Request) {
	s.mutateTrip(w, r, func(tripID int64) error {
		sectionID, err := pathID(r, "section")
		if err != nil {
			return err
		}
		item, err := formItem(r)
		if err != nil {
			return err
		}
		return s.store.AddItem(r.Context(), tripID, sectionID, item)
	})
}

func (s *Server) setPacked(w http.ResponseWriter, r *http.Request) {
	s.mutateTrip(w, r, func(tripID int64) error {
		itemID, err := pathID(r, "item")
		if err != nil {
			return err
		}
		return s.store.SetPacked(r.Context(), tripID, itemID, r.FormValue("packed") == "true")
	})
}

// deleteItem answers with the trip body plus an out-of-band Undo toast that
// carries everything needed to re-create the item in place.
func (s *Server) deleteItem(w http.ResponseWriter, r *http.Request) {
	tripID, err := pathID(r, "trip")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	itemID, err := pathID(r, "item")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	sectionID, item, err := s.store.DeleteItem(r.Context(), tripID, itemID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	trip, err := s.store.GetTrip(r.Context(), tripID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.renderFragments(w,
		fragment{"trip_body", trip},
		fragment{"undo_toast", undoView{TripID: tripID, SectionID: sectionID, Item: item}})
}

func (s *Server) mutateTrip(w http.ResponseWriter, r *http.Request, mutate func(tripID int64) error) {
	tripID, err := pathID(r, "trip")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if err := mutate(tripID); err != nil {
		s.fail(w, r, err)
		return
	}
	s.renderTripBody(w, r, tripID)
}

func (s *Server) renderTripBody(w http.ResponseWriter, r *http.Request, tripID int64) {
	trip, err := s.store.GetTrip(r.Context(), tripID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.renderFragments(w, fragment{"trip_body", trip})
}

func (s *Server) renderTripForm(w http.ResponseWriter, r *http.Request, status int, view tripFormView) {
	switch {
	case view.SourceTrip != nil:
		view.Title = "New trip from " + view.SourceTrip.Name
		view.BackURL = fmt.Sprintf("/trips/%d", view.SourceTrip.ID)
	case view.Action == "/trips":
		view.BackURL = "/"
	default:
		view.BackURL = view.Action
	}
	if view.Action == "/trips" {
		presets, err := s.store.ListPresets(r.Context())
		if err != nil {
			s.fail(w, r, err)
			return
		}
		view.Presets = presets
	}
	s.renderPage(w, status, "trip_form", view)
}

func (s *Server) sourceTrip(r *http.Request, rawID string) (store.Trip, error) {
	sourceID, err := parseID(rawID)
	if err != nil {
		return store.Trip{}, err
	}
	return s.store.GetTrip(r.Context(), sourceID)
}

func formTrip(r *http.Request) store.TripInput {
	return store.TripInput{
		Name:        r.FormValue("name"),
		Destination: r.FormValue("destination"),
		Icon:        iconOrDefault(r.FormValue("icon")),
		Start:       formDate(r, "start"),
		End:         formDate(r, "end"),
	}
}

// formDate returns the zero time for a blank or malformed date; validation
// then asks the user to pick one.
func formDate(r *http.Request, key string) time.Time {
	value, err := time.Parse("2006-01-02", strings.TrimSpace(r.FormValue(key)))
	if err != nil {
		return time.Time{}
	}
	return value
}
