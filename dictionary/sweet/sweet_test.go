package sweet

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/Shougo/goda-skk.vim/engine"
)

func TestLookup(t *testing.T) {
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = nil
		json.NewDecoder(r.Body).Decode(&got)
		if got["hiragana"] == "えらー" {
			http.Error(w, "broken", http.StatusInternalServerError)
			return
		}
		w.Write([]byte(`{"candidates":["漢字","感じ"]}`))
	}))
	defer srv.Close()
	ctx := context.Background()
	d := New(Params{URL: srv.URL, Candidates: 3})
	cs, err := d.LookupContext(ctx, engine.OkuriNasi, "かんじ", "前の")
	if err != nil || !slices.Equal(cs, []string{"漢字", "感じ"}) {
		t.Errorf("lookup: %q %v", cs, err)
	}
	// Only the fields of the API.
	want := map[string]any{"hiragana": "かんじ", "context": "前の", "num_candidates": float64(3)}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("request: %v", got)
	}
	// Its name in the errors and in the log.
	if _, err := d.Lookup(ctx, engine.OkuriNasi, "えらー"); err == nil || !strings.HasPrefix(err.Error(), "sweet ") {
		t.Errorf("error: %v", err)
	}
	if s := fmt.Sprintf("%T", engine.Dictionary(d)); s != "*sweet.Dictionary" {
		t.Errorf("type: %s", s)
	}
}

func TestDefaults(t *testing.T) {
	if DefaultURL != "http://127.0.0.1:3000" {
		t.Errorf("DefaultURL: %s", DefaultURL)
	}
}
