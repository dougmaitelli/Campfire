package plugins_test

import (
	"strings"
	"testing"

	"campfire/internal/campfire/plugins"
)

func TestNoticeText(t *testing.T) {
	title := strings.Repeat("é", 64)
	body := strings.Repeat("é", 512)

	if !(plugins.Notice{Title: title, Body: body}).Valid() {
		t.Fatal("rejected text at byte limits")
	}

	if !(plugins.Notice{Title: "A\u034f", Body: "\u2600\ufe0f"}).Valid() {
		t.Fatal("rejected visible text with combining marks or variation selectors")
	}

	for _, invalid := range []string{"", " \u3000", "\u200b", "\u034f", "\ufe0f", " \u034f\ufe0f ", "bad\xff", "a\x00b", "a\nb", "a\u2028b", "a\u202eb", "a\u2066b"} {
		if (plugins.Notice{Title: invalid, Body: body}).Valid() || (plugins.Notice{Title: title, Body: invalid}).Valid() {
			t.Errorf("accepted %q as notification text", invalid)
		}
	}

	if (plugins.Notice{Title: title + "a", Body: body}).Valid() || (plugins.Notice{Title: title, Body: body + "a"}).Valid() {
		t.Fatal("accepted oversized multibyte text")
	}
}
