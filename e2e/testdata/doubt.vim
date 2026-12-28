" The scenario of Config.DoubtMargin: the words of a phrase that the
" dictionary doubts are marked while it is shown, once it is confirmed, and
" until they are converted again or the buffer is written. Vim waits for keys
" between the steps, which timers start. Failures go to $GODA_SKK_RESULT; it
" says "ok" at the end.

set nocompatible
set encoding=utf-8
let s:errors = []
let s:result = $GODA_SKK_RESULT

execute 'set runtimepath^=' . fnameescape($GODA_VIM_DIR)
execute 'set runtimepath^=' . fnameescape($GODA_SKK_DIR)
runtime plugin/goda_skk.vim
let g:goda_skk#binary = $GODA_SKK_BINARY

map! <C-j> <Plug>(goda-skk-enable)
nmap <F3> <Plug>(goda-skk-reconvert)

function! s:check(name, got, want) abort
  if a:got !=# a:want
    call add(s:errors, printf('%s: got %s, want %s', a:name, string(a:got), string(a:want)))
  endif
endfunction

" The line 1 with the words marked in brackets.
function! s:marked() abort
  let line = getline(1)
  if has('nvim')
    let ns = nvim_get_namespaces()
    let marks = !has_key(ns, 'goda-skk-doubt') ? []
          \ : map(nvim_buf_get_extmarks(0, ns['goda-skk-doubt'], 0, [0, -1], #{details: v:true}),
          \   {_, m -> [m[2], m[3].end_col]})
  else
    let marks = map(filter(prop_list(1), {_, p -> p.type ==# 'GodaSkkDoubt'}),
          \ {_, p -> [p.col - 1, p.col - 1 + p.length]})
  endif
  for [start, end] in reverse(sort(marks, {a, b -> a[0] - b[0]}))
    let line = strpart(line, 0, start) . '[' . strpart(line, start, end - start) . ']' . strpart(line, end)
  endfor
  return line
endfunction

" Each step checks the line, and types keys. <F3> on a word marked converts
" it alone.
let s:steps = [
      \ ['', "ix\<C-j>Kijinogenkouwookuru "],
      \ ['x▼記事の[現行]を[贈]る', "da"],
      \ ['x記事の[現行]を[贈]るだ', "\<BS>\<Esc>0"],
      \ ['x記事の[現行]を[贈]る', "f現l\<F3>"],
      \ ['x記事の▼原稿を[贈]る', "\<C-j>\<Esc>"],
      \ ['x記事の原稿を[贈]る', "f贈\<F3>"],
      \ ['x記事の原稿を▼送る', "\<C-j>\<Esc>"],
      \ ['x記事の原稿を送る', "0D"],
      \ ['', "i\<C-j>Genkouwookuru \<CR>"],
      \ ['[現行]を[贈]る', "\<Esc>:write\<CR>"],
      \ ['現行を贈る', "ggA\<C-j>da\<Esc>"],
      \ ['現行を贈るだ', ""],
      \ ]

function! s:step(...) abort
  try
    let [want, keys] = remove(s:steps, 0)
    call s:check('step ' . string(want), s:marked(), want)
    call feedkeys(keys, 't')
  catch
    call add(s:errors, v:throwpoint . ': ' . v:exception)
  endtry
  if empty(s:steps)
    call timer_start(500, {-> s:quit()})
  else
    call timer_start(700, function('s:step'))
  endif
endfunction

function! s:quit() abort
  call s:check('log', goda#log(), [])
  call writefile(s:errors + (empty(s:errors) ? ['ok'] : []) + goda#log(), s:result)
  call goda#stop()
  qall!
endfunction

execute 'edit' fnameescape(s:result . '.txt')
call s:step()
