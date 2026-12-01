package locale

import "testing"

func TestResolve(t *testing.T) {
	for _, tc := range []struct{ header, account, want string }{{"pt-BR,en;q=0.5", "en", "pt"}, {"pt;q=0.1,en-US;q=0.9", "pt", "en"}, {"fr,pt;q=0", "en", "en"}, {"de", "pt", "pt"}, {"", "pt", "pt"}, {"de", "", "en"}, {"", "unsupported", "en"}} {
		if got := Resolve(tc.header, tc.account); got != tc.want {
			t.Errorf("Resolve(%q,%q)=%q, want %q", tc.header, tc.account, got, tc.want)
		}
	}
}
