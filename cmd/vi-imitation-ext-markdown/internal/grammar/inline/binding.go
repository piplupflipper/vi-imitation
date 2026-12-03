// Package inline は、tree-sitter-markdown のインライン用の文法（強調、コードの範囲、リンクなどの段落の中の構造）を
// cgo でこの拡張機能に組み込む。C のソース（src/）の出どころと取り直す手順は、親のディレクトリの grammar パッケージの doc にある。
//
// この文法は、ブロック用の文法が作った構文木の inline ノード（と pipe_table_cell ノード）の範囲のテキストに対して動かす
// （nvim-treesitter の queries/markdown/injections.scm と同じ）。
package inline

// #cgo CFLAGS: -std=c11 -fPIC
// #include "src/parser.c"
// #include "src/scanner.c"
import "C"

import "unsafe"

// Language は、インライン用の文法の TSLanguage へのポインターを返す。go-tree-sitter の NewLanguage に渡す。
func Language() unsafe.Pointer {
	return unsafe.Pointer(C.tree_sitter_markdown_inline())
}
