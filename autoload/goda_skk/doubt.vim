" The words of a phrase converted whole that may be wrong
" (Config.DoubtMargin), marked with GodaSkkDoubt while the phrase is shown
" (▼) and once it is confirmed: until they are converted again or deleted, or
" the buffer is written.

let s:group = 'GodaSkkDoubt'
let s:namespace = has('nvim') ? nvim_create_namespace('goda-skk-doubt') : 0
" The phrase found last, while confirming it may type it again: {} for none.
let s:found = {}

" The plugin found that the words {marks} ([start, end], bytes from 0) of the
" phrase {text}, converted in the buffer {bufnr}, may be wrong.
function! goda_skk#doubt#_found(bufnr, text, marks) abort
  augroup goda_skk_doubt
    autocmd!
    autocmd BufWritePost * call goda_skk#doubt#clear(str2nr(expand('<abuf>')))
  augroup END
  let s:found = #{bufnr: a:bufnr, text: a:text, marks: a:marks}
  call s:place()
endfunction

" After the keys were typed: confirming the phrase deleted it and typed it
" again, without the marks.
function! goda_skk#doubt#update() abort
  if empty(s:found)
    return
  endif
  call s:place()
  if g:goda_skk#state.phase !=# 'henkan'
    let s:found = {}
  endif
endfunction

" Mark the phrase found where it is: before the cursor, or in the line
" before (a new line confirmed it).
function! s:place() abort
  if s:found.bufnr != bufnr('%')
    return
  endif
  let lnum = line('.')
  let line = getline(lnum)
  let start = strridx(mode() =~# '^i' ? strpart(line, 0, col('.') - 1) : line, s:found.text)
  if start < 0 && lnum > 1
    let lnum -= 1
    let start = strridx(getline(lnum), s:found.text)
  endif
  if start < 0
    return
  endif
  let end = start + strlen(s:found.text)
  let marks = filter(goda_skk#doubt#_marks(lnum), {_, m -> m[1] <= start || m[0] >= end})
  call goda_skk#doubt#_set(lnum, marks
        \ + map(copy(s:found.marks), {_, m -> [start + m[0], start + m[1]]}))
endfunction

" The marks of the line {lnum} of the current buffer: [[start, end]], in
" bytes from 0.
function! goda_skk#doubt#_marks(lnum) abort
  if has('nvim')
    return map(nvim_buf_get_extmarks(0, s:namespace, [a:lnum - 1, 0], [a:lnum - 1, -1],
          \   #{details: v:true}), {_, m -> [m[2], m[3].end_col]})
  elseif empty(prop_type_get(s:group))
    return []
  endif
  return map(filter(prop_list(a:lnum), {_, p -> p.type ==# s:group}),
        \ {_, p -> [p.col - 1, p.col - 1 + p.length]})
endfunction

" Put {marks} in the line {lnum} of the current buffer, in place of those
" there.
function! goda_skk#doubt#_set(lnum, marks) abort
  " (Again each time: a color scheme clears it.)
  execute 'highlight default' s:group 'cterm=undercurl gui=undercurl guisp=Orange'
  if has('nvim')
    call nvim_buf_clear_namespace(0, s:namespace, a:lnum - 1, a:lnum)
    for [start, end] in a:marks
      call nvim_buf_set_extmark(0, s:namespace, a:lnum - 1, start,
            \ #{end_col: end, hl_group: s:group, invalidate: v:true, undo_restore: v:false})
    endfor
    return
  endif
  if empty(prop_type_get(s:group))
    call prop_type_add(s:group, #{highlight: s:group})
  endif
  call prop_remove(#{type: s:group, all: v:true}, a:lnum)
  for [start, end] in a:marks
    call prop_add(a:lnum, start + 1, #{end_col: end + 1, type: s:group})
  endfor
endfunction

" Remove the marks of the buffer {bufnr} (default: the current one).
function! goda_skk#doubt#clear(bufnr = bufnr('%')) abort
  if get(s:found, 'bufnr', 0) == a:bufnr
    let s:found = {}
  endif
  if !bufloaded(a:bufnr)
    return
  endif
  if has('nvim')
    call nvim_buf_clear_namespace(a:bufnr, s:namespace, 0, -1)
  elseif !empty(prop_type_get(s:group))
    call prop_remove(#{type: s:group, bufnr: a:bufnr, all: v:true})
  endif
endfunction
