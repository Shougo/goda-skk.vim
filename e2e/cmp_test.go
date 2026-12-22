package e2e

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/Shougo/goda.vim/sdk/e2etest"
)

// The completion of goda-cmp.vim with the sources of goda-skk.vim
// (cmp/source/...), typed in a pseudo terminal.
// dump (Ctrl-]) records the state to $GODA_SKK_RESULT (testdata/cmp.vim).
const dump = "\x1d"

// drivePty types steps ([keys, seconds to wait after]) in the editor of
// envName (name: its usual name) in a pseudo terminal, with goda-cmp.vim
// (cmpbin) and testdata/cmp.vim, and returns what dump recorded.
func drivePty(t *testing.T, envName, name string, steps [][]any) []byte {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("no pseudo terminal")
	}
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 drives the pseudo terminal")
	}
	bin := e2etest.Editor(t, envName, name)
	env := setupBinary(t, "./cmpbin")
	// The Vim script of goda-cmp.vim and of its UI (cmpbin).
	for v, mod := range map[string]string{
		"GODA_CMP_DIR":    "github.com/Shougo/goda-cmp.vim",
		"GODA_CMP_UI_DIR": "github.com/Shougo/goda-cmp-ui-native.vim",
	} {
		out, err := exec.Command("go", "list", "-m", "-f", "{{.Dir}}", mod).Output()
		if err != nil {
			t.Fatalf("go list: %v", err)
		}
		env = append(env, v+"="+strings.TrimSpace(string(out)))
	}
	vimrc, err := filepath.Abs("testdata/cmp.vim")
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(steps)
	if err != nil {
		t.Fatal(err)
	}
	drive, err := filepath.Abs("testdata/drive.py")
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("python3", "-I", drive, bin, vimrc, string(b))
	cmd.Env = env
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("driver: %v\n%s", err, out)
	}
	raw, err := os.ReadFile(resultFile(env))
	if err != nil {
		t.Fatalf("nothing recorded: %v", err)
	}
	return raw
}

func TestCompletion(t *testing.T) {
	for _, ed := range []struct{ env, name string }{{"GODA_VIM", "vim"}, {"GODA_NVIM", "nvim"}} {
		t.Run(ed.name, func(t *testing.T) {
			steps := [][]any{
				{"i\n", 1.0},      // <C-j>
				{"Ni", 1.0},       // ▽に
				{dump, 0.2},       // にほん: 日本 二本
				{"\x0e\x19", 0.5}, // <C-n> <C-y>
				{dump, 0.2},
				{"\x1a", 0.5}, // <C-z>: kakuteiUndo
				{dump, 0.2},
				{" \n", 0.3}, // 二本
				{"Okuri", 1.0},
				{dump, 0.2}, // 送り 贈り
				{"\x0e\x0e\x19", 0.5},
				{dump, 0.2},
				// <C-g> on an item inserted cancels the completion: the
				// reading stays, to be typed on (#6).
				{"Ni", 1.0},
				{"\x0e", 0.5}, // <C-n>: 二本, chosen above
				{dump, 0.2},
				{"\x07", 0.5}, // <C-g>
				{dump, 0.2},
				{"hon ", 0.5},
				{dump, 0.2},
			}
			raw := drivePty(t, ed.env, ed.name, steps)
			type rec struct {
				Line  string   `json:"line"`
				Words []string `json:"words"`
				Phase string   `json:"phase"`
				// anyWords: the popup may be shown again, or not yet.
				anyWords bool
			}
			var recs []rec
			for l := range strings.SplitSeq(strings.TrimSpace(string(raw)), "\n") {
				var r rec
				if err := json.Unmarshal([]byte(l), &r); err != nil {
					t.Fatalf("bad record %q: %v", l, err)
				}
				recs = append(recs, r)
			}
			want := []rec{
				{"▽に", []string{"日本", "二本"}, "input:okurinasi", false},
				{"日本", nil, "input", false},
				{"▼日本", nil, "henkan", false},
				{"二本▽おくり", []string{"送り", "贈り"}, "input:okurinasi", false},
				{"二本贈り", nil, "input", false},
				{"二本贈り二本", []string{"二本", "日本"}, "input:okurinasi", false},
				{"二本贈り▽に", nil, "input:okurinasi", true},
				{"二本贈り▼二本", nil, "henkan", false},
			}
			if len(recs) != len(want) {
				t.Fatalf("records: %+v", recs)
			}
			for i, r := range recs {
				w := want[i]
				if r.Line != w.Line || (!w.anyWords && !slices.Equal(r.Words, w.Words)) || r.Phase != w.Phase {
					t.Errorf("record %d: %+v, want %+v", i, r, w)
				}
			}
		})
	}
}

// pin on the item of the completion selected: the item and the reading
// stay, and the item comes first after.
func TestCompletionPin(t *testing.T) {
	for _, ed := range []struct{ env, name string }{{"GODA_VIM", "vim"}, {"GODA_NVIM", "nvim"}} {
		t.Run(ed.name, func(t *testing.T) {
			steps := [][]any{
				{"i\n", 1.0}, // <C-j>
				{"Ni", 1.0},  // ▽に: 日本 二本
				{"\x0e\x0e", 0.5},
				{"\x02", 0.5}, // <C-b>: pin 二本
				{dump, 0.2},
				{"\x07\x07", 0.5}, // <C-g> <C-g>
				{"Ni", 1.0},
				{dump, 0.2},
			}
			raw := drivePty(t, ed.env, ed.name, steps)
			type rec struct {
				Line  string   `json:"line"`
				Words []string `json:"words"`
				Phase string   `json:"phase"`
			}
			var recs []rec
			for l := range strings.SplitSeq(strings.TrimSpace(string(raw)), "\n") {
				var r rec
				if err := json.Unmarshal([]byte(l), &r); err != nil {
					t.Fatalf("bad record %q: %v", l, err)
				}
				recs = append(recs, r)
			}
			want := []rec{
				{"二本", []string{"日本", "二本"}, "input:okurinasi"},
				// Pinned: first, though 日本 is before it in the dictionary.
				{"▽に", []string{"二本", "日本"}, "input:okurinasi"},
			}
			if len(recs) != len(want) {
				t.Fatalf("records: %+v", recs)
			}
			for i, r := range recs {
				if w := want[i]; r.Line != w.Line || !slices.Equal(r.Words, w.Words) || r.Phase != w.Phase {
					t.Errorf("record %d: %+v, want %+v", i, r, w)
				}
			}
		})
	}
}
