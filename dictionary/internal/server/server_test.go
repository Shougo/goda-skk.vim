package server

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestPost(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var fields map[string]string
		if err := json.NewDecoder(r.Body).Decode(&fields); err != nil {
			t.Error(err)
		}
		switch r.URL.Path {
		case "/loading":
			w.WriteHeader(http.StatusServiceUnavailable)
		case "/broken":
			w.Write([]byte("{"))
		case "/echo":
			json.NewEncoder(w).Encode(fields)
		default:
			http.Error(w, "no", http.StatusNotFound)
		}
	}))
	defer srv.Close()
	c := New("name", srv.URL+"/", 0, nil)
	for _, tc := range []struct {
		path   string
		ok     bool
		failed string // the start of the error
	}{
		{"/echo", true, ""},
		{"/loading", false, ""},
		{"/broken", false, "name http://"},
		{"/none", false, "name http://"},
	} {
		var out map[string]string
		ok, err := c.Post(t.Context(), tc.path, map[string]any{"a": "b"}, &out)
		if ok != tc.ok || (err == nil) != (tc.failed == "") || (err != nil && !strings.HasPrefix(err.Error(), tc.failed)) {
			t.Errorf("%s: %v %v", tc.path, ok, err)
		}
		if ok && out["a"] != "b" {
			t.Errorf("%s: %v", tc.path, out)
		}
	}
}

func TestConverted(t *testing.T) {
	for _, tc := range []struct {
		reading, c string
		want       bool
	}{
		{"かんじ", "漢字", true},
		{"かんじ", "", false},
		{"かんじ", "かんじ", false},
		{"かんじ", "カンジ", false},
		{"こんぴゅーたー", "コンピューター", false},
		{"こんぴゅーたー", "ｺﾝﾋﾟｭｰﾀｰ", false},
		{"さぼった", "サボった", true},
		{"てれびとらじお", "テレビとラジオ", true},
		{"こんにちわ", "こんにちは", false},
		{"すごい、すごい！", "スゴイ、スゴイ！", false},
		{"すごい、すごい！", "スゴイ、すごい！", true},
		{"らーめん", "らーめん。", false},
		{"てれびをみる", "テレビを見る", true},
		{"10ぱーせんと", "10パーセント", true},
		{"てぃーしゃつ", "Tシャツ", true},
		{"きろ", "㌔", true},
		{"から", "〜", true},
		{"file", "ファイル", true},
	} {
		if got := Converted(tc.reading, tc.c); got != tc.want {
			t.Errorf("%s of %s: %v", tc.c, tc.reading, got)
		}
	}
}

func TestPostSlow(t *testing.T) {
	done := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-done }))
	defer srv.Close()
	defer close(done)
	c := New("name", srv.URL, 20*time.Millisecond, nil)
	if ok, err := c.Post(t.Context(), "/", nil, nil); ok || err != nil {
		t.Errorf("too slow: %v %v", ok, err)
	}
	if c.resting() {
		t.Error("a slow server is left alone")
	}
}

func TestPostUnreachable(t *testing.T) {
	// A port nobody listens on.
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	url := "http://" + l.Addr().String()
	l.Close()
	c := New("name", url, 0, nil)
	if _, err := c.Post(t.Context(), "/", nil, nil); err == nil {
		t.Error("no error")
	}
	// Left alone for a while: nothing, no error.
	if ok, err := c.Post(t.Context(), "/", nil, nil); ok || err != nil {
		t.Errorf("again: %v %v", ok, err)
	}
	c.mu.Lock()
	c.failedAt = time.Now().Add(-retryAfter)
	c.mu.Unlock()
	if _, err := c.Post(t.Context(), "/", nil, nil); err == nil {
		t.Error("retry: no error")
	}
}

func TestContextLength(t *testing.T) {
	for _, tc := range []struct {
		url  string
		n    *int
		want int
	}{
		{"http://127.0.0.1:8080", nil, 40},
		{"http://localhost", nil, 40},
		{"http://[::1]:1", nil, 40},
		{"http://192.168.0.2:8080", nil, 0},
		{"http://example.com", nil, 0},
		{"http://example.com", new(10), 10},
		{"http://127.0.0.1:8080", new(0), 0},
		{"http://127.0.0.1:8080", new(-1), 40},
	} {
		if got := ContextLength(tc.url, tc.n); got != tc.want {
			t.Errorf("%s: %d, want %d", tc.url, got, tc.want)
		}
	}
}
