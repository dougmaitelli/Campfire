package model

import (
	"strings"
	"testing"
)

func TestLogContentMatch(t *testing.T) {
	log := "\x1b[32mStarted\x1b[0m\nWorld ready\n"

	m := FirstContentMatch(log, "ready")
	if m == nil || m.Line != 2 || m.Excerpt != "World ready" {
		t.Fatal(m)
	}

	m = FirstContentMatch(log, "started")
	if m == nil || m.Line != 1 || m.Excerpt != "�[32mStarted�[0m" {
		t.Fatal(m)
	}

	for _, suffix := range []string{"\x00", "\xff"} {
		if FirstContentMatch(log+suffix, "ready") != nil {
			t.Fatal("binary input matched")
		}
	}
}

func TestContentSearchBudget(t *testing.T) {
	var b ContentSearchBudget
	for range 7 {
		if !b.Admit(FileLimit) {
			t.Fatal("unexpected limit")
		}
	}

	if _, partial := b.Match(strings.Repeat("x", FileLimit+1), "x"); !partial {
		t.Fatal("oversized file reported complete")
	}

	if !b.Admit(FileLimit - 1) {
		t.Fatal("skipped file used scan budget")
	}

	if _, partial := b.Match("xx", "x"); !partial {
		t.Fatal("exceeded total scan budget")
	}

	if m, partial := b.Match("x", "x"); partial || m == nil {
		t.Fatal("remaining byte unavailable")
	}
}
