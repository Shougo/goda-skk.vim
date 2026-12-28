package engine

import (
	"context"
	"slices"
	"strings"
	"unicode"
)

// maxPhraseWord is the longest reading, in kana, looked for in a phrase.
const maxPhraseWord = 12

// minPhraseWord is the length, in kana, of the longest word at least of
// those found between two kanji: shorter ones alone are mostly pieces of
// inflections and particles ("えた", "ろく").
const minPhraseWord = 3

// kanaWords are the words of a phrase written in kana for good: particles,
// auxiliaries, and the common words that the dictionary files have kanji for
// but are seldom written so (為, 事, 迄).
var kanaWords = func() map[string]bool {
	m := map[string]bool{}
	for w := range strings.FieldsSeq(`
は が を に で と も の へ や か ね よ な て だ た し さ ぞ ぜ わ
から まで より など だけ しか ほど ばかり ずつ さえ こそ でも とか なら って
では には とは にも とも へは への での との からの からは までの までに までは
よりも だけで だけの かな かも のが のを のも のに のは のだ ので んだ んです けど けれど けれども
です でした ですか でしょう でしょうか だった だろう だろうか である じゃない ではない
ます ました ません ましょう ますか まし さん くん ちゃん たち
する した して します しました しない しなかった しよう しろ せず すれば すると しながら ながら つつ
したい たい たく たかった しており される された されて させる させて れる られる せる
ある あり あった あって あれば あろう あります ありません
いる いた いて いない いなかった いなく います いました いません いれば いよう おり ており
ない なく なかった なければ なる なり なった なって なれば なろう ならない いけない
できる できた できて できない できます いう いった いって いく いけば くる きた きて こない こなかった
みる みた みて みれば みたい みたいな おく おいて しまう しまった
くれる くれた くれて くれない もらう もらった もらって あげる あげた あげて ください
ほしい ほしかった よい よく よかった よければ いい らしい かもしれない
こと もの ため ために ように ような よう ようだ ようです とき ところ うち ほう ほか まま はず わけ つもり
ころ ごろ くらい ぐらい たび あと まえ なか とおり つもり そう
これ それ あれ どれ この その あの どの ここ そこ あそこ どこ こう ああ どう ここで そこで
そんな こんな あんな どんな そんなに こんなに みんな だれ だれか なに なにか なん なんで なんでも なんか なんて
いつ いつも いつか いつでも どうして どうも どこか どれか なぜ いま すぐ また まだ もう もし もっと もって
とても すごく すごい かなり あまり あくまで いろいろ ずっと やっと ちょっと ちゃんと きっと たぶん やはり やっぱり
さらに すでに ただ ただし なお しかし しかしながら そして だから つまり および あるいは または もしくは たとえば
それでも それなら それでは それから おける ついて よって よる とって として という
ありがとう おはよう こんにちは こんばんは さようなら おめでとう ございます ございました ござい`) {
		m[w] = true
	}
	return m
}()

// phraseWord is a part of the kana of a phrase: a word to convert, or not.
type phraseWord struct {
	kana    string
	convert bool
}

// convertPhrase is phrase, which a server gave for a reading that no other
// dictionary has, with the words it left in kana converted by the dictionary
// files and the user dictionary: "すもももももももものうち" to
// "李も桃も桃のうち" ("": there are none). A language model knows few of the
// rare words that they have. Each is converted as one typed after the
// text before it: before and what precedes it in the phrase.
func (l *library) convertPhrase(ctx context.Context, phrase, before string) string {
	if !strings.ContainsFunc(phrase, func(r rune) bool { return r != 'ー' && !unicode.Is(unicode.Katakana, r) }) {
		// All katakana (スモモモモモモモモノウチ): no word that is written
		// so for good, as those of a phrase are.
		phrase, _ = toHiragana(phrase)
	}
	runes := []rune(phrase)
	found := map[string]bool{}
	var out strings.Builder
	converted := false
	for i := 0; i < len(runes); {
		end := i
		for end < len(runes) && (unicode.Is(unicode.Hiragana, runes[end]) || (end > i && runes[end] == 'ー')) {
			end++
		}
		if end == i {
			out.WriteRune(runes[i])
			i++
			continue
		}
		kana := string(runes[i:end])
		// After a word, the first kana are its okurigana or a particle.
		after := i > 0 && !unicode.IsSpace(runes[i-1]) && !unicode.In(runes[i-1], unicode.Po, unicode.Ps)
		words := l.phraseWords(ctx, kana, after, found)
		if len(words) == 0 {
			out.WriteString(kana)
		}
		for _, w := range words {
			if w.convert {
				if c := l.phraseCandidate(ctx, w.kana, before+out.String()); c != "" {
					out.WriteString(c)
					converted = true
					continue
				}
			}
			out.WriteString(w.kana)
		}
		i = end
	}
	if !converted {
		return ""
	}
	return out.String()
}

func isHan(r rune) bool { return unicode.Is(unicode.Han, r) }

// phraseCandidate is the first candidate of the reading word after before,
// when it has kanji.
func (l *library) phraseCandidate(ctx context.Context, word, before string) string {
	cs := l.lookupOkuri(ctx, OkuriNasi, word, "", func() string { return before })
	if len(cs) == 0 {
		return ""
	}
	if w := candidateWord(cs[0]); strings.ContainsFunc(w, isHan) {
		return w
	}
	return ""
}

// phraseWords cuts reading, the kana between two kanji of a phrase, into
// kanaWords and words of the dictionary files and the user dictionary: as
// few of these as can be, with a kanaWord between two of them. Nothing when
// it cannot be cut so: a verb is there, or a word they do not have, and a
// piece of it may look like another word. found keeps what was looked up.
// With after, it does not start with a word to convert.
func (l *library) phraseWords(ctx context.Context, reading string, after bool, found map[string]bool) []phraseWord {
	type node struct {
		cost, from, index int
		// last: the word before, when it is a kana that does not come
		// twice ("もも" is no two particles); converts: it is one to
		// convert.
		last     rune
		converts bool
	}
	runes := []rune(reading)
	nodes := make([][]node, len(runes)+1)
	nodes[0] = []node{{converts: after}}
	for i := range runes {
		if len(nodes[i]) == 0 {
			continue
		}
		for end := i + 1; end <= min(len(runes), i+maxPhraseWord); end++ {
			w := string(runes[i:end])
			next := node{cost: 1, from: i}
			switch {
			case kanaWords[w]:
				if end == i+1 {
					next.last = runes[i]
				}
			case end > i+1 && l.phraseHas(ctx, w, found):
				next.cost, next.converts = 6, true
			default:
				continue
			}
			for index, n := range nodes[i] {
				if (n.converts && next.converts) || (n.last != 0 && n.last == next.last) {
					continue
				}
				to := next
				to.cost, to.index = n.cost+next.cost, index
				same := slices.IndexFunc(nodes[end], func(o node) bool { return o.last == to.last && o.converts == to.converts })
				if same < 0 {
					nodes[end] = append(nodes[end], to)
				} else if to.cost < nodes[end][same].cost {
					nodes[end][same] = to
				}
			}
		}
	}
	best := -1
	for index, n := range nodes[len(runes)] {
		if best < 0 || n.cost < nodes[len(runes)][best].cost {
			best = index
		}
	}
	if best < 0 {
		return nil
	}
	var out []phraseWord
	longest := 0
	for end := len(runes); end > 0; {
		n := nodes[end][best]
		out = append(out, phraseWord{string(runes[n.from:end]), n.converts})
		if n.converts {
			longest = max(longest, end-n.from)
		}
		end, best = n.from, n.index
	}
	if longest < minPhraseWord {
		return nil
	}
	slices.Reverse(out)
	return out
}

// phraseHas reports whether the dictionary files or the user dictionary have
// a candidate with kanji for reading, once looked up for found.
func (l *library) phraseHas(ctx context.Context, reading string, found map[string]bool) bool {
	has, ok := found[reading]
	if !ok {
		has = slices.ContainsFunc(l.localCandidates(ctx, reading), func(c string) bool { return strings.ContainsFunc(c, isHan) })
		found[reading] = has
	}
	return has
}
