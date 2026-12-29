package convserver

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Shougo/goda-skk.vim/engine"
)

// request is what the tests read of a request: the fields of the API, and
// karukan's (Params.Extra).
type request struct {
	Hiragana      string `json:"hiragana"`
	Context       string `json:"context,omitempty"`
	NumCandidates int    `json:"num_candidates"`
	Model         string `json:"model,omitempty"`
	BeamSearch    string `json:"beam_search_type,omitempty"`
}

func TestLookup(t *testing.T) {
	var (
		mu  sync.Mutex
		got []request
	)
	requests := func() []request {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(got)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/kanji/convert" ||
			r.Header.Get("Content-Type") != "application/json" {
			http.NotFound(w, r)
			return
		}
		var req request
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		mu.Lock()
		got = append(got, req)
		mu.Unlock()
		switch req.Hiragana {
		case "かんじへんかん":
			w.Write([]byte(`{"candidates":["漢字変換","感じ変換","かんじへんかん"],"katakana":"カンジヘンカン"}`))
		case "おそい":
			time.Sleep(300 * time.Millisecond)
			w.Write([]byte(`{"candidates":["遅い"]}`))
		default:
			w.Write([]byte(`{"candidates":[]}`))
		}
	}))
	defer srv.Close()
	d := New(Params{
		URL:        srv.URL + "/",
		Candidates: 3,
		// Not instead of those of the API.
		Extra: map[string]any{
			"model":            "jinen-v2-xsmall-q8",
			"beam_search_type": "d1_greedy",
			"hiragana":         "x",
			"context":          "x",
		},
		Timeout: 100 * time.Millisecond,
	})
	ctx := context.Background()
	cs, err := d.Lookup(ctx, engine.OkuriNasi, "かんじへんかん")
	if err != nil || !slices.Equal(cs, []string{"漢字変換", "感じ変換"}) {
		t.Errorf("lookup: %q %v", cs, err)
	}
	want := request{
		Hiragana:      "かんじへんかん",
		NumCandidates: 3,
		Model:         "jinen-v2-xsmall-q8",
		BeamSearch:    "d1_greedy",
	}
	if r := requests(); !slices.Equal(r, []request{want}) {
		t.Errorf("requests: %+v", r)
	}
	// Too slow: nothing, no error.
	if cs, err := d.Lookup(ctx, engine.OkuriNasi, "おそい"); err != nil || cs != nil {
		t.Errorf("slow: %q %v", cs, err)
	}
	// Not asked: okuri-ari, and the pattern of the readings with digits.
	for _, c := range []struct {
		typ  engine.HenkanType
		word string
	}{{engine.OkuriAri, "おくr"}, {engine.OkuriNasi, "#かい"}, {engine.OkuriNasi, ""}} {
		if cs, err := d.Lookup(ctx, c.typ, c.word); err != nil || cs != nil || len(requests()) != 2 {
			t.Errorf("%q: %q %v %d", c.word, cs, err, len(requests()))
		}
	}
	if cs, err := d.Lookup(ctx, engine.OkuriNasi, "ない"); err != nil || cs != nil {
		t.Errorf("none: %q %v", cs, err)
	}
	if es, err := d.Complete(ctx, "かん"); err != nil || es != nil {
		t.Errorf("complete: %v %v", es, err)
	}
}

// The candidates in katakana only are none, but LookupRank has their scores
// for those of another dictionary.
func TestKana(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req request
		json.NewDecoder(r.Body).Decode(&req)
		switch req.Hiragana {
		case "がす":
			w.Write([]byte(`{"candidates":["ガス","瓦斯","がす"],"candidate_tokens":[{"text":"ガス","score":-1},{"text":"瓦斯","score":-9}]}`))
		case "かす":
			w.Write([]byte(`{"candidates":["貸す","カス"],"candidate_tokens":[{"text":"貸す","score":-1},{"text":"カス","score":-9}]}`))
		case "さぼった":
			w.Write([]byte(`{"candidates":["サボった","サボッタ"]}`))
		default:
			w.Write([]byte(`{"candidates":["コンピュータ"]}`))
		}
	}))
	defer srv.Close()
	d := New(Params{URL: srv.URL, CompleteLength: 2})
	ctx := t.Context()
	for _, tc := range []struct {
		word string
		want []string
		sure bool
	}{
		{"がす", []string{"瓦斯"}, false},
		{"かす", []string{"貸す"}, true},
		{"さぼった", []string{"サボった"}, true},
		{"こんぴゅーた", nil, false},
	} {
		if cs, err := d.Lookup(ctx, engine.OkuriNasi, tc.word); err != nil || !slices.Equal(cs, tc.want) {
			t.Errorf("lookup %s: %q %v", tc.word, cs, err)
		}
		if cs, sure, err := d.LookupSure(ctx, engine.OkuriNasi, tc.word, "", "前"); err != nil || !slices.Equal(cs, tc.want) || sure != tc.sure {
			t.Errorf("sure %s: %q %v %v", tc.word, cs, sure, err)
		}
		es, err := d.CompleteContext(ctx, tc.word, "")
		if err != nil || len(es) != min(1, len(tc.want)) || (len(es) > 0 && !slices.Equal(es[0].Candidates, tc.want)) {
			t.Errorf("complete %s: %v %v", tc.word, es, err)
		}
	}
	if rs, err := d.LookupRank(ctx, engine.OkuriNasi, "がす", "", "前"); err != nil ||
		!slices.Equal(rs, []engine.Ranked{{Candidate: "ガス", Score: -1}, {Candidate: "瓦斯", Score: -9}}) {
		t.Errorf("rank: %v %v", rs, err)
	}
}

func TestDefaults(t *testing.T) {
	var got request
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewDecoder(r.Body).Decode(&got)
		w.Write([]byte(`{"candidates":["変換"]}`))
	}))
	defer srv.Close()
	d := New(Params{URL: srv.URL})
	if cs, err := d.Lookup(context.Background(), engine.OkuriNasi, "へんかん"); err != nil || !slices.Equal(cs, []string{"変換"}) {
		t.Errorf("lookup: %q %v", cs, err)
	}
	if want := (request{Hiragana: "へんかん", NumCandidates: 5}); got != want {
		t.Errorf("request: %+v", got)
	}
	if d := New(Params{}); d.p.URL != DefaultURL || d.p.Name != DefaultName || d.p.Timeout != time.Second {
		t.Errorf("defaults: %+v", d.p)
	}
}

func TestLoading(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "No models loaded", http.StatusServiceUnavailable)
	}))
	defer srv.Close()
	if cs, err := New(Params{URL: srv.URL}).Lookup(context.Background(), engine.OkuriNasi, "かんじ"); err != nil || cs != nil {
		t.Errorf("loading: %q %v", cs, err)
	}
}

func TestError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "no", http.StatusNotFound)
	}))
	defer srv.Close()
	// Its name in the error.
	if _, err := New(Params{URL: srv.URL}).Lookup(context.Background(), engine.OkuriNasi, "かんじ"); err == nil || !strings.HasPrefix(err.Error(), "convserver ") {
		t.Errorf("error: %v", err)
	}
	if _, err := New(Params{URL: srv.URL, Name: "sweet"}).Lookup(context.Background(), engine.OkuriNasi, "かんじ"); err == nil || !strings.HasPrefix(err.Error(), "sweet ") {
		t.Errorf("error with a name: %v", err)
	}
}

func TestUnreachable(t *testing.T) {
	// A port nobody listens on.
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	url := "http://" + l.Addr().String()
	l.Close()
	d := New(Params{URL: url})
	ctx := context.Background()
	if _, err := d.Lookup(ctx, engine.OkuriNasi, "かんじ"); err == nil {
		t.Errorf("no error")
	}
	// Left alone for a while: nothing, no error.
	if cs, err := d.Lookup(ctx, engine.OkuriNasi, "かんじ"); err != nil || cs != nil {
		t.Errorf("again: %q %v", cs, err)
	}
}

func TestContext(t *testing.T) {
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req request
		json.NewDecoder(r.Body).Decode(&req)
		got = append(got, req.Context)
		w.Write([]byte(`{"candidates":["汽車"]}`))
	}))
	defer srv.Close()
	ctx := context.Background()
	before := "あの日の朝、駅のホームに"
	for _, n := range []*int{nil, new(3), new(0)} {
		d := New(Params{URL: srv.URL, ContextLength: n})
		if cs, err := d.LookupContext(ctx, engine.OkuriNasi, "きしゃ", before); err != nil || !slices.Equal(cs, []string{"汽車"}) {
			t.Errorf("lookup: %q %v", cs, err)
		}
	}
	New(Params{URL: srv.URL}).Lookup(ctx, engine.OkuriNasi, "きしゃ")
	if want := []string{"あの日の朝、駅のホームに", "ームに", "", ""}; !slices.Equal(got, want) {
		t.Errorf("context: %q, want %q", got, want)
	}
}

func TestContextLocal(t *testing.T) {
	for _, c := range []struct {
		url  string
		n    *int
		want int
	}{
		{"", nil, 40},
		{"http://127.0.0.1:3000", nil, 40},
		{"http://127.8.9.1:3000", nil, 40},
		{"http://localhost:3000/", nil, 40},
		{"http://LOCALHOST", nil, 40},
		{"http://[::1]:3000", nil, 40},
		{"http://192.168.1.2:3000", nil, 0},
		{"http://karukan.example.com", nil, 0},
		{"http://localhost.example.com", nil, 0},
		{"http://192.168.1.2:3000", new(20), 20},
		{"http://127.0.0.1:3000", new(0), 0},
	} {
		if got := *New(Params{URL: c.url, ContextLength: c.n}).p.ContextLength; got != c.want {
			t.Errorf("%q %v: %d, want %d", c.url, c.n, got, c.want)
		}
	}
}

func TestLookupOkuri(t *testing.T) {
	var got []request
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req request
		json.NewDecoder(r.Body).Decode(&req)
		got = append(got, req)
		switch req.Hiragana {
		case "おおい":
			w.Write([]byte(`{"candidates":["多い","覆い","おおい","多(タ)い","大井","多い"]}`))
		case "いった":
			w.Write([]byte(`{"candidates":["言った","行った","いった"]}`))
		default:
			w.Write([]byte(`{"candidates":[]}`))
		}
	}))
	defer srv.Close()
	ctx := context.Background()
	// Off by default: the server is not asked.
	off := New(Params{URL: srv.URL})
	if cs, err := off.LookupOkuri(ctx, "おおi", "い", "人が"); err != nil || cs != nil || len(got) != 0 {
		t.Errorf("off: %q %v %d", cs, err, len(got))
	}
	d := New(Params{URL: srv.URL, OkuriAri: true})
	for _, c := range []struct {
		word, okuri string
		want        []string
	}{
		// The stems of the candidates that end with the okurigana, with a
		// kanji: not "おお", "多(タ)" or "大井".
		{"おおi", "い", []string{"多", "覆"}},
		// The stem typed with a sokuon ("ItTa").
		{"いっt", "た", []string{"言っ", "行っ"}},
	} {
		cs, err := d.LookupOkuri(ctx, c.word, c.okuri, "人が")
		if err != nil || !slices.Equal(cs, c.want) {
			t.Errorf("%s: %q %v, want %q", c.word, cs, err, c.want)
		}
	}
	if want := []request{
		{Hiragana: "おおい", Context: "人が", NumCandidates: 5},
		{Hiragana: "いった", Context: "人が", NumCandidates: 5},
	}; !slices.Equal(got, want) {
		t.Errorf("requests: %+v", got)
	}
	// Not asked: no okurigana, a pattern of digits, a reading with
	// okurigana as a ContextDictionary.
	n := len(got)
	d.LookupOkuri(ctx, "おおi", "", "")
	d.LookupOkuri(ctx, "#かi", "い", "")
	d.LookupContext(ctx, engine.OkuriAri, "おおi", "人が")
	if len(got) != n {
		t.Errorf("asked: %+v", got[n:])
	}
}

func TestLookupSure(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req request
		json.NewDecoder(r.Body).Decode(&req)
		switch req.Hiragana {
		case "きしゃ": // sure after 駅
			if strings.Contains(req.Context, "駅") {
				// With a control character of zenz, left out.
				w.Write([]byte(`{"candidates":["汽車","汽車\uee08","記者"],"candidate_tokens":[{"text":"汽車","score":-0.1},{"text":"汽車\uee08","score":-2.0},{"text":"記者","score":-3.9}]}`))
			} else {
				w.Write([]byte(`{"candidates":["記者","汽車"],"candidate_tokens":[{"text":"記者","score":-1.0},{"text":"汽車","score":-1.5}]}`))
			}
		case "かく": // the stems: 掻 -0.5, 書 -3.0 (かく is no stem)
			w.Write([]byte(`{"candidates":["かく","掻く","書く"],"candidate_tokens":[{"text":"かく","score":-0.2},{"text":"掻く","score":-0.5},{"text":"書く","score":-3.0}]}`))
		case "こうか": // an older server: no scores
			w.Write([]byte(`{"candidates":["硬貨","効果"]}`))
		case "ひとつ":
			w.Write([]byte(`{"candidates":["一つ"],"candidate_tokens":[{"text":"一つ","score":-0.1}]}`))
		}
	}))
	defer srv.Close()
	ctx := context.Background()
	d := New(Params{URL: srv.URL, OkuriAri: true})
	for _, c := range []struct {
		typ                 engine.HenkanType
		word, okuri, before string
		want                []string
		sure                bool
	}{
		{engine.OkuriNasi, "きしゃ", "", "駅の", []string{"汽車", "記者"}, true},    // 3.8
		{engine.OkuriNasi, "きしゃ", "", "新聞社の", []string{"記者", "汽車"}, false}, // 0.5
		{engine.OkuriAri, "かk", "く", "恥を", []string{"掻", "書"}, true},       // 2.5
		{engine.OkuriNasi, "こうか", "", "十円", []string{"硬貨", "効果"}, true},    // no scores
		{engine.OkuriNasi, "ひとつ", "", "あと", []string{"一つ"}, true},          // one
	} {
		cs, sure, err := d.LookupSure(ctx, c.typ, c.word, c.okuri, c.before)
		if err != nil || !slices.Equal(cs, c.want) || sure != c.sure {
			t.Errorf("%s %s: %q %v %v, want %q %v", c.before, c.word, cs, sure, err, c.want, c.sure)
		}
	}
	// Margin: 3.0 is more than 2.5.
	strict := New(Params{URL: srv.URL, OkuriAri: true, Margin: new(3.0)})
	if _, sure, _ := strict.LookupSure(ctx, engine.OkuriAri, "かk", "く", "恥を"); sure {
		t.Errorf("margin 3: sure")
	}
	// Without OkuriAri, nothing for a reading with okurigana.
	if cs, _, _ := New(Params{URL: srv.URL}).LookupSure(ctx, engine.OkuriAri, "かk", "く", "恥を"); cs != nil {
		t.Errorf("not OkuriAri: %q", cs)
	}
}

func TestLookupRank(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req request
		json.NewDecoder(r.Body).Decode(&req)
		switch req.Hiragana {
		case "きしゃ":
			w.Write([]byte(`{"candidates":["汽車","記者"],"candidate_tokens":[{"text":"汽車","score":-0.1},{"text":"記者","score":-3.9}]}`))
		case "かく": // the stems: 掻 -0.5, 書 -3.0 (かく is no stem)
			w.Write([]byte(`{"candidates":["かく","掻く","書く"],"candidate_tokens":[{"text":"かく","score":-0.2},{"text":"掻く","score":-0.5},{"text":"書く","score":-3.0}]}`))
		case "こうか": // an older server: no scores
			w.Write([]byte(`{"candidates":["硬貨","効果"]}`))
		}
	}))
	defer srv.Close()
	ctx := context.Background()
	d := New(Params{URL: srv.URL, OkuriAri: true})
	show := func(rs []engine.Ranked) string {
		var out []string
		for _, r := range rs {
			out = append(out, fmt.Sprintf("%s:%g", r.Candidate, r.Score))
		}
		return strings.Join(out, " ")
	}
	for _, c := range []struct {
		typ                 engine.HenkanType
		word, okuri, before string
		want                string
	}{
		{engine.OkuriNasi, "きしゃ", "", "駅の", "汽車:-0.1 記者:-3.9"},
		{engine.OkuriAri, "かk", "く", "恥を", "掻:-0.5 書:-3"},
		{engine.OkuriNasi, "こうか", "", "十円", "硬貨:NaN 効果:NaN"},
		{engine.OkuriNasi, "#ねん", "", "", ""},
	} {
		rs, err := d.LookupRank(ctx, c.typ, c.word, c.okuri, c.before)
		if got := show(rs); err != nil || got != c.want {
			t.Errorf("%s %s: %q %v, want %q", c.before, c.word, got, err, c.want)
		}
	}
	// Without OkuriAri, nothing for a reading with okurigana.
	if rs, _ := New(Params{URL: srv.URL}).LookupRank(ctx, engine.OkuriAri, "かk", "く", "恥を"); rs != nil {
		t.Errorf("not OkuriAri: %v", rs)
	}
}

func TestCompleteContext(t *testing.T) {
	var asked []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req request
		json.NewDecoder(r.Body).Decode(&req)
		asked = append(asked, req.Hiragana+"|"+req.Context)
		if strings.Contains(req.Context, "駅") {
			w.Write([]byte(`{"candidates":["汽車","記者"]}`))
		} else {
			w.Write([]byte(`{"candidates":["記者","汽車"]}`))
		}
	}))
	defer srv.Close()
	ctx := context.Background()
	// Not by default.
	if es, err := New(Params{URL: srv.URL}).CompleteContext(ctx, "きしゃ", "駅の"); es != nil || err != nil || asked != nil {
		t.Errorf("by default: %v %v %q", es, err, asked)
	}
	d := New(Params{URL: srv.URL, CompleteLength: 3})
	for _, c := range []struct {
		reading, before string
		want            []engine.Entry
	}{
		{"きしゃ", "駅の", []engine.Entry{{Word: "きしゃ", Candidates: []string{"汽車", "記者"}}}},
		{"きしゃ", "", []engine.Entry{{Word: "きしゃ", Candidates: []string{"記者", "汽車"}}}},
		{"きし", "駅の", nil}, // shorter than CompleteLength
		{"#かい", "第", nil}, // the pattern of digits
	} {
		es, err := d.CompleteContext(ctx, c.reading, c.before)
		if err != nil || !reflect.DeepEqual(es, c.want) {
			t.Errorf("%s %s: %v %v, want %v", c.before, c.reading, es, err, c.want)
		}
	}
	// Complete has no text before.
	if es, _ := d.Complete(ctx, "きしゃ"); len(es) != 1 || es[0].Candidates[0] != "記者" {
		t.Errorf("complete: %v", es)
	}
	if want := []string{"きしゃ|駅の", "きしゃ|", "きしゃ|"}; !slices.Equal(asked, want) {
		t.Errorf("asked %q, want %q", asked, want)
	}
}

func TestRankCandidates(t *testing.T) {
	type rankRequest struct {
		request
		Candidates []string `json:"candidates"`
	}
	var (
		path string
		got  rankRequest
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path, got = r.URL.Path, rankRequest{}
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Error(err)
		}
		w.Write([]byte(`{"scores": [-3.5, null, -0.25], "more": 1}`))
	}))
	defer srv.Close()
	d := New(Params{URL: srv.URL, Extra: map[string]any{"model": "m", "candidates": 1}, ContextLength: new(8)})
	// With okurigana, without OkuriAri; nothing that a model cannot write.
	ranked, err := d.RankCandidates(t.Context(), engine.OkuriAri, "かk", "く", "0123456789漫画\uEE00を", []string{"書", "\uEE00", "掻", "描", ""})
	want := []engine.Ranked{{Candidate: "描", Score: -0.25}, {Candidate: "書", Score: -3.5}}
	if err != nil || !slices.Equal(ranked, want) {
		t.Errorf("ranked %v %v, want %v", ranked, err, want)
	}
	if path != "/api/kanji/rank" || !reflect.DeepEqual(got, rankRequest{request{Hiragana: "かく", Context: "456789漫画を", Model: "m"}, []string{"書く", "掻く", "描く"}}) {
		t.Errorf("asked %s %+v", path, got)
	}
	// Not asked: the okurigana not known, a number, no candidates.
	path = ""
	for _, tc := range []struct {
		typ   engine.HenkanType
		word  string
		cands []string
	}{
		{engine.OkuriAri, "かk", []string{"書", "描"}},
		{engine.OkuriNasi, "#かい", []string{"#1回", "#1階"}},
		{engine.OkuriNasi, "かい", nil},
	} {
		if ranked, err := d.RankCandidates(t.Context(), tc.typ, tc.word, "", "", tc.cands); ranked != nil || err != nil || path != "" {
			t.Errorf("%s: %v %v, asked %s %+v", tc.word, ranked, err, path, got)
		}
	}
	// Which score is of which is not known.
	if ranked, err := d.RankCandidates(t.Context(), engine.OkuriNasi, "しこう", "", "", []string{"思考", "施行"}); ranked != nil || err == nil {
		t.Errorf("3 scores for 2: %v %v", ranked, err)
	}
}

// A server without /api/kanji/rank ranks its own conversions, and is not
// asked for it each time.
func TestRankCandidatesNone(t *testing.T) {
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		if r.URL.Path != "/api/kanji/convert" {
			http.NotFound(w, r)
			return
		}
		w.Write([]byte(`{"candidates":["施行","思考"],"candidate_tokens":[{"text":"施行","score":-1},{"text":"思考","score":-2}]}`))
	}))
	defer srv.Close()
	d := New(Params{URL: srv.URL})
	want := []engine.Ranked{{Candidate: "施行", Score: -1}, {Candidate: "思考", Score: -2}}
	for range 2 {
		if ranked, err := d.RankCandidates(t.Context(), engine.OkuriNasi, "しこう", "", "", []string{"思考", "施行"}); err != nil || !slices.Equal(ranked, want) {
			t.Errorf("ranked %v %v, want %v", ranked, err, want)
		}
	}
	if !slices.Equal(paths, []string{"/api/kanji/rank", "/api/kanji/convert", "/api/kanji/convert"}) {
		t.Errorf("asked %q", paths)
	}
}

// A server that only ranks converts nothing, without an error.
func TestLookupNone(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"candidates": []}`))
	}))
	defer srv.Close()
	if cs, err := New(Params{URL: srv.URL}).Lookup(t.Context(), engine.OkuriNasi, "かんじ"); cs != nil || err != nil {
		t.Errorf("lookup: %q %v", cs, err)
	}
}

func TestRankReadings(t *testing.T) {
	var (
		asked  int
		got    map[string]any
		status = http.StatusOK
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked++
		got = nil
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil || r.URL.Path != "/api/kanji/readings" {
			t.Error(r.URL.Path, err)
		}
		w.WriteHeader(status)
		w.Write([]byte(`{"scores": [-9.5, -6]}`))
	}))
	defer srv.Close()
	d := New(Params{URL: srv.URL})
	readings := []string{"しじょう", "いちば"}
	scores, err := d.RankReadings(t.Context(), "魚の", "市場", readings, "で")
	if err != nil || !slices.Equal(scores, []float64{-9.5, -6}) {
		t.Errorf("scores %v %v", scores, err)
	}
	want := map[string]any{"text": "市場", "readings": []any{"しじょう", "いちば"}, "context": "魚の", "after": "で"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("asked %v, want %v", got, want)
	}
	if scores, err := d.RankReadings(t.Context(), "", "市場", readings[:1], ""); scores != nil || err == nil {
		t.Errorf("2 scores for 1: %v %v", scores, err)
	}
	// A server without it: no error, and not asked each time.
	status, asked = http.StatusNotFound, 0
	for range 2 {
		if scores, err := d.RankReadings(t.Context(), "", "市場", readings, ""); scores != nil || err != nil {
			t.Errorf("without it: %v %v", scores, err)
		}
	}
	if asked != 1 {
		t.Errorf("asked %d times", asked)
	}
}
