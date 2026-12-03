package main

/*
#include <malloc.h>

// vi_markdown_limit_arenas は、glibc の malloc の領域（arena）の数の上限を 1 にする（mallopt の M_ARENA_MAX）。
// Go のランタイムが OS のスレッドを作って malloc を呼ぶより前に効かせるため、プログラムの初期化（constructor）で呼ぶ。
// main 関数の中で呼ぶと、それまでに作られた領域が残り、RSS は下がりきらなかった（2026-12-04 に、1 万行の文書の dd 100 回で
// 120 MB。環境変数 MALLOC_ARENA_MAX=1 で起動したときは 45 MB）。
// musl には mallopt と M_ARENA_MAX が無いので、glibc のときだけ呼ぶ（musl では領域を分けない）。
__attribute__((constructor)) static void vi_markdown_limit_arenas(void) {
#if defined(__GLIBC__) && defined(M_ARENA_MAX)
	mallopt(M_ARENA_MAX, 1);
#endif
}
*/
import "C"

// glibc の malloc の領域の数の上限（上の C の constructor）。
//
// tree-sitter の解析は C の malloc で構文木を作る。Go の goroutine は呼び出しのたびに別の OS のスレッドで動きうるので、
// glibc の既定（64 ビットでは CPU の数の 8 倍）では、解析した OS のスレッドごとに領域が増え、解放した領域を領域ごとに持ち続ける。
// 1 万行の文書の dd を 100 回続けると、拡張機能の最大 RSS が 170〜203 MB になった（文法を musl で静的にリンクしていた形は 43 MB）。
// 解析は 1 つの goroutine で順に行うので、上限を 1 にしても待ちは増えない。glibc でない C の標準ライブラリでは、この拡張機能は起動しない（NFR-01）。
