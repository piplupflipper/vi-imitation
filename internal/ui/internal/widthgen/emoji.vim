" 後に U+FE0F が続くと表示幅が 1 列から 2 列になる文字を書き出す。widthgen が `nvim --headless -u NONE` で読み込む。
" 出力先は環境変数 WIDTHGEN_OUT のファイル。各行は「開始 終わり（16 進）」の区間で、両端を含む。
let s:out = []
let s:start = 0
for s:c in range(0xA0, 0x1FFFF)
  let s:hit = 0
  if s:c < 0xD800 || s:c > 0xDFFF
    let s:ch = nr2char(s:c)
    let s:seq = s:ch .. nr2char(0xFE0F)
    " U+00AD などの後の U+FE0F は、前の文字とまとまらずに 1 列を占めるので、1 文字にまとまるもの（strcharlen が 1）だけにする。
    let s:hit = strdisplaywidth(s:ch) == 1 && strdisplaywidth(s:seq) == 2 && strcharlen(s:seq) == 1
  endif
  if s:hit && s:start == 0
    let s:start = s:c
  elseif !s:hit && s:start != 0
    call add(s:out, printf('%x %x', s:start, s:c - 1))
    let s:start = 0
  endif
endfor
call writefile(s:out, $WIDTHGEN_OUT)
qa!
