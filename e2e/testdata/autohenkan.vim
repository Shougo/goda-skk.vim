" The scenario of Config.AutoHenkanDelay (200 milliseconds): the timer of
" Vim converts the reading when no key comes, with what the dictionary of
" the text before (ぶんみゃく) was asked ahead (prefetch). Vim waits for keys between
" the steps, which timers start. Failures go to $GODA_SKK_RESULT; it says
" "ok" at the end.

set nocompatible
set encoding=utf-8
let s:errors = []
let s:result = $GODA_SKK_RESULT

execute 'set runtimepath^=' . fnameescape($GODA_VIM_DIR)
execute 'set runtimepath^=' . fnameescape($GODA_SKK_DIR)
runtime plugin/goda_skk.vim
let g:goda_skk#binary = $GODA_SKK_BINARY

map! <C-j> <Plug>(goda-skk-enable)

function! s:check(name, got, want) abort
  if a:got !=# a:want
    call add(s:errors, printf('%s: got %s, want %s', a:name, string(a:got), string(a:want)))
  endif
endfunction

" Each step checks the line, types keys, and has the next one run when
" Vim has waited long enough for the conversion.
let s:steps = [
      \ ['', "i\<C-j>Kanji"],
      \ ['▼漢字', "\<Tab>"],
      \ ['▽かんじ', "i"],
      \ ['▽かんじい', "\<BS>"],
      \ ['▼漢字', "\<BS>"],
      \ ['▽かんじ', "\<BS>ji"],
      \ ['▼漢字', ","],
      \ ['漢字、', "Nihon"],
      \ ['漢字、▼日本', "wo"],
      \ ['漢字、日本を', "Bunmyaku"],
      \ ['漢字、日本を▼[漢字、日本を]', "\<C-h>"],
      \ ['漢字、日本を▽ぶんみゃく', "\<C-j>\<C-u>Kanji "],
      \ ['▼漢字', "\<C-h>"],
      \ ['▽かんじ', " "],
      \ ['▼漢字', "x"],
      \ ['▽かんじ', "\<C-j>\<Esc>"],
      \ ]

function! s:step(...) abort
  try
    let [want, keys] = remove(s:steps, 0)
    if want !=# ''
      call s:check('step ' . string(want), getline(1), want)
    endif
    call feedkeys(keys, 't')
  catch
    call add(s:errors, v:throwpoint . ': ' . v:exception)
  endtry
  if empty(s:steps)
    call s:finish()
  else
    call timer_start(1000, function('s:step'))
  endif
endfunction

function! s:finish() abort
  call timer_start(500, {-> s:quit()})
endfunction

function! s:quit() abort
  call s:check('log', goda#log(), [])
  call writefile(s:errors + (empty(s:errors) ? ['ok'] : []) + goda#log(), s:result)
  call goda#stop()
  qall!
endfunction

call s:step()
