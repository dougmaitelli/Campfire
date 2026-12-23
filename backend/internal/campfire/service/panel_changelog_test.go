package service

import (
	"reflect"
	"testing"
)

func TestPanelChangelogSections(t *testing.T) {
	const notes = `### <!-- 2 -->Features

- Add server tabs ([123abcd](https://github.com/dougmaitelli/Campfire/commit/123abcdef))
- Keep ([brackets]) in subjects

### <!-- 3 -->Bug Fixes

- Fix the last page
`

	want := []ChangelogSection{
		{Title: "Features", Changes: []string{"Add server tabs", "Keep ([brackets]) in subjects"}},
		{Title: "Bug Fixes", Changes: []string{"Fix the last page"}},
	}
	if got := changelogSections(notes); !reflect.DeepEqual(got, want) {
		t.Fatalf("unexpected release notes: %#v", got)
	}
}
