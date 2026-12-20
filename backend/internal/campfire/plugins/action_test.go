package plugins_test

import (
	"strconv"
	"strings"
	"testing"

	"campfire/internal/campfire/plugins"
	"campfire/internal/campfire/serverevents"
)

func TestActionAdmission(t *testing.T) {
	m := plugins.Manifest{Schema: 1, APIVersion: 1, ID: "example.digest", Version: "1.0.0", Name: "Digest"}
	a := plugins.Action{ID: "daily-report", Name: "Report", Triggers: []plugins.ActionMode{plugins.ActionSchedule}, SuggestedCron: "0 8 * * MON"}

	m.Actions = []plugins.Action{a}
	if !m.Valid() {
		t.Fatal("rejected schedule-only package")
	}

	for _, change := range []func(*plugins.Action){
		func(a *plugins.Action) { a.ID = "../report" },
		func(a *plugins.Action) { a.ID = strings.Repeat("a", 65) },
		func(a *plugins.Action) { a.Name = "  " },
		func(a *plugins.Action) { a.Description = "hidden\u202e" },
		func(a *plugins.Action) { a.Triggers = nil },
		func(a *plugins.Action) {
			a.Triggers = []plugins.ActionMode{plugins.ActionSchedule, plugins.ActionSchedule}
		},
		func(a *plugins.Action) { a.Triggers = []plugins.ActionMode{plugins.ActionSchedule, "event"} },
		func(a *plugins.Action) { a.SuggestedCron = "0 0 31 2 *" },
		func(a *plugins.Action) { a.SuggestedCron = "@daily" },
	} {
		m.Actions[0] = a
		change(&m.Actions[0])

		if m.Valid() {
			t.Errorf("accepted invalid action: %+v", m.Actions[0])
		}
	}

	m.Actions = []plugins.Action{a, a}
	if m.Valid() {
		t.Fatal("accepted duplicate action IDs")
	}

	m.Actions = make([]plugins.Action, 33)
	for i := range m.Actions {
		m.Actions[i] = a
		m.Actions[i].ID += strconv.Itoa(i)
	}

	if m.Valid() {
		t.Fatal("accepted too many actions")
	}

	m.Actions = m.Actions[:32]

	m.Subscriptions = []serverevents.Subscription{{Category: serverevents.BackupEvents}}
	if m.Valid() {
		t.Fatal("action authorized a subscription without event permission")
	}

	m.Permissions = []string{"events.backups"}
	if !m.Valid() {
		t.Fatal("rejected hybrid manifest at action count limit")
	}
}

func TestActionTriggerRequiresExactGrants(t *testing.T) {
	m := plugins.Manifest{Actions: []plugins.Action{
		{ID: "send", Triggers: []plugins.ActionMode{plugins.ActionSchedule}},
		{ID: "check", Triggers: []plugins.ActionMode{plugins.ActionManual}},
	}}

	run := plugins.ActionTrigger{ActionID: "send", Server: "oak", Mode: plugins.ActionSchedule, RunID: "run", ScheduleID: "daily"}
	if !run.Matches(m) {
		t.Fatal("rejected scheduled invocation")
	}

	for _, change := range []func(*plugins.ActionTrigger){
		func(r *plugins.ActionTrigger) { r.Server = "" },
		func(r *plugins.ActionTrigger) { r.RunID = "\x00" },
		func(r *plugins.ActionTrigger) { r.ScheduleID = "" },
		func(r *plugins.ActionTrigger) { r.ActionID = "check" },
		func(r *plugins.ActionTrigger) { r.Mode = plugins.ActionManual },
	} {
		invalid := run
		change(&invalid)

		if invalid.Matches(m) {
			t.Errorf("authorized invalid run: %+v", invalid)
		}
	}

	run.Mode, run.ActionID = plugins.ActionManual, "check"
	if run.Matches(m) {
		t.Fatal("manual-only action allowed Run now via another action's schedule grant")
	}

	m.Actions[1].Triggers = append(m.Actions[1].Triggers, plugins.ActionSchedule)
	if !run.Matches(m) {
		t.Fatal("rejected Run now with both grants")
	}
}
