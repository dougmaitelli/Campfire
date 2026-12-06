package locale

import "testing"

func TestRegionalCatalogSelection(t *testing.T) {
	r := Registry{catalogs: map[string]catalog{"qaa-GB": {}, "qaa-US": {}, "pt-BR": {}, English: {}}}
	for input, want := range map[string]string{"qaa-gb": "qaa-GB", "qaa-US": "qaa-US", "pt": "pt-BR", "pt-BR": "pt-BR", "pt-PT": "pt-BR", "pt-Latn-BR": "pt-BR", "pt-Latn": "pt-BR", "pt-Cyrl-BR": English} {
		if got := r.Negotiate(input, "").Language(); got != want {
			t.Errorf("%s: got %s, want %s", input, got, want)
		}
	}

	r.catalogs["qaa-Latn-GB"] = catalog{}
	if got := r.Negotiate("qaa-Latn-GB", "").Language(); got != "qaa-Latn-GB" {
		t.Fatal(got)
	}

	r.catalogs["pt-PT"] = catalog{}
	if got := r.Negotiate("pt-PT", "pt-BR").Language(); got != "pt-PT" {
		t.Fatal(got)
	}
}

func TestResolve(t *testing.T) {
	registry := Registry{catalogs: map[string]catalog{"pt": {}, English: {}}}

	for _, tc := range []struct{ header, account, want string }{{"pt-BR,en;q=0.5", "en", "pt"}, {"pt;q=0.1,en-US;q=0.9", "pt", "en"}, {"fr,pt;q=0", "en", "en"}, {"de", "pt", "pt"}, {"", "pt", "pt"}, {"de", "", "en"}, {"", "unsupported", "en"}} {
		if got := registry.Negotiate(tc.header, tc.account).Language(); got != tc.want {
			t.Errorf("Resolve(%q,%q)=%q, want %q", tc.header, tc.account, got, tc.want)
		}
	}
}
