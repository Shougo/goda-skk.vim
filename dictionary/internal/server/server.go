// Package server is what the dictionaries of the conversion servers share:
// JSON requests that typing does not wait long for, and the text before the
// reading they are told.
package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"time"
	"unicode"
)

// retryAfter is how long a server that could not be reached is left alone.
const retryAfter = 5 * time.Second

// maxResponse bounds the response read.
const maxResponse = 8 << 20

// Client asks a server.
type Client struct {
	name, url string
	timeout   time.Duration
	client    *http.Client

	mu       sync.Mutex
	failedAt time.Time // when the server could not be reached
}

// New returns the client of the server at url, name in the errors. timeout
// bounds a request (default 1 second), and client makes them (default
// http.DefaultClient).
func New(name, url string, timeout time.Duration, client *http.Client) *Client {
	if timeout <= 0 {
		timeout = time.Second
	}
	if client == nil {
		client = http.DefaultClient
	}
	return &Client{name: name, url: strings.TrimSuffix(url, "/"), timeout: timeout, client: client}
}

// Post sends fields to path and reads the response into out. ok is false
// without an error when there is none this time: a request not answered in
// time, a server still loading its models (503), or one that could not be
// reached a moment ago.
func (c *Client) Post(ctx context.Context, path string, fields map[string]any, out any) (ok bool, err error) {
	if c.resting() {
		return false, nil
	}
	body, err := json.Marshal(fields)
	if err != nil {
		return false, err
	}
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.url+path, bytes.NewReader(body))
	if err != nil {
		return false, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return false, nil // too slow: nothing this time
		}
		c.fail()
		return false, c.error(err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxResponse))
	if err != nil {
		if ctx.Err() != nil {
			return false, nil
		}
		return false, c.error(err)
	}
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusServiceUnavailable:
		return false, nil // the models are still loading
	default:
		return false, c.error(&StatusError{resp.StatusCode, fmt.Sprintf("%s: %s", resp.Status, bytes.TrimSpace(b))})
	}
	if err := json.Unmarshal(b, out); err != nil {
		return false, c.error(err)
	}
	return true, nil
}

// StatusError is a response that is not 200 (nor 503, no error).
type StatusError struct {
	Code    int
	message string
}

func (e *StatusError) Error() string { return e.message }

func (c *Client) error(err error) error {
	return fmt.Errorf("%s %s: %w", c.name, c.url, err)
}

// resting reports whether the server could not be reached a moment ago.
func (c *Client) resting() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return !c.failedAt.IsZero() && time.Since(c.failedAt) < retryAfter
}

func (c *Client) fail() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.failedAt = time.Now()
}

// ContextLength is how many characters of the text before the reading go to
// the server at url: n, or by default (nil, or negative) 40 to one on the
// local machine and none to another, as the text may be anything.
func ContextLength(url string, n *int) int {
	switch {
	case n != nil && *n >= 0:
		return *n
	case isLocal(url):
		return 40
	}
	return 0
}

// isLocal reports whether rawURL is on the local machine: its host is
// localhost or a loopback address (not resolved).
func isLocal(rawURL string) bool {
	u, err := url.Parse(rawURL)
	if err != nil {
		return false
	}
	host := u.Hostname()
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip, err := netip.ParseAddr(host)
	return err == nil && ip.IsLoopback()
}

// Tail is the last n characters of s.
func Tail(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[len(r)-n:])
}

// IsPrivate reports whether r is of the Private Use Area, where models of
// kana-kanji conversion have their control characters.
func IsPrivate(r rune) bool { return r >= 0xE000 && r <= 0xF8FF }

// Converted reports whether c, which a model or a server gave for reading,
// is a candidate of it: not reading itself, nor anything else in hiragana
// only or katakana only (コンピュータ), which SKK types without a conversion
// ("q" for katakana). Both together are one (サボった), and a reading without
// kana ("file" of the abbrev mode) has ファイル.
func Converted(reading, c string) bool {
	return c != "" && c != reading &&
		!((only(c, isHiragana) || only(c, isKatakana)) &&
			strings.ContainsFunc(reading, func(r rune) bool { return isHiragana(r) || isKatakana(r) }))
}

// only reports whether s is of the letters is, but for "ー" and punctuation.
func only(s string, is func(rune) bool) bool {
	return strings.ContainsFunc(s, is) &&
		!strings.ContainsFunc(s, func(r rune) bool { return !is(r) && r != 'ー' && !unicode.IsPunct(r) })
}

func isHiragana(r rune) bool { return unicode.IsLetter(r) && unicode.Is(unicode.Hiragana, r) }

// isKatakana reports whether r is katakana, half-width too, and not a symbol
// made of it (㌔).
func isKatakana(r rune) bool {
	return unicode.IsLetter(r) && unicode.Is(unicode.Katakana, r) || r == 'ｰ' || r == 'ﾞ' || r == 'ﾟ'
}
