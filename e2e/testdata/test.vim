" The end-to-end scenario: typing in insert mode and on the command line of
" a real Vim or Neovim. Failures go to $GODA_SKK_RESULT; it says "ok" at
" the end.

set nocompatible
set encoding=utf-8
let s:errors = []
let s:result = $GODA_SKK_RESULT

execute 'set runtimepath^=' . fnameescape($GODA_VIM_DIR)
execute 'set runtimepath^=' . fnameescape($GODA_SKK_DIR)
runtime plugin/goda_skk.vim
let g:goda_skk#binary = $GODA_SKK_BINARY

map! <C-j> <Plug>(goda-skk-enable)

let s:events = []
augroup test
  autocmd!
  autocmd User goda-skk-enable-post call add(s:events, 'enable')
  autocmd User goda-skk-disable-post call add(s:events, 'disable')
augroup END

function! s:check(name, got, want) abort
  if a:got !=# a:want
    call add(s:errors, printf('%s: got %s, want %s', a:name, string(a:got), string(a:want)))
  endif
endfunction

" Type {keys} in insert mode in an empty buffer, and leave it.
function! s:type(keys) abort
  %delete _
  call feedkeys('i' . a:keys . "\<Esc>", 'xt')
  return getline(1, '$')
endfunction

function! s:run() abort
  call s:check('kana', s:type("\<C-j>aiueo"), ['あいうえお'])
  call s:check('mode after', g:goda_skk#mode, '')
  call s:check('enabled after', g:goda_skk#enabled, v:false)
  call s:check('events', s:events, ['enable', 'disable'])

  call s:check('pre-edit', s:type("\<C-j>Kanji"), ['かんじ'])
  call s:check('henkan', s:type("\<C-j>Kanji \<C-j>"), ['漢字'])
  call s:check('next candidate', s:type("\<C-j>Kanji  \<C-j>"), ['感じ'])
  call s:check('okuri', s:type("\<C-j>OkuRi\<C-j>"), ['送り'])
  call s:check('newline', s:type("\<C-j>Nihon \<CR>x"), ['日本', 'x'])
  call s:check('backspace', s:type("\<C-j>kak\<BS>i"), ['かい'])
  call s:check('katakana', s:type("\<C-j>qaiu"), ['アイウ'])
  call s:check('disable', s:type("\<C-j>alabc"), ['あabc'])
  call s:check('enable again', s:type("\<C-j>a\<C-j>i"), ['あい'])
  call s:check('text before', s:type("xyz\<C-j>aiu"), ['xyzあいう'])

  " The text before the reading: the lines of the paragraph before it too.
  %delete _
  call setline(1, ['前の段落', '', '  駅の改札を出て、', 'ホームに'])
  call feedkeys("Go\<C-j>woBunmyaku \<C-j>\<Esc>", 'xt')
  call s:check('context lines', getline(5), 'を[駅の改札を出て、ホームにを]')
  " On the command line: what was written in the buffer before.
  call feedkeys("A\<C-j>aiu\<Esc>:let g:x = input('')\<CR>\<C-j>Kensaku \<C-j>\<CR>", 'xt')
  call s:check('context command line', g:x =~# 'あいう\]$', v:true)

  " A key of no candidate on the page: the list stays.
  %delete _
  call feedkeys("i\<C-j>Kanji     d\<Cmd>let s:popup = s:popup_lines()\<CR>\<C-g>\<C-g>\<Esc>", 'xt')
  call s:check('popup stays', s:popup, ['a: 完治', 's: 関知'])
  " Scrolled: it is under the cursor still (WinScrolled comes when Vim
  " waits for a key).
  call setline(1, ['a', 'b', 'c'])
  call feedkeys("2GA\<C-j>Kanji     \<Cmd>let s:popup = [s:popup_row()]\<CR>"
        \ . "\<C-x>\<C-e>\<Cmd>doautocmd <nomodeline> WinScrolled\<CR>"
        \ . "\<Cmd>let s:popup += [s:popup_row(), s:popup_lines()]\<CR>\<C-g>\<C-g>\<Esc>", 'xt')
  call s:check('popup scrolled', s:popup, [3, 2, ['a: 完治', 's: 関知']])

  " The popup lists the candidates after the fourth.
  %delete _
  let s:popup = []
  call feedkeys("i\<C-j>Kanji     \<Cmd>let s:popup = s:popup_lines()\<CR>s\<Esc>", 'xt')
  call s:check('popup', s:popup, ['a: 完治', 's: 関知'])
  call s:check('popup choice', getline(1), '関知')

  " The annotation of the candidate shown.
  %delete _
  let s:popup = []
  call feedkeys("i\<C-j>Chuushaku \<Cmd>let s:popup = s:popup_lines()\<CR>\<C-j>\<Esc>", 'xt')
  call s:check('annotation', [s:popup, getline(1), s:popup_lines()], [['note'], '注釈', []])

  " With a border (goda_skk#popup#config()), counted to fit it: three rows
  " under the cursor take the two candidates, not with the border.
  call goda_skk#popup#config(#{opts: has('nvim') ? #{border: 'single'} : #{border: []}})
  %delete _
  call setline(1, repeat(['x'], &lines))
  let row = &lines - 3 - (has('nvim') ? &cmdheight : 0)
  call cursor(row, 1)
  let s:popup = []
  call feedkeys("A\<C-j>Kanji     \<Cmd>let s:popup = [s:popup_above(row), len(s:popup_lines())]\<CR>"
        \ . "\<C-g>\<C-g>\<Esc>", 'xt')
  call s:check('popup border above', s:popup, [1, 2])
  call goda_skk#popup#config({})

  " The user dictionary learned: 関知 comes first now.
  call s:check('learned', s:type("\<C-j>Kanji \<C-j>"), ['関知'])
  call s:check('user dictionary', readfile($GODA_SKK_USER_JISYO)->filter('v:val =~# "^かんじ"'),
        \ ['かんじ /関知/感じ/漢字/'])

  " Registering a word in the pre-edit, converting in it; then it is
  " learned.
  %delete _
  call feedkeys("i\<C-j>Mikan Kanji \<Cmd>let s:pre = getline(1)\<CR>\<C-j>\<CR>\<Esc>", 'xt')
  call s:check('register', [s:pre, getline(1)], ['▼[登録:みかん]▼関知', '関知'])
  call s:check('registered', s:type("\<C-j>Mikan \<C-j>"), ['関知'])
  " <Esc> gives it up, and leaves.
  call s:check('register cancelled', s:type("\<C-j>Ringo \<Esc>a"), ['りんご'])
  call s:check('register <C-g>', s:type("\<C-j>Ringo \<C-g>a"), ['りんごあ'])
  call s:check('register maps', maparg('a', 'c'), '')
  " <Esc> with something typed in it, or in a registration in it: given up
  " all the same, the pre-edit not left as text.
  call s:check('register <Esc> on a reading', s:type("\<C-j>Nashi Ka"), ['なし'])
  call s:check('register <Esc> nested', s:type("\<C-j>Nashi Momo Ka"), ['なし'])
  " <C-j> (<Plug>(goda-skk-enable)) confirms the word.
  call s:check('register <C-j>', s:type("\<C-j>Budou aiu\<C-j>"), ['あいう'])
  " The <Space> past the last candidate starts no word.
  call s:check('register <Space> first', s:type("\<C-j>Kaki  a\<C-j>"), ['あ'])
  " A completion in it completes the word ("abc" to "abcdef"); <Esc> gives
  " it up all the same.
  %delete _
  call feedkeys("iabcdef\<CR>\<C-j>Nashi labc\<C-n>\<C-j>\<C-j>\<Esc>", 'xt')
  call s:check('register completion', getline(1, '$'), ['abcdef', 'abcdef'])
  %delete _
  call feedkeys("iabcdef\<CR>\<C-j>Momo labc\<C-n>\<Esc>", 'xt')
  call s:check('register completion <Esc>', getline(1, '$'), ['abcdef', 'もも'])
  " Reconversion in Normal mode: back to choosing the candidates of the
  " conversion under the cursor, in the middle of the line or at its end.
  %delete _
  call feedkeys("i\<C-j>aSaihenkan \<C-j>o\<Esc>", 'xt')
  call cursor(1, strlen('あ再') + 1)
  call goda_skk#reconvert()
  call feedkeys(" \<C-j>\<Esc>", 'xt')
  call s:check('reconvert', getline(1), 'あ最変換お')
  call cursor(1, strlen('あ最変換お'))
  call goda_skk#reconvert()
  call feedkeys("\<Esc>", 'xt')
  call s:check('reconvert nothing', getline(1), 'あ最変換お')
  %delete _
  call feedkeys("i\<C-j>Saihenkan \<C-j>\<Esc>", 'xt')
  call goda_skk#reconvert()
  call feedkeys(" \<C-j>\<Esc>", 'xt')
  " 最変換 was learned first above.
  call s:check('reconvert at the end', getline(1), '再変換')
  " The selection: in a conversion, or kana converted as if typed.
  xmap <F3> <Plug>(goda-skk-reconvert)
  %delete _
  call feedkeys("i\<C-j>Henkanki \<C-j>da\<Esc>", 'xt')
  " 変換 of 変換機.
  call cursor(1, 1)
  call feedkeys("vl\<F3> \<C-j>\<Esc>", 'xt')
  call s:check('reconvert selection', getline(1), '変換器だ')
  call setline(1, 'xへんかんきy')
  call cursor(1, 2)
  call feedkeys("v4l\<F3>\<C-j>\<Esc>", 'xt')
  " 変換器 was learned first above.
  call s:check('reconvert hiragana', getline(1), 'x変換器y')
  call setline(1, 'ヘンカンキ')
  call feedkeys("0v$\<F3> \<C-j>\<Esc>", 'xt')
  call s:check('reconvert katakana', getline(1), '変換機')
  " A word of a phrase converted whole, then another.
  %delete _
  call feedkeys("ix\<C-j>Kijinogenkouwookuru \<C-j>da\<Esc>", 'xt')
  call s:check('phrase', getline(1), 'x記事の現行を贈るだ')
  call cursor(1, strlen('x記事の') + 1)
  call feedkeys("vl\<F3>\<C-j>\<Esc>", 'xt')
  call s:check('reconvert a word', getline(1), 'x記事の原稿を贈るだ')
  call cursor(1, strlen('x記事の原稿を') + 1)
  call feedkeys("v\<F3>\<C-j>\<Esc>", 'xt')
  call s:check('reconvert another word', getline(1), 'x記事の原稿を送るだ')
  " A text not converted here, by the readings that the dictionaries have.
  %delete _
  call setline(1, 'この漢字は')
  call cursor(1, strlen('この') + 1)
  call feedkeys("vl\<F3>\<C-j>\<Esc>", 'xt')
  call s:check('reconvert a text', getline(1), 'この関知は')
  call setline(1, 'この幹事は')
  call cursor(1, strlen('この幹') + 1)
  call goda_skk#reconvert()
  call feedkeys("\<C-j>\<Esc>", 'xt')
  call s:check('reconvert a text in Normal mode', getline(1), 'この関知は')
  call setline(1, 'abc')
  call feedkeys("0vl\<F3>\<Esc>", 'xt')
  call s:check('reconvert nothing selected', [getline(1), mode()], ['abc', 'n'])
  xunmap <F3>
  " A verb registered with its conjugation (<Tab> completes it): its stem
  " takes the other okurigana.
  call s:check('register conjugation', s:type("\<C-j>OmoUShikou \<C-j>\<Tab>\<CR>"), ['思う'])
  " <Tab> was mapped only meanwhile.
  call s:check('register no <Tab>', maparg('<Tab>', 'i', 0, 1)->get('buffer', 0), 0)
  call s:check('registered stem', readfile($GODA_SKK_USER_JISYO)->filter('v:val =~# "^おも "'),
        \ ['おも /思;@verb-5-w/'])
  call s:check('registered conjugation', s:type("\<C-j>OmoWanai\<C-j>"), ['思わない'])
  let s:events = []
  call s:type("\<C-j>Suika \<CR>")
  " In the pre-edit: no command line to enable the input method in.
  call s:check('register events', s:events, ['enable', 'disable'])

  " kakuteiUndo after typing on, and the cursor back at the end.
  call s:check('kakuteiUndo', s:type("\<C-j>Nihon \<C-j>aiu\<C-z> \<C-j>lx"), ['二本あいうx'])
  " Rules of the kana table.
  call s:check('rule', s:type("\<C-j>~"), ['〜'])
  call s:check('jj', s:type("\<C-j>ajj"), ['あ'])
  call s:check('jj disabled', [mode(), g:goda_skk#enabled], ['n', v:false])

  " The highlight of the pre-edit.
  highlight GodaSkkHenkan cterm=underline
  highlight GodaSkkHenkanSelect cterm=reverse
  %delete _
  call feedkeys("i\<C-j>Kanji\<Cmd>let s:hl = s:highlights()\<CR>"
        \ . " \<Cmd>let s:hl2 = s:highlights()\<CR>\<C-j>\<Cmd>let s:hl3 = s:highlights()\<CR>\<Esc>", 'xt')
  call s:check('highlight', s:hl, [[1, 12, 'GodaSkkHenkan']])
  call s:check('highlight select', s:hl2, [[1, 9, 'GodaSkkHenkanSelect']])
  call s:check('highlight cleared', s:hl3, [])

  " The state popup.
  call goda_skk#state_popup#config(#{labels: #{input: #{hira: 'あ'}, henkan: #{hira: '▼'}}})
  call goda_skk#state_popup#enable()
  %delete _
  call feedkeys("i\<C-j>\<Cmd>let s:sp = s:popup_lines()\<CR>Kanji \<Cmd>let s:sp2 = s:popup_lines()\<CR>\<Esc>", 'xt')
  call s:check('state popup', s:sp, ['あ'])
  call s:check('state popup henkan', s:sp2, ['▼'])
  call s:check('state popup closed', s:popup_lines(), [])
  " A candidate of a completion inserted: it follows the cursor.
  call setline(1, ['ab cd', ''])
  call feedkeys("2Gi\<C-j>\<C-x>\<C-n>\<Cmd>sleep 20m\<CR>"
        \ . "\<Cmd>let s:sp = [s:popup_col(), screenpos(0, 2, col('.')).col]\<CR>\<C-e>\<Esc>", 'xt')
  call s:check('state popup completion', s:sp, [3, 3])
  " Scrolled (WinScrolled comes when Vim waits for a key).
  call setline(1, ['a', 'b', 'c'])
  call feedkeys("2GA\<C-j>\<C-x>\<C-e>\<Cmd>doautocmd <nomodeline> WinScrolled\<CR>"
        \ . "\<Cmd>let s:sp = [s:popup_row(), screenpos(0, 2, col('.')).row]\<CR>\<C-j>\<Esc>", 'xt')
  call s:check('state popup scrolled', s:sp, [2, 1])
  " Replace mode: neither the input method nor the popup.
  %delete _
  call feedkeys("i\<C-j>Kan\<Insert>a"
        \ . "\<Cmd>let s:sp = [mode(), g:goda_skk#enabled, s:popup_lines()]\<CR>\<Esc>", 'xt')
  call s:check('replace mode', s:sp, ['R', v:false, []])
  call s:check('replace mode line', getline(1), 'かna')
  " Entering insert mode with the input method disabled: the label "latin"
  " at once, before the cursor moves.
  call goda_skk#state_popup#config(#{labels: #{latin: 'A'}})
  %delete _
  call feedkeys("i\<Cmd>let s:sp = s:popup_lines()\<CR>\<Esc>", 'xt')
  call s:check('state popup insert enter', s:sp, ['A'])
  " Back from a command of <C-o> with the input method enabled.
  call goda_skk#state_popup#config(#{labels: #{input: #{hira: 'あ'}}})
  %delete _
  call feedkeys("i\<C-j>\<C-o>\<Cmd>let s:dummy = 1\<CR>"
        \ . "\<Cmd>let s:sp = [mode(), g:goda_skk#enabled, s:popup_lines()]\<CR>\<C-j>\<Esc>", 'xt')
  call s:check('state popup ctrl-o', s:sp, ['i', v:true, ['あ']])
  " The highlight of the mode, which follows it ("q" to katakana).
  call goda_skk#state_popup#config(#{labels: #{input: #{hira: 'あ', kata: 'ア'}},
        \ highlights: #{hira: 'DiffAdd', kata: 'DiffChange'}})
  %delete _
  call feedkeys("i\<C-j>\<Cmd>let s:sp = s:popup_highlight()\<CR>"
        \ . "q\<Cmd>let s:sp2 = [s:popup_lines(), s:popup_highlight()]\<CR>\<Esc>", 'xt')
  call s:check('state popup highlight', s:sp, 'DiffAdd')
  call s:check('state popup highlight kata', s:sp2, [['ア'], 'DiffChange'])
  call goda_skk#state_popup#disable()

  " The command line.
  let g:cmdline = ''
  call feedkeys(":let g:cmdline = '\<C-j>nihon\<C-j>'\<CR>", 'xt')
  call s:check('cmdline', g:cmdline, 'にほん')
  call s:check('cmdline enabled', g:goda_skk#enabled, v:false)
  " The cursor left the pre-edit: it is not left in the command line.
  let s:cl = ''
  call feedkeys(":\<C-j>A\<Left>i\<Cmd>let s:cl = getcmdline()\<CR>\<C-u>\<Esc>", 'xt')
  call s:check('cmdline stale', s:cl, 'い')
  " Another window: the input is reset, and the pre-edit goes.
  new
  call feedkeys(":\<C-j>K\<Cmd>wincmd w\<CR>\<Cmd>let s:cl = getcmdline()\<CR>\<C-u>\<Esc>", 'xt')
  call s:check('cmdline other window', [s:cl, g:goda_skk#enabled], ['', v:false])
  only!
  " An expression register on the pre-edit: it goes when the command line
  " is back, not left as text (#206 of skkeleton.nvim).
  let s:cl = ''
  call feedkeys(":\<C-j>Kan\<C-r>=1\<CR>\<Cmd>let s:cl = getcmdline()\<CR>\<C-u>\<Esc>", 'xt')
  call s:check('cmdline expression register', s:cl, '1')
  " No candidate in the expression, which cannot have the prompt of a
  " registration: the reading is confirmed as it is, with its okurigana
  " (#244 of skkeleton.nvim).
  let [s:cl, s:st] = ['', []]
  call feedkeys(":\<C-j>\<C-r>='Ka \<Cmd>let s:st = [getcmdtype(), getcmdline(), g:goda_skk#state.phase]\<CR>"
        \ . "KaKu'\<CR>\<Cmd>let s:cl = getcmdline()\<CR>\<C-u>\<Esc>", 'xt')
  call s:check('cmdline expression no candidate', [s:st, s:cl], [['=', "'か", 'input'], 'かかく'])
  " The input of the command line goes on after the expression is
  " cancelled; in the expression, the input is of its own (#246 of
  " skkeleton.nvim).
  let [s:cl, s:st] = ['', []]
  call feedkeys(":\<C-j>Kan\<C-r>='Ka\<C-j>'\<C-c>"
        \ . "\<Cmd>let s:st = [getcmdline(), g:goda_skk#state.henkanFeed]\<CR>"
        \ . "a\<Cmd>let s:cl = getcmdline()\<CR>\<C-u>\<Esc>", 'xt')
  call s:check('cmdline expression cancelled', [s:st, s:cl], [['▽かn', 'か'], '▽かな'])
  " The mode goes into the expression; disabled there, the input is enabled
  " again back in the command line.
  let [s:cl, s:st] = ['', []]
  call feedkeys(":\<C-j>qKan\<C-r>=\<Cmd>let s:st = [g:goda_skk#mode]\<CR>l"
        \ . "\<Cmd>let s:st += [g:goda_skk#enabled]\<CR>\<C-c>"
        \ . "\<Cmd>let s:st += [g:goda_skk#enabled, g:goda_skk#mode]\<CR>"
        \ . "a\<Cmd>let s:cl = getcmdline()\<CR>\<C-u>\<Esc>", 'xt')
  call s:check('cmdline expression mode', [s:st, s:cl],
        \ [['kata', v:false, v:true, 'kata'], '▽カナ'])
  " The command-line window: the pre-edit is copied into it, as text (#205
  " of skkeleton.nvim). Vim leaves the window when it has made the one of
  " the command-line window (which feedkeys() cannot open): as a window
  " made from the command line.
  let s:cl = ''
  call feedkeys(":abc\<C-j>Kan\<Cmd>new\<CR>\<Cmd>let s:cl = getcmdline()\<CR>\<C-u>\<Esc>", 'xt')
  call s:check('cmdline window', [s:cl, g:goda_skk#enabled], ['abc▽かn', v:false])
  only!

  " The pre-edit left in insert mode: its markers go (and an expression
  " typed after it does not take it back).
  call s:check('insert stale', s:type("\<C-j>A\<Left>i"), ['いあ'])
  call s:check('insert stale inside', s:type("\<C-j>Kanj\<Left>i"), ['かんいj'])
  call setline(1, 'ab cd')
  call feedkeys("0i\<C-j>O\<C-r>=1\<CR>a\<Esc>", 'xt')
  call s:check('insert stale expression', getline(1), 'お1あab cd')
  " The start of the line: nothing is before the cursor there, not the
  " whole line, whose end may be the pre-edit.
  %delete _
  call feedkeys("ix\<CR>\<C-j>Kan\<Home>o\<C-j>\<Esc>", 'xt')
  call s:check('start of the line', getline(1, '$'), ['x', 'おかn'])
  %delete _

  " Back from <C-o>: the pre-edit left where the cursor was starts over.
  call setline(1, 'abcd')
  call feedkeys("0lli\<C-j>Kan\<C-o>l\<Cmd>let s:st = [getline(1), g:goda_skk#state.phase]\<CR>\<Esc>", 'xt')
  call s:check('<C-o>', s:st, ['abかncd', 'input'])
  call setline(1, 'ab')
  call feedkeys("A\<C-j>Kan\<C-o>:\<CR>n\<Esc>", 'xt')
  call s:check('<C-o> not moved', getline(1), 'abかん')
  " Insert mode left with <C-c>: the input is reset.
  call setline(1, 'ab')
  call feedkeys("A\<C-j>Kan\<C-c>", 'xt')
  call s:check('<C-c>', [getline(1), col('.'), g:goda_skk#enabled], ['abかn', 6, v:false])

  " Enabling and disabling close the popup menu of a completion.
  set completeopt=menuone,noinsert,noselect
  call setline(1, ['Kanji', ''])
  call feedkeys("2GiKan\<C-n>\<C-j>\<Cmd>let s:pm = [pumvisible(), g:goda_skk#enabled]\<CR>"
        \ . " \<C-n>\<Cmd>let s:pm += [pumvisible()]\<CR>"
        \ . "l\<Cmd>let s:pm += [pumvisible(), g:goda_skk#enabled]\<CR>\<Esc>", 'xt')
  call s:check('completion closed', [s:pm, getline(2)], [[0, v:true, 1, 0, v:false], 'Kan '])
  " Another completion.
  let g:closed = 0
  let g:goda_skk#completion_backend = #{visible: {-> v:true},
        \ close: {-> "\<Cmd>let g:closed += 1\<CR>"}}
  call s:type("\<C-j>a\<C-j>")
  " (<Esc> disables too.)
  call s:check('completion backend', g:closed, 2)
  call s:type("\<C-j>la")
  call s:check('completion backend disabled', g:closed, 4)
  " Confirming the reading closes it too, after enabling, before <Esc>
  " disables: a UI may keep the list of the reading (pum.vim).
  let g:closed = 0
  call s:type("\<C-j>Kanji\<C-j>")
  call s:check('completion closed with the reading', g:closed, 3)
  unlet g:goda_skk#completion_backend
  set completeopt&

  " A macro: the keys typed, not what they typed.
  call setline(1, ['ab', 'cd'])
  call feedkeys("ggqaA\<C-j>Kanji \<C-j>\<Esc>qj@a", 'xt')
  call s:check('macro', getline(1, '$'), ['ab関知', 'cd関知'])
  call s:check('macro register', getreg('a'), "A\<C-j>Kanji \<C-j>\<Esc>")
  %delete _

  " Another window: the input is reset, and so is the state.
  %delete _
  new
  wincmd p
  call feedkeys("i\<C-j>Kanji\<Cmd>wincmd w\<CR>"
        \ . "\<Cmd>let s:st = [g:goda_skk#enabled, g:goda_skk#state]\<CR>\<Esc>", 'xt')
  call s:check('other window', s:st, [v:false, #{phase: '', henkanFeed: ''}])
  only!
  " Another window entered while registering: the registration is given up,
  " and its reading is left in the line.
  call setline(1, 'ab cd')
  new
  call setline(1, 'xy')
  wincmd p
  let win = win_getid()
  call feedkeys("A\<C-j>Ringo \<Cmd>wincmd w\<CR>\<Esc>", 'xt')
  call s:check('register window', [win_getid() == win, g:goda_skk#enabled,
        \ getbufline(winbufnr(win), 1), getline(1)], [0, v:false, ['ab cdりんご'], 'xy'])
  only!
  enew!

  " A terminal job (no cat on MS-Windows; Neovim does not enter Terminal
  " mode within feedkeys() with "x").
  if !has('win32') && !has('nvim')
    call s:terminal()
  endif

  " The binary stopped (or exited): the next key starts it again.
  call goda#stop('skk')
  call s:check('restarted', s:type("\<C-j>aiu\<C-j>"), ['あいう'])

  " The buffer mappings come back.
  inoremap <buffer> a A
  noremap! <buffer> b B
  call s:check('buffer map', s:type("\<C-j>ala"), ['あA'])
  iunmap <buffer> a
  " One of insert mode and the command line both.
  call s:check('buffer map!', [s:type('b'), maparg('b', 'c')], [['B'], 'B'])
  unmap! <buffer> b

  " The buffers of the popups do not stay.
  if has('nvim')
    let bufs = len(nvim_list_bufs())
    call s:type("\<C-j>Kanji     s")
    call s:check('popup buffers', len(nvim_list_bufs()), bufs)
  endif
endfunction

" The lines of the terminal {buf} when one matches {pat}, 5 seconds at
" most.
function! s:wait_line(buf, pat) abort
  for _ in range(250)
    let s:tl = getbufline(a:buf, 1, '$')
    if match(s:tl, a:pat) >= 0
      return
    endif
    call term_wait(a:buf, 20)
  endfor
endfunction

function! s:term_lines(buf) abort
  return map(range(1, term_getsize(a:buf)[0]), 'term_getline(a:buf, v:val)')
endfunction

function! s:terminal() abort
  tmap <C-j> <Plug>(goda-skk-enable)
  new
  call term_start(['cat'], #{curwin: v:true})
  let buf = bufnr('%')
  call feedkeys("\<C-j>aiu\<CR>"
        \ . "\<Cmd>let s:tmode = [mode(), g:goda_skk#mode]\<CR>"
        \ . "\<C-\>\<C-n>", 'xt')
  call s:check('terminal mode', s:tmode, ['t', 'hira'])
  call s:check('terminal disabled', g:goda_skk#enabled, v:false)
  " The job echoes it when it gets to it: wait for that (5 seconds at
  " most, for a loaded machine).
  for _ in range(250)
    if match(s:term_lines(buf), 'あいう') >= 0
      break
    endif
    call term_wait(buf, 20)
  endfor
  call s:check('terminal', match(s:term_lines(buf), 'あいう') >= 0, v:true)
  " A key of the job (<C-a>): the pre-edit is confirmed first.
  " The lines of the screen of the job: those of the buffer may be a step
  " behind.
  call feedkeys("i\<C-j>Kan\<C-a>\<CR>\<C-\>\<C-n>", 'xt')
  for _ in range(250)
    if match(s:term_lines(buf), 'かん^A$') >= 0
      break
    endif
    call term_wait(buf, 20)
  endfor
  " (What the job echoes of the backspaces depends on the system.)
  call s:check('terminal key', match(s:term_lines(buf), 'かん^A$') >= 0, v:true)
  " Leaving it: the pre-edit in the line of the job is confirmed: the job
  " gets the kana after it. (Vim shows the lines of the job in Terminal-Job
  " mode, a step later.)
  call feedkeys("i\<C-j>Sake\<C-\>\<C-n>", 'xt')
  call s:check('terminal left', g:goda_skk#enabled, v:false)
  let s:tl = []
  call feedkeys("i\<CR>\<Cmd>call s:wait_line(" . buf . ", '▽さけ^H^H^Hさけ$')\<CR>\<C-\>\<C-n>", 'xt')
  call feedkeys("i\<Cmd>call s:wait_line(" . buf . ", '▽さけ^H^H^Hさけ$')\<CR>\<C-\>\<C-n>", 'xt')
  call s:check('terminal left line', match(s:tl, '▽さけ^H^H^Hさけ$') >= 0, v:true)
  bwipeout!

  " The text before the reading: what was confirmed in the job before.
  new
  call term_start(['cat'], #{curwin: v:true})
  let buf = bufnr('%')
  call feedkeys("\<C-j>eki\<CR>\<C-j>woMoji \<C-j>\<CR>\<C-\>\<C-n>", 'xt')
  for _ in range(250)
    if match(s:term_lines(buf), '\[えきを\]') >= 0
      break
    endif
    call term_wait(buf, 20)
  endfor
  call s:check('terminal context', match(s:term_lines(buf), '\[えきを\]') >= 0, v:true)
  bwipeout!
  tunmap <C-j>
endfunction

" The highlights of line 1: [[col, length, group]].
function! s:highlights() abort
  if has('nvim')
    return map(nvim_buf_get_extmarks(0, -1, 0, -1, #{details: v:true}),
          \ {_, m -> [m[2] + 1, m[3].end_col - m[2], m[3].hl_group]})
  endif
  return map(prop_list(1), {_, p -> [p.col, p.length, p.type]})
endfunction

" The screen row of the popup.
function! s:popup_row() abort
  redraw
  if has('nvim')
    let wins = filter(nvim_list_wins(), 'nvim_win_get_config(v:val).relative !=# ""')
    return empty(wins) ? 0 : nvim_win_get_position(wins[0])[0] + 1
  endif
  let ids = popup_list()
  return empty(ids) ? 0 : popup_getpos(ids[0]).line
endfunction

" Is the popup, with its border, above the screen row {row}? Headless
" Neovim does not place a float by its anchor: the anchor says it there.
" Vim moves a popup that does not fit up: its bottom says it.
function! s:popup_above(row) abort
  redraw
  if has('nvim')
    let wins = filter(nvim_list_wins(), 'nvim_win_get_config(v:val).relative !=# ""')
    return !empty(wins) && nvim_win_get_config(wins[0]).anchor ==# 'SW'
  endif
  let ids = popup_list()
  if empty(ids)
    return v:false
  endif
  let pos = popup_getpos(ids[0])
  return pos.line + pos.height - 1 < a:row
endfunction

" The screen column of the popup.
function! s:popup_col() abort
  redraw
  if has('nvim')
    let wins = filter(nvim_list_wins(), 'nvim_win_get_config(v:val).relative !=# ""')
    return empty(wins) ? 0 : nvim_win_get_position(wins[0])[1] + 1
  endif
  let ids = popup_list()
  return empty(ids) ? 0 : popup_getpos(ids[0]).col
endfunction

" The highlight group of the popup, '' for the default.
function! s:popup_highlight() abort
  if has('nvim')
    let wins = filter(nvim_list_wins(), 'nvim_win_get_config(v:val).relative !=# ""')
    return empty(wins) ? '' : matchstr(nvim_get_option_value('winhighlight', #{win: wins[0]}), '^Normal:\zs[^,]*')
  endif
  let ids = popup_list()
  return empty(ids) ? '' : popup_getoptions(ids[0]).highlight
endfunction

function! s:popup_lines() abort
  if has('nvim')
    let wins = filter(nvim_list_wins(), 'nvim_win_get_config(v:val).relative !=# ""')
    return empty(wins) ? [] : nvim_buf_get_lines(winbufnr(wins[0]), 0, -1, v:true)
  endif
  let ids = popup_list()
  return empty(ids) ? [] : getbufline(winbufnr(ids[0]), 1, '$')
endfunction

try
  call s:run()
catch
  call add(s:errors, v:throwpoint . ': ' . v:exception)
endtry
" Nothing in the log either: an error in a notification is only there.
call s:check('log', goda#log(), [])
call writefile(s:errors + (empty(s:errors) ? ['ok'] : []) + goda#log(), s:result)
call goda#stop()
qall!
