// Package block は、tree-sitter-markdown のブロック用の文法（見出し、箇条書き、コードブロック、引用、テーブルなどの段落より大きい構造）を
// cgo でこの拡張機能に組み込む。C のソース（src/）の出どころと取り直す手順は、親のディレクトリの grammar パッケージの doc にある。
package block

// #cgo CFLAGS: -std=c11 -fPIC
// #include "src/parser.c"
// #include "src/scanner.c"
import "C"

import "unsafe"

// Language は、ブロック用の文法の TSLanguage へのポインターを返す。go-tree-sitter の NewLanguage に渡す。
func Language() unsafe.Pointer {
	return unsafe.Pointer(C.tree_sitter_markdown())
}
