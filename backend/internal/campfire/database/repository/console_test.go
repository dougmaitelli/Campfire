package repository_test

import (
	"errors"
	"strconv"
	"testing"

	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/repository"
)

func TestSnippetLimitSerializesConcurrentCreates(t *testing.T) {
	db, _ := resourceHistoryStore(t)
	store := repository.NewServerRepository(db.ORM())

	add := func(i int) error {
		return store.AddConsoleSnippet(t.Context(), &database.ConsoleSnippet{ServerID: "game", Name: strconv.Itoa(i), Command: "list"})
	}
	for i := range repository.ConsoleSnippetLimit - 1 {
		if err := add(i); err != nil {
			t.Fatal(err)
		}
	}

	start := make(chan struct{})

	results := make(chan error, 8)
	for i := range cap(results) {
		go func() { <-start; results <- add(repository.ConsoleSnippetLimit + i) }()
	}

	close(start)

	successes := 0

	for range cap(results) {
		if err := <-results; err == nil {
			successes++
		} else if !errors.Is(err, repository.ErrSnippetLimit) {
			t.Fatal(err)
		}
	}

	rows, err := store.ConsoleSnippets(t.Context(), "game")
	if err != nil || successes != 1 || len(rows) != repository.ConsoleSnippetLimit {
		t.Fatal(successes, len(rows), err)
	}

	if err := store.DeleteConsoleSnippet(t.Context(), "game", rows[0].ID); err != nil {
		t.Fatal(err)
	}

	if err := add(999); err != nil {
		t.Fatal(err)
	}
}

func TestConsoleHistoryRetainsLatestHundred(t *testing.T) {
	db, _ := resourceHistoryStore(t)

	store := repository.NewServerRepository(db.ORM())
	for i := range 105 {
		if err := store.RecordConsole(t.Context(), &database.ConsoleHistory{ServerID: "game", Username: "operator", Command: strconv.Itoa(i)}); err != nil {
			t.Fatal(err)
		}
	}

	var count int64
	if err := db.ORM().Model(&database.ConsoleHistory{}).Count(&count).Error; err != nil || count != 100 {
		t.Fatal(count, err)
	}

	rows, err := store.ConsoleHistory(t.Context(), "game")
	if err != nil || len(rows) != 100 || rows[0].Command != "104" || rows[99].Command != "5" {
		t.Fatal("incorrect console history", err)
	}
}
