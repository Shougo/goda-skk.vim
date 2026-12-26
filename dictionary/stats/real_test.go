package stats

import (
	"os"
	"slices"
	"testing"

	"github.com/Shougo/goda-skk.vim/engine"
)

// TestReal scores with the tables of tools/stats-tables.sh, in the
// directory GODA_SKK_STATS.
func TestReal(t *testing.T) {
	d := realDictionary(t)
	for _, tt := range []struct {
		typ                 engine.HenkanType
		word, okuri, before string
		cands               []string
		want                string
	}{
		{engine.OkuriNasi, "しこう", "", "法律を", []string{"思考", "指向", "施行"}, "施行"},
		{engine.OkuriNasi, "きかん", "", "夏休みの", []string{"機関", "器官", "期間"}, "期間"},
		{engine.OkuriAri, "かわk", "く", "喉が", []string{"乾", "渇"}, "渇"},
		{engine.OkuriAri, "かわk", "く", "洗濯物が", []string{"渇", "乾"}, "乾"},
		{engine.OkuriAri, "かt", "って", "本を", []string{"勝", "飼", "買"}, "買"},
	} {
		got, err := d.Score(t.Context(), tt.typ, tt.word, tt.okuri, tt.before, tt.cands)
		if err != nil {
			t.Fatal(err)
		}
		if best := tt.cands[slices.Index(got, slices.Max(got))]; best != tt.want {
			t.Errorf("%s + %s: %v scored %v, want %s first", tt.before, tt.word, tt.cands, got, tt.want)
		}
	}
}

func BenchmarkScore(b *testing.B) {
	d := realDictionary(b)
	cands := []string{"機関", "期間", "器官", "気管", "帰還", "基幹", "既刊", "季刊", "奇観", "旗艦"}
	for b.Loop() {
		if _, err := d.Score(b.Context(), engine.OkuriNasi, "きかん", "", "この夏休みの", cands); err != nil {
			b.Fatal(err)
		}
	}
}

func realDictionary(tb testing.TB) *Dictionary {
	tb.Helper()
	dir := os.Getenv("GODA_SKK_STATS")
	if dir == "" {
		tb.Skip("GODA_SKK_STATS is not set")
	}
	d := New(Params{Directory: dir})
	if err := d.Init(tb.Context()); err != nil {
		tb.Fatal(err)
	}
	return d
}
