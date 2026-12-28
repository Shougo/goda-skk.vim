// Package e2e runs the input method in a real Vim and Neovim: the scenario
// testdata/test.vim, with the binary of testbin.
package e2e

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/Shougo/goda.vim/sdk/e2etest"
)

// setup builds the binary and returns the environment of the scenario.
func setup(t *testing.T) []string {
	t.Helper()
	return setupBinary(t, "./testbin")
}

// resultFile is where the scenario writes its result.
func resultFile(env []string) string {
	for _, e := range env {
		if v, ok := strings.CutPrefix(e, "GODA_SKK_RESULT="); ok {
			return v
		}
	}
	return ""
}

// setupBinary builds the binary of pkg and returns the environment of a
// scenario.
func setupBinary(t *testing.T, pkg string) []string {
	t.Helper()
	dir := t.TempDir()
	bin := e2etest.Build(t, "goda-skk", pkg)
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	jisyo, err := filepath.Abs("testdata/SKK-JISYO.test")
	if err != nil {
		t.Fatal(err)
	}
	return append(e2etest.Environ(),
		"GODA_VIM_DIR="+e2etest.ModuleDir(t, "github.com/Shougo/goda.vim"),
		"GODA_SKK_DIR="+root,
		"GODA_SKK_BINARY="+bin,
		"GODA_SKK_JISYO="+jisyo,
		"GODA_SKK_USER_JISYO="+filepath.Join(dir, "user-jisyo"),
		"GODA_SKK_RESULT="+filepath.Join(dir, "result"),
	)
}

func run(t *testing.T, env []string, name string, args ...string) {
	t.Helper()
	e2etest.Run(t, env, "GODA_SKK_RESULT", name, args...)
}

func script(t *testing.T) string {
	t.Helper()
	p, err := filepath.Abs("testdata/test.vim")
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestVim(t *testing.T) {
	vim := e2etest.Editor(t, "GODA_VIM", "vim")
	env := setup(t)
	run(t, env, vim, "-N", "-u", "NONE", "-i", "NONE", "-n", "--not-a-term",
		"-S", script(t))
}

func TestNeovim(t *testing.T) {
	nvim := e2etest.Editor(t, "GODA_NVIM", "nvim")
	env := setup(t)
	run(t, env, nvim, "--headless", "--clean", "-n", "-S", script(t))
}

// TestAutoHenkan runs the scenario of Config.AutoHenkanDelay, whose
// timer fires when Vim waits for keys.
func TestAutoHenkan(t *testing.T) {
	runWaiting(t, "testdata/autohenkan.vim", "GODA_SKK_AUTO_HENKAN_DELAY=200")
}

// TestDoubt runs the scenario of Config.DoubtMargin, whose words are found
// while Vim waits for keys.
func TestDoubt(t *testing.T) {
	runWaiting(t, "testdata/doubt.vim", "GODA_SKK_DOUBT_MARGIN=1")
}

// runWaiting runs a scenario that has the editor wait for keys, with setting
// in the environment.
func runWaiting(t *testing.T, scenario, setting string) {
	for _, tc := range []struct{ env, name string }{{"GODA_VIM", "vim"}, {"GODA_NVIM", "nvim"}} {
		t.Run(tc.name, func(t *testing.T) {
			ed := e2etest.Editor(t, tc.env, tc.name)
			env := append(setup(t), setting)
			p, err := filepath.Abs(scenario)
			if err != nil {
				t.Fatal(err)
			}
			if tc.name == "vim" {
				run(t, env, ed, "-N", "-u", "NONE", "-i", "NONE", "-n", "--not-a-term", "-S", p)
			} else {
				run(t, env, ed, "--headless", "--clean", "-n", "-S", p)
			}
		})
	}
}
