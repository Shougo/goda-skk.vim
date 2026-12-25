package engine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// learners write their file (named by path) when they learn.
var learners = []struct {
	name string
	// old is a line that the file has.
	old   string
	learn func(path string) (again func())
}{
	{"user dictionary", ";; okuri-ari entries.\n;; okuri-nasi entries.\nふるい /古い/\n", func(path string) func() {
		u := NewUserDictionary(path)
		learn := func() { u.Register(OkuriNasi, "あい", "愛") }
		learn()
		return learn
	}},
	{"order", `{"type":"okurinasi","reading":"ふるい","word":"古い","order":"pin"}` + "\n", func(path string) func() {
		o := newCandidateOrder(path)
		o.toggle(OkuriNasi, "あい", "愛", orderPin)
		return func() { o.toggle(OkuriNasi, "かい", "愛", orderPin) }
	}},
	{"study", `{"type":"okurinasi","reading":"ふるい","word":"古い","before":""}` + "\n", func(path string) func() {
		s := newCandidateStudy(path)
		learn := func() { s.record("", OkuriNasi, "あい", "愛") }
		learn()
		return learn
	}},
	{"typo", `{"typed":"ふるい","fix":"ふるい","word":"古い","count":1}` + "\n", func(path string) func() {
		f := newTypoFixes(path)
		learn := func() { f.learn("あい", "あい", "愛") }
		learn()
		return learn
	}},
}

// A file that is there but cannot be read is not replaced by what is
// learned meanwhile, and is read when it can be.
func TestLearnUnreadable(t *testing.T) {
	for _, l := range learners {
		t.Run(l.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "file")
			// (A directory: also for root, a file cannot be made
			// unreadable to.)
			if err := os.Mkdir(path, 0o755); err != nil {
				t.Fatal(err)
			}
			again := l.learn(path)
			if st, err := os.Stat(path); err != nil || !st.IsDir() {
				t.Fatalf("replaced: %v %v", st, err)
			}
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(l.old), 0o600); err != nil {
				t.Fatal(err)
			}
			again()
			b, _ := os.ReadFile(path)
			if !strings.Contains(string(b), "古い") || !strings.Contains(string(b), "愛") {
				t.Errorf("the file: %s", b)
			}
		})
	}
}

// A file that was read, and then cannot be, is not replaced either.
func TestLearnUnreadableLater(t *testing.T) {
	path := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(path, []byte(learners[0].old), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, time.Time{}, time.Now().Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	u := NewUserDictionary(path)
	if err := os.WriteFile(path, []byte(learners[0].old+"そと /外/\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := os.ReadFile(path); err == nil {
		t.Skip("the file can be read (root, or MS-Windows)")
	}
	u.Register(OkuriNasi, "あい", "愛")
	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(path); !strings.Contains(string(b), "外") {
		t.Errorf("the file: %s", b)
	}
}

// A symbolic link (of dotfiles) stays one, also to a file not there yet.
func TestLearnLink(t *testing.T) {
	for _, l := range learners {
		for _, there := range []bool{true, false} {
			dir := t.TempDir()
			file, link := filepath.Join(dir, "file"), filepath.Join(dir, "link")
			if there {
				if err := os.WriteFile(file, []byte(l.old), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.Symlink("file", link); err != nil {
				t.Skip(err)
			}
			l.learn(link)
			if st, err := os.Lstat(link); err != nil || st.Mode()&os.ModeSymlink == 0 {
				t.Errorf("%s: the link is replaced: %v %v", l.name, st, err)
			}
			if b, _ := os.ReadFile(file); !strings.Contains(string(b), "愛") || strings.Contains(string(b), "古い") != there {
				t.Errorf("%s: the file of the link: %s", l.name, b)
			}
		}
	}
}
